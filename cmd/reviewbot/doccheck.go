package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bot-loop/review-bot/doccheck"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/verify"
)

const doccheckUsage = `       MODEL_API_KEY=<키> reviewbot doccheck --context <폴더> --repo-dir <폴더> --guideline <파일> [--guideline <파일> ...]
                        --provider <이름> --model <이름> --rules <폴더> --prompt <파일>
                        --out <새 폴더> --run-out <파일>`

const (
	stageDoccheck     = "doccheck"
	maxGuidelineBytes = 64 << 10
)

// docResult.Status 값.
const (
	docChecked    = "checked"
	docNotChecked = "not_checked"
)

// 모델을 부르기 전에 정해지는 docResult.Reason 값. 호출한 뒤의 값은 run 파일의 reason과 같다.
const (
	docOverLimit       = string(verify.ReasonOverLimit)
	docFileUnavailable = string(verify.ReasonFileUnavailable)
	docFileTooLarge    = string(verify.ReasonFileTooLarge)
	docNoItems         = "no_items"
)

// docReasonText는 doccheck.md에 적는 문구다.
var docReasonText = map[string]string{
	docOverLimit:       "문서 수 상한을 넘음",
	docNoItems:         "해당하는 지침 항목이 없음",
	docFileUnavailable: "파일을 읽을 수 없음",
	docFileTooLarge:    "파일이 큼",
	runInputTooLarge:   "입력이 큼",
	runTimeout:         "시간 제한을 넘음",
	runCallFailed:      "모델 호출에 실패함",
	runTruncated:       "모델 응답을 읽을 수 없음",
	runOutputTooLarge:  "모델 응답을 읽을 수 없음",
	runNotJSON:         "모델 응답을 읽을 수 없음",
}

var docKindText = map[policy.DocumentKind]string{
	policy.DocumentDesign:   "설계서",
	policy.DocumentIncident: "사고 보고서",
}

type doccheckArgs struct {
	contextDir, repoDir, rulesDir, promptPath, provider, model string
	guidelines                                                 []string
}

// doccheckFile은 doccheck.json이다. 병합 판정에 쓸 값은 두지 않는다.
type doccheckFile struct {
	Version     int         `json:"version"`
	HeadSHA     string      `json:"head_sha"`
	RuleVersion string      `json:"rule_version"`
	Documents   []docResult `json:"documents"`
}

type docResult struct {
	Path   string              `json:"path"`
	Kind   policy.DocumentKind `json:"kind"`
	Status string              `json:"status"`
	Reason string              `json:"reason"` // checked면 빈 문자열
	doccheck.Answer
}

