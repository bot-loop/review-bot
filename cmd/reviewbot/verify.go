package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/verify"
)

const verifyUsage = `       MODEL_API_KEY=<키> reviewbot verify --context <폴더> --repo-dir <폴더> --findings <파일>
                        --provider <이름> --model <이름> --rules <폴더> --prompt <파일>
                        --out <파일> --run-out <파일>`

const (
	stageVerifier     = "verifier"
	maxParallelChecks = 4
	// 출력 토큰 한도보다 넉넉하다. 이보다 긴 응답은 근거를 옮긴 것이 아니고 artifact 크기 한도를 넘길 수 있다.
	maxClaimBytes = 32 << 10
)

type verifyArgs struct {
	contextDir, repoDir, findingsPath, rulesDir, promptPath, provider, model string
}

// verdictsFile은 verdicts.json이다.
type verdictsFile struct {
	Version  int              `json:"version"`
	HeadSHA  string           `json:"head_sha"`
	Verdicts []verify.Verdict `json:"verdicts"`
}

// runVerify는 지적마다 검증 모델을 한 번 불러 등급을 정한다. 종료 코드가 2가 아니면 run 파일을 남긴다.
// 호출이 실패한 지적은 unverified로 남고 종료 코드는 0이다.
func runVerify(args []string, newClient clientFunc, stderr io.Writer) int {
	fl := flag.NewFlagSet("verify", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var a verifyArgs
	fl.StringVar(&a.contextDir, "context", "", "context 명령의 출력 폴더")
	fl.StringVar(&a.repoDir, "repo-dir", "", "호출 저장소 clone")
	fl.StringVar(&a.findingsPath, "findings", "", "analyze가 쓴 지적 JSON 파일")
	fl.StringVar(&a.provider, "provider", "", "모델 제공자")
	fl.StringVar(&a.model, "model", "", "모델 이름")
	fl.StringVar(&a.rulesDir, "rules", "", "규칙 파일 폴더")
	fl.StringVar(&a.promptPath, "prompt", "", "프롬프트 파일")
	out := fl.String("out", "", "verdicts.json")
	runOut := fl.String("run-out", "", "run 파일")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || a.contextDir == "" || a.repoDir == "" || a.findingsPath == "" || a.provider == "" ||
		a.model == "" || a.rulesDir == "" || a.promptPath == "" || *out == "" || *runOut == "" {
		say(stderr, usage)
		return exitUsage
	}

	run := model.Run{
		Version: 1, Stage: stageVerifier, Status: statusSuccess,
		Provider: a.provider, RequestModel: a.model, StartedAt: time.Now().UTC(),
	}
	verdicts, failure, err := check(a, newClient, &run)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	run.EndedAt = time.Now().UTC()
	if failure != nil {
		run.Status, run.Reason = failure.status, failure.reason
	} else {
		data, err := encodeJSON(verdicts)
		if err == nil {
			err = writeFileAtomic(*out, data)
		}
		if err != nil {
			say(stderr, err)
			return exitUsage
		}
	}
	data, err := encodeJSON(run)
	if err == nil {
		err = writeFileAtomic(*runOut, data)
	}
	if err != nil {
		say(stderr, err)
		if failure == nil {
			_ = os.Remove(*out) // 이미 실패로 끝내는 중이라 정리 실패는 덧붙이지 않는다
		}
		return exitUsage
	}
	if failure != nil {
		say(stderr, "verify 실패("+failure.reason+"): "+failure.message)
		return exitInput
	}
	return exitOK
}

// check는 입력을 읽고 지적을 검증한다. failure는 설정·입력 오류라 다시 돌려도 같은 실패다.
// err는 종료 코드 2로 끝낼 파일 입출력 오류다.
func check(a verifyArgs, newClient clientFunc, run *model.Run) (*verdictsFile, *stageFailure, error) {
	stop := func(reason, message string) (*verdictsFile, *stageFailure, error) {
		return nil, &stageFailure{status: statusFailure, reason: reason, message: message}, nil
	}
	// badRead는 읽기 실패를 파일 입출력 오류와 해석 불가로 나눈다.
	badRead := func(code int, err error) (*verdictsFile, *stageFailure, error) {
		if code == exitUsage {
			return nil, nil, err
		}
		return stop(runBadInput, err.Error())
	}

	prompt, code, err := readLimited(a.promptPath, maxPromptBytes)
	if err != nil {
		return badRead(code, err)
	}
	run.PromptVersion = model.PromptVersion(prompt)
	rules, err := policy.Load(a.rulesDir)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return nil, nil, err
		}
		return stop(runBadInput, err.Error())
	}
	run.RuleVersion = rules.Version()
	limits := rules.Verifier()

	files := map[string][]byte{}
	for name, limit := range map[string]int64{
		// JSON 이스케이프로 로그가 원문보다 길어진다.
		"meta.json": maxMetaBytes, "test.json": 8 * maxTestResultBytes, "review.diff": maxDiffBytes,
	} {
		data, code, err := readLimited(filepath.Join(a.contextDir, name), limit)
		if err != nil {
			return badRead(code, err)
		}
		files[name] = data
	}
	var meta contextMeta
	if err := decodeStrict(files["meta.json"], &meta); err != nil || !shaRe.MatchString(meta.HeadSHA) {
		return stop(runBadInput, "meta.json을 해석할 수 없다")
	}
	if meta.DataScope != "internal" {
		return stop(runDataScope, "data_scope가 internal이 아니라 모델을 부르지 않는다")
	}
	var test testResult
	if err := decodeStrict(files["test.json"], &test); err != nil {
		return stop(runBadInput, "test.json을 해석할 수 없다")
	}
	findingsData, code, err := readLimited(a.findingsPath, maxFindingsBytes)
	if err != nil {
		return badRead(code, err)
	}
	d, err := finding.ParseDiff(bytes.NewReader(files["review.diff"]))
	if err != nil {
		return stop(runBadInput, "review.diff를 해석할 수 없다")
	}
	parsed, err := finding.DecodeFile(bytes.NewReader(findingsData))
	if err != nil {
		return stop(runBadInput, "지적 파일을 해석할 수 없다")
	}
	// publish와 같은 검사다. id는 경로·줄·본문으로 정해져 publish가 계산하는 값과 같다.
	accepted := finding.Validate(d, parsed).Accepted

	key := os.Getenv(modelKeyEnv)
	if key == "" {
		return stop(runNoAPIKey, modelKeyEnv+"가 비어 있다")
	}
	client, err := newClient(a.provider, key)
	if err != nil {
		return stop(runUnknownProvider, "모델 제공자를 쓸 수 없다")
	}
	repo := gitRepo(a.repoDir)
	if _, err := repo.run("cat-file", "-e", meta.HeadSHA+"^{commit}"); err != nil {
		return stop(runBadInput, "저장소에 head 커밋이 없다")
	}

	verdicts := make([]verify.Verdict, len(accepted))
	calls := make([]*checkCall, len(accepted))
	pending := make([]pendingCheck, 0, len(accepted))
	for rank, i := range bySeverity(rules, accepted) {
		f := accepted[i]
		if rank >= limits.MaxFindings {
			verdicts[i] = verify.Skip(f.ID, verify.ReasonOverLimit)
			continue
		}
		lines, reason, err := repo.headLines(meta.HeadSHA, f.Path, limits.MaxFileBytes)
		if err != nil {
			return stop(runBadInput, "head의 파일을 읽을 수 없다")
		}
		if reason != "" {
			verdicts[i] = verify.Skip(f.ID, reason)
			continue
		}
		pending = append(pending, pendingCheck{index: i, finding: f, lines: lines})
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(limits.TimeoutSeconds)*time.Second)
	defer cancel()
	slots := make(chan struct{}, maxParallelChecks)
	var wg sync.WaitGroup
	for _, p := range pending {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			verdicts[p.index] = verify.Skip(p.finding.ID, verify.ReasonTimeout)
			continue
		}
		wg.Go(func() {
			defer func() { <-slots }()
			req := model.Request{
				Model: a.model, System: string(prompt), User: verifierInput(p.finding, p.lines, test),
				MaxOutputTokens: limits.MaxOutputTokens,
			}
			resp, err := client.Generate(ctx, req)
			calls[p.index] = &checkCall{resp: resp, failed: err != nil}
			verdicts[p.index] = judgeResponse(ctx, p, verify.Test{Status: test.Status, LogTail: test.LogTail}, resp, err)
		})
	}
	wg.Wait()

	tally(run, verdicts, calls)
	return &verdictsFile{Version: 1, HeadSHA: meta.HeadSHA, Verdicts: verdicts}, nil, nil
}

type pendingCheck struct {
	index   int
	finding finding.Finding
	lines   []string
}

type checkCall struct {
	resp   model.Response
	failed bool
}

// bySeverity는 상한 적용 뒤 심각도가 높은 순, 같으면 입력 순서의 위치 목록이다.
func bySeverity(rules policy.Rules, found []finding.Finding) []int {
	order := make([]int, len(found))
	for i := range order {
		order[i] = i
	}
	rank := func(i int) int { return rules.Severity(found[i].Path, found[i].SeverityRaw).Rank() }
	slices.SortStableFunc(order, func(a, b int) int { return rank(b) - rank(a) })
	return order
}

// judgeResponse는 호출 결과 하나를 판정으로 바꾼다. 답을 받지 못했거나 읽지 못하면 unverified다.
func judgeResponse(ctx context.Context, p pendingCheck, test verify.Test, resp model.Response, err error) verify.Verdict {
	id := p.finding.ID
	switch {
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return verify.Skip(id, verify.ReasonTimeout)
	case err != nil:
		return verify.Skip(id, verify.ReasonCallFailed)
	case resp.Truncated || len(resp.Text) > maxClaimBytes:
		return verify.Skip(id, verify.ReasonBadOutput)
	}
	claim, err := verify.DecodeClaim(resp.Text)
	if err != nil {
		return verify.Skip(id, verify.ReasonBadOutput)
	}
	return verify.Judge(p.finding, p.lines, test, claim)
}