// runDoccheck은 바뀐 설계서와 사고 보고서마다 모델을 한 번 불러 지침과 대조한다.
// 의견의 수와 문서별 호출 실패는 종료 코드를 바꾸지 않는다. 종료 코드가 2가 아니면 run 파일을 남긴다.
func runDoccheck(args []string, newClient clientFunc, stderr io.Writer) int {
	fl := flag.NewFlagSet("doccheck", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var a doccheckArgs
	fl.StringVar(&a.contextDir, "context", "", "context 명령의 출력 폴더")
	fl.StringVar(&a.repoDir, "repo-dir", "", "호출 저장소 clone")
	fl.Func("guideline", "지침 파일(여러 번 줄 수 있음)", func(path string) error {
		a.guidelines = append(a.guidelines, path)
		return nil
	})
	fl.StringVar(&a.provider, "provider", "", "모델 제공자")
	fl.StringVar(&a.model, "model", "", "모델 이름")
	fl.StringVar(&a.rulesDir, "rules", "", "규칙 파일 폴더")
	fl.StringVar(&a.promptPath, "prompt", "", "프롬프트 파일")
	out := fl.String("out", "", "만들 결과 폴더")
	runOut := fl.String("run-out", "", "run 파일")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || a.contextDir == "" || a.repoDir == "" || len(a.guidelines) == 0 || a.provider == "" ||
		a.model == "" || a.rulesDir == "" || a.promptPath == "" || *out == "" || *runOut == "" {
		say(stderr, usage)
		return exitUsage
	}
	// 모델을 부른 뒤에 쓰지 못하는 일이 없게 먼저 본다.
	outDir := filepath.Clean(*out)
	if _, err := os.Lstat(outDir); err == nil {
		say(stderr, filepath.Base(outDir)+": 출력 폴더가 이미 있다")
		return exitUsage
	} else if !errors.Is(err, fs.ErrNotExist) {
		say(stderr, err)
		return exitUsage
	}

	run := model.Run{
		Version: 1, Stage: stageDoccheck, Status: statusSuccess,
		Provider: a.provider, RequestModel: a.model, StartedAt: time.Now().UTC(),
	}
	result, failure, err := checkDocuments(a, newClient, &run)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	run.EndedAt = time.Now().UTC()
	if failure != nil {
		run.Status, run.Reason = failure.status, failure.reason
	} else if err := writeDoccheck(outDir, result); err != nil {
		say(stderr, err)
		return exitUsage
	}
	data, err := encodeJSON(run)
	if err == nil {
		err = writeFileAtomic(*runOut, data)
	}
	if err != nil {
		say(stderr, err)
		if failure == nil {
			_ = os.RemoveAll(outDir) // 이미 실패로 끝내는 중이라 정리 실패는 덧붙이지 않는다
		}
		return exitUsage
	}
	if failure != nil {
		say(stderr, "doccheck 실패("+failure.reason+"): "+failure.message)
		return exitInput
	}
	return exitOK
}

// pendingDoc은 모델에 물을 문서다.
type pendingDoc struct {
	index int // documents의 위치
	asked []doccheck.Guideline
	lines []string
	req   model.Request
}

// checkDocuments는 입력을 읽고 문서마다 모델을 한 번 부른다. failure는 설정·입력 오류라 다시 돌려도 같은 실패다.
// err는 종료 코드 2로 끝낼 파일 입출력 오류다.
func checkDocuments(a doccheckArgs, newClient clientFunc, run *model.Run) (*doccheckFile, *stageFailure, error) {
	stop := func(reason, message string) (*doccheckFile, *stageFailure, error) {
		return nil, &stageFailure{status: statusFailure, reason: reason, message: message}, nil
	}
	// badRead는 읽기 실패를 파일 입출력 오류와 해석 불가로 나눈다.
	badRead := func(code int, err error) (*doccheckFile, *stageFailure, error) {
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
	rules, err := policy.LoadDocuments(a.rulesDir)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return nil, nil, err
		}
		return stop(runBadInput, err.Error())
	}
	var files [][]byte
	for i, path := range a.guidelines {
		data, code, err := readLimited(path, maxGuidelineBytes)
		if code == exitInput {
			return stop(runBadInput, fmt.Sprintf("지침 파일 %d: 크기 한도(%d바이트)를 넘었다", i+1, maxGuidelineBytes))
		}
		if err != nil {
			return nil, nil, err
		}
		files = append(files, data)
	}
	guidelines, err := doccheck.ParseGuidelines(files)
	if err != nil {
		return stop(runBadInput, err.Error())
	}
	run.RuleVersion = doccheck.RuleVersion(rules.Version, files)

	metaData, code, err := readLimited(filepath.Join(a.contextDir, "meta.json"), maxMetaBytes)
	if err != nil {
		return badRead(code, err)
	}
	var meta contextMeta
	if err := decodeStrict(metaData, &meta); err != nil {
		return stop(runBadInput, "meta.json을 해석할 수 없다")
	}
	if meta.DataScope != "internal" {
		return stop(runDataScope, "data_scope가 internal이 아니라 모델을 부르지 않는다")
	}
	if !shaRe.MatchString(meta.BaseSHA) || !shaRe.MatchString(meta.HeadSHA) {
		return stop(runBadInput, "meta.json의 커밋 형식이 틀렸다")
	}

	repo := gitRepo(a.repoDir)
	paths, err := repo.changedFiles(meta.BaseSHA, meta.HeadSHA)
	if err != nil {
		return stop(runBadInput, "저장소에서 두 커밋 사이의 변경 목록을 읽을 수 없다")
	}
	slices.Sort(paths)
	documents := []docResult{}
	var pending []pendingDoc
	for _, path := range paths {
		kind, ok := rules.Kind(path)
		if !ok {
			continue
		}
		// 답이 없는 검사 결과는 모든 목록이 비어 있다.
		doc := docResult{Path: path, Kind: kind, Status: docNotChecked, Answer: doccheck.Check(nil, nil, nil)}
		asked := doccheck.For(guidelines, kind)
		switch {
		case len(asked) == 0:
			doc.Reason = docNoItems
		case len(pending) >= rules.MaxDocuments:
			doc.Reason = docOverLimit
		default:
			pending = append(pending, pendingDoc{index: len(documents), asked: asked})
		}
		documents = append(documents, doc)
	}
	result := &doccheckFile{Version: 1, HeadSHA: meta.HeadSHA, RuleVersion: run.RuleVersion, Documents: documents}
	if len(pending) == 0 {
		return result, nil, nil
	}

	key := os.Getenv(modelKeyEnv)
	if key == "" {
		return stop(runNoAPIKey, modelKeyEnv+"가 비어 있다")
	}
	client, err := newClient(a.provider, key)
	if err != nil {
		return stop(runUnknownProvider, "모델 제공자를 쓸 수 없다")
	}

	var failures []*stageFailure
	var ready []pendingDoc
	for _, p := range pending {
		doc := &documents[p.index]
		lines, reason, err := repo.headLines(meta.HeadSHA, doc.Path, rules.MaxDocumentBytes)
		if err != nil {
			return stop(runBadInput, "head의 파일을 읽을 수 없다")
		}
		if reason != "" {
			doc.Reason = string(reason)
			continue
		}
		p.lines = lines
		p.req = model.Request{
			Model: a.model, System: string(prompt), User: doccheckInput(p.asked, lines),
			MaxOutputTokens: rules.Limits.MaxOutputTokens,
		}
		if failure := inputLimit(p.req, rules.Limits); failure != nil {
			doc.Reason = failure.reason
			failures = append(failures, failure)
			continue
		}
		ready = append(ready, p)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(rules.Limits.TimeoutSeconds)*time.Second)
	defer cancel()
	var calls []model.Run
	for _, p := range ready {
		doc := &documents[p.index]
		if ctx.Err() != nil {
			doc.Reason = runTimeout
			failures = append(failures, &stageFailure{status: statusTimeout, reason: runTimeout})
			continue
		}
		var call model.Run
		text, failure := callModel(ctx, client, p.req, maxFindingsBytes, &call)
		calls = append(calls, call)
		if failure == nil {
			entries, err := doccheck.Decode(text)
			if err == nil {
				doc.Status, doc.Answer = docChecked, doccheck.Check(entries, p.asked, p.lines)
				continue
			}
			// 해석 오류에는 모델이 쓴 글이 섞일 수 있어 옮기지 않는다.
			failure = &stageFailure{status: statusUndecidable, reason: runNotJSON}
		}
		doc.Reason = failure.reason
		failures = append(failures, failure)
	}
	sumCalls(run, calls)
	run.Status, run.Reason = worstFailure(failures)
	return result, nil, nil
}

// sumCalls는 문서별 호출의 수, 토큰, 비용을 run에 합친다. 하나라도 비용을 모르면 비용은 null이다.
func sumCalls(run *model.Run, calls []model.Run) {
	var cost float64
	known := len(calls) > 0
	for _, c := range calls {
		run.Calls += c.Calls
		run.InputTokens += c.InputTokens
		run.OutputTokens += c.OutputTokens
		if run.ResponseModel == "" {
			run.ResponseModel = c.ResponseModel
		}
		if c.CostUSD == nil {
			known = false
		} else {
			cost += *c.CostUSD
		}
	}
	if known {
		run.CostUSD = &cost
	}
}

// worstFailure는 run 파일에 적을 상태와 이유다. 상태가 같으면 앞의 것이다.
func worstFailure(failures []*stageFailure) (status, reason string) {
	for _, status := range []string{statusFailure, statusTimeout, statusUndecidable} {
		for _, f := range failures {
			if f.status == status {
				return f.status, f.reason
			}
		}
	}
	return statusSuccess, ""
}

// doccheckInput은 물을 항목과 문서 전체를 구간으로 나눠 잇는다. 경로는 PR 작성자가 정하는 글이라 넣지 않는다.
func doccheckInput(asked []doccheck.Guideline, lines []string) string {
	var items, numbered strings.Builder
	for _, g := range asked {
		fmt.Fprintf(&items, "%s\t%s\n", g.ID, g.Text)
	}
	for i, line := range lines {
		fmt.Fprintf(&numbered, "%d\t%s\n", i+1, line)
	}
	var b strings.Builder
	writeSection(&b, "guidelines", []byte(items.String()))
	writeSection(&b, "document", []byte(numbered.String()))
	return b.String()
}