// tally는 run 파일의 호출 수, 토큰, 비용, 상태, 등급별 개수를 채운다.
func tally(run *model.Run, verdicts []verify.Verdict, calls []*checkCall) {
	var cost float64
	costKnown := true
	for _, c := range calls {
		if c == nil {
			continue
		}
		run.Calls++
		if c.failed || c.resp.CostUSD == nil {
			costKnown = false
		} else {
			cost += *c.resp.CostUSD
		}
		if c.failed {
			continue
		}
		run.InputTokens += c.resp.InputTokens
		run.OutputTokens += c.resp.OutputTokens
		if run.ResponseModel == "" {
			run.ResponseModel = c.resp.Model
		}
	}
	if run.Calls > 0 && costKnown {
		run.CostUSD = &cost
	}

	run.Verdicts = map[string]int{}
	for _, g := range verify.Grades {
		run.Verdicts[string(g)] = 0
	}
	reasons := map[verify.GradeReason]bool{}
	for _, v := range verdicts {
		run.Verdicts[string(v.Grade)]++
		reasons[v.Reason] = true
	}
	// 여럿이면 앞의 것이 실행 상태다.
	for _, s := range []struct {
		reason       verify.GradeReason
		status, code string
	}{
		{verify.ReasonCallFailed, statusFailure, runCallFailed},
		{verify.ReasonTimeout, statusTimeout, runTimeout},
		{verify.ReasonBadOutput, statusUndecidable, string(verify.ReasonBadOutput)},
	} {
		if reasons[s.reason] {
			run.Status, run.Reason = s.status, s.code
			return
		}
	}
}

// headLines는 head 커밋의 파일을 객체에서 읽어 줄로 나눈다. 작업 폴더는 보지 않는다.
// reason이 비어 있지 않으면 그 파일은 검증에 쓰지 않는다.
func (r gitRepo) headLines(head, path string, maxBytes int) ([]string, verify.GradeReason, error) {
	entry, err := r.run("--literal-pathspecs", "ls-tree", "-z", head, "--", path)
	if err != nil {
		return nil, "", err
	}
	// "<모드> <종류> <객체 ID>\t<경로>"
	info, name, ok := strings.Cut(strings.TrimSuffix(string(entry), "\x00"), "\t")
	fields := strings.Fields(info)
	if !ok || name != path || len(fields) != 3 || (fields[0] != "100644" && fields[0] != "100755") {
		return nil, verify.ReasonFileUnavailable, nil
	}
	out, err := r.run("cat-file", "-s", fields[2])
	if err != nil {
		return nil, "", err
	}
	size, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, "", err
	}
	if size > maxBytes {
		return nil, verify.ReasonFileTooLarge, nil
	}
	content, err := r.run("cat-file", "blob", fields[2])
	if err != nil {
		return nil, "", err
	}
	if !utf8.Valid(content) {
		return nil, verify.ReasonFileUnavailable, nil
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n"), "", nil
}

// verifierInput은 지적, 파일 전체, 테스트 결과를 구간으로 나눠 잇는다.
// 심각도, 분류, 확신, diff, 저장소 규칙, 다른 지적은 넣지 않는다.
func verifierInput(f finding.Finding, lines []string, test testResult) string {
	// 문자열과 정수뿐이라 인코딩이 실패하지 않는다.
	about, _ := json.Marshal(struct {
		Path           string `json:"path"`
		StartLine      int    `json:"start_line"`
		EndLine        int    `json:"end_line"`
		Body           string `json:"body"`
		EvidenceLines  []int  `json:"evidence_lines"`
		Counterexample string `json:"counterexample"`
	}{f.Path, f.StartLine, f.EndLine, f.Body, f.EvidenceLines, f.Counterexample})
	var numbered strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&numbered, "%d\t%s\n", i+1, line)
	}
	var b strings.Builder
	writeSection(&b, "finding", about)
	writeSection(&b, "file", []byte(numbered.String()))
	writeSection(&b, "test", []byte("status: "+test.Status+"\n"+test.LogTail))
	return b.String()
}