// writeDoccheck은 doccheck.json과, 대상 문서가 있으면 본문 doccheck.md를 쓴다.
func writeDoccheck(out string, f *doccheckFile) error {
	data, err := encodeJSON(f)
	if err != nil {
		return err
	}
	files := map[string][]byte{"doccheck.json": data}
	if len(f.Documents) > 0 {
		files["doccheck.md"] = []byte(doccheckMarkdown(f.Documents))
	}
	return writeDirAtomic(out, files)
}

// doccheckMarkdown은 사람이 읽을 의견이다. 모델이 쓴 글은 인용 블록 안에만 둔다.
// 상한을 넘거나 물을 항목이 없는 문서는 개수만 적어 바뀐 문서 수만큼 본문이 길어지지 않게 한다.
func doccheckMarkdown(documents []docResult) string {
	var b strings.Builder
	b.WriteString("## 문서의 지침 대조\n\n" +
		"병합과 승인을 막지 않는 의견입니다. 모델이 문서에서 찾지 못한 항목이고, 반영할지는 사람이 정합니다.\n")
	counts := map[string]int{}
	for _, d := range documents {
		if d.Reason == docOverLimit || d.Reason == docNoItems {
			counts[d.Reason]++
			continue
		}
		fmt.Fprintf(&b, "\n### `%s` (%s)\n\n", displayPath(d.Path), docKindText[d.Kind])
		if d.Status != docChecked {
			b.WriteString("대조하지 못함: " + docReasonText[d.Reason] + "\n")
			continue
		}
		fmt.Fprintf(&b, "의견 %d건. 문서에서 확인 %d, 해당 없음 %d, 답 없음 %d\n",
			len(d.Opinions), len(d.Met), len(d.NotApplicable), len(d.Unanswered))
		for _, o := range d.Opinions {
			fmt.Fprintf(&b, "\n**%s** %s\n\n%s\n", o.Item, o.Text, quote(o.Body))
		}
		if len(d.NotApplicable) > 0 {
			ids := make([]string, len(d.NotApplicable))
			for i, o := range d.NotApplicable {
				ids[i] = o.Item
			}
			b.WriteString("\n해당 없음으로 답한 항목: " + strings.Join(ids, ", ") + "\n")
		}
		if len(d.Unanswered) > 0 {
			b.WriteString("\n답을 받지 못한 항목: " + strings.Join(d.Unanswered, ", ") + "\n")
		}
	}
	var rest []string
	for _, reason := range []string{docOverLimit, docNoItems} {
		if n := counts[reason]; n > 0 {
			rest = append(rest, fmt.Sprintf("%s %d개", docReasonText[reason], n))
		}
	}
	if len(rest) > 0 {
		b.WriteString("\n대조하지 않은 문서: " + strings.Join(rest, ", ") + "\n")
	}
	return b.String()
}
