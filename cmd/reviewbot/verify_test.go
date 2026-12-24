package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/verify"
)

const (
	verifierPrompt = "../../prompts/verifier.md"
	verifyHead     = "package a\n\nfunc F() {\n\tif err != nil {\n\t\treturn\n\t}\n}\n"
	sourceClaim    = `{"evidence":[{"line":4,"quote":"if err != nil {"}],"counterexample":"","test":null,"claim":"supports"}`
)

// verifyClient는 동시에 불려도 되는 가짜다. 호출 순서가 정해지지 않아 요청 내용으로 답을 고른다.
type verifyClient struct {
	reply    func(context.Context, model.Request) (model.Response, error)
	mu       sync.Mutex
	requests []model.Request
}

func (c *verifyClient) Generate(ctx context.Context, req model.Request) (model.Response, error) {
	c.mu.Lock()
	c.requests = append(c.requests, req)
	c.mu.Unlock()
	return c.reply(ctx, req)
}

func answer(text string) func(context.Context, model.Request) (model.Response, error) {
	return func(context.Context, model.Request) (model.Response, error) {
		cost := 0.5
		return model.Response{Text: text, Model: "fake-v", InputTokens: 5, OutputTokens: 2, CostUSD: &cost}, nil
	}
}

type verifyCase struct {
	repo                  fixtureRepo
	base, head            string
	contextDir            string
	findings              []map[string]any
	provider, key         string
	maxFindings, maxBytes int
	timeout               int
	reply                 func(context.Context, model.Request) (model.Response, error)
}

func verifyFinding(body, severity string) map[string]any {
	return map[string]any{
		"path": "a.go", "start_line": 4, "end_line": 5, "severity": severity, "category": "correctness",
		"confidence": 0.9, "body": body, "evidence_lines": []int{4}, "counterexample": "지적 모델의 반례",
	}
}

// verifyTimeout은 rules/review.yaml의 verifier.timeout_seconds와 같다. 응답 정리는 CPU를 쓰므로
// 부하가 큰 장비에서 -race로 돌리면 30초를 넘는다. 시간 초과를 보는 테스트는 따로 줄인다.
const verifyTimeout = 480

// newVerifyCase는 head에서 a.go를 더한 저장소에 context를 돌린 것이다.
func newVerifyCase(t *testing.T) *verifyCase {
	t.Helper()
	ctx := newContextFixture(t, map[string]string{"AGENTS.md": "base rule\n"}, map[string]string{"a.go": verifyHead})
	return &verifyCase{
		repo: ctx.repo, base: ctx.base, head: ctx.head, contextDir: ctx.contextDir, findings: []map[string]any{verifyFinding("지적", "high")},
		provider: fakeProvider, key: testModelKey, maxFindings: 20, maxBytes: 1 << 18, timeout: verifyTimeout, reply: answer(sourceClaim),
	}
}

type verifyRun struct {
	code        int
	stderr, out string
	run         model.Run
	file        verdictsFile
	client      *verifyClient
	findings    string
}

func (c *verifyCase) verify(t *testing.T) verifyRun {
	t.Helper()
	if c.key != testModelKey {
		t.Setenv(modelKeyEnv, c.key)
	}
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	if err := os.Mkdir(rules, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rules, "severity.yaml", "version: 1\nrules: []\n")
	writeFile(t, rules, "review.yaml", analyzeReview+
		"finder:\n  max_input_bytes: 1000\n  max_output_tokens: 100\n  timeout_seconds: 30\n"+
		fmt.Sprintf("verifier:\n  max_findings: %d\n  max_file_bytes: %d\n  max_output_tokens: 100\n  timeout_seconds: %d\n",
			c.maxFindings, c.maxBytes, c.timeout)+testPublishRules)
	data, err := json.Marshal(map[string]any{"findings": c.findings})
	if err != nil {
		t.Fatal(err)
	}
	findings := writeFile(t, dir, "findings.json", string(data))
	out, runOut := filepath.Join(dir, "verdicts.json"), filepath.Join(dir, "verifier.json")
	client := &verifyClient{reply: c.reply}
	factory := func(provider, key string) (model.Client, error) {
		if provider != fakeProvider {
			return newClient(provider, key)
		}
		return client, nil
	}
	var stderr bytes.Buffer
	code := runVerify([]string{
		"--context", c.contextDir, "--repo-dir", c.repo.dir, "--findings", findings, "--provider", c.provider,
		"--model", "v", "--rules", rules, "--prompt", verifierPrompt, "--out", out, "--run-out", runOut,
	}, factory, &stderr)
	res := verifyRun{code: code, stderr: stderr.String(), out: out, client: client, findings: string(data)}
	if code != exitUsage {
		res.run = readJSON[model.Run](t, runOut)
	}
	if code == exitOK {
		res.file = readJSON[verdictsFile](t, out)
	}
	return res
}

func (r verifyRun) expectVerdicts(t *testing.T, want ...string) {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	var got []string
	for _, v := range r.file.Verdicts {
		got = append(got, string(v.Grade)+":"+string(v.Reason))
	}
	if !slices.Equal(got, want) {
		t.Errorf("verdicts = %v, want %v", got, want)
	}
}

func TestVerifyWritesVerdicts(t *testing.T) {
	c := newVerifyCase(t)
	c.findings = append(c.findings, map[string]any{
		"path": "a.go", "start_line": 90, "end_line": 90, "severity": "high", "category": "correctness",
		"confidence": 0.9, "body": "diff 밖", "evidence_lines": []int{90},
	})
	got := c.verify(t)
	got.expectVerdicts(t, "confirmed_by_source:")
	if got.file.Version != 1 || got.file.HeadSHA != c.head || got.file.Verdicts[0].ID != finding.ID("a.go", 4, 5, "지적") {
		t.Errorf("file = %+v", got.file)
	}
	r := got.run
	if r.Stage != "verifier" || r.Status != "success" || r.Reason != "" || r.Calls != 1 || r.Provider != fakeProvider ||
		r.RequestModel != "v" || r.ResponseModel != "fake-v" || r.InputTokens != 5 || r.OutputTokens != 2 ||
		r.CostUSD == nil || *r.CostUSD != 0.5 || r.PromptVersion != model.PromptVersion([]byte(readSource(t, verifierPrompt))) ||
		len(r.RuleVersion) != 12 || r.Verdicts["confirmed_by_source"] != 1 || len(r.Verdicts) != 4 {
		t.Errorf("run = %+v", r)
	}
	req := got.client.requests[0]
	if req.System != readSource(t, verifierPrompt) || req.Model != "v" || req.MaxOutputTokens != 100 {
		t.Errorf("request = %+v", req)
	}
}

func TestVerifyInputOmitsScores(t *testing.T) {
	c := newVerifyCase(t)
	writeFile(t, c.contextDir, "test.json", `{"version":1,"status":"failed","exit_code":1,"log_tail":"--- FAIL: TestF\n"}`)
	user := c.verify(t).client.requests[0].User
	for _, want := range []string{
		"===== BEGIN finding sha256=", `"path":"a.go"`, `"body":"지적"`, `"evidence_lines":[4]`, `"counterexample":"지적 모델의 반례"`,
		"===== BEGIN file sha256=", "4\t\tif err != nil {", "===== BEGIN test sha256=", "status: failed\n--- FAIL: TestF\n",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("%q가 없다:\n%s", want, user)
		}
	}
	for _, banned := range []string{"severity", "category", "confidence", "high", "correctness", "0.9", "diff --git", "base rule", "@@"} {
		if strings.Contains(user, banned) {
			t.Errorf("%q가 들어 있다:\n%s", banned, user)
		}
	}
}

func TestVerifyReadsHeadBlob(t *testing.T) {
	c := newVerifyCase(t)
	writeFile(t, c.repo.dir, "a.go", "working tree\n")
	got := c.verify(t)
	got.expectVerdicts(t, "confirmed_by_source:")
	if user := got.client.requests[0].User; strings.Contains(user, "working tree") {
		t.Errorf("작업 폴더를 읽었다:\n%s", user)
	}
	c.repo.git("checkout", "-q", "-f", c.base)
	c.verify(t).expectVerdicts(t, "confirmed_by_source:")
}

func TestVerifyFileUnavailable(t *testing.T) {
	for name, content := range map[string]string{"symlink": "-> AGENTS.md", "not_utf8": "package a\n\nfunc F() {\n\tif \xff {\n\t\treturn\n\t}\n}\n"} {
		t.Run(name, func(t *testing.T) {
			c := newVerifyCase(t)
			// diff는 그대로 두고 판정 대상 커밋의 파일만 바꾼다.
			if err := os.Remove(filepath.Join(c.repo.dir, "a.go")); err != nil {
				t.Fatal(err)
			}
			c.setHead(t, c.repo.commit(map[string]string{"a.go": content}))
			got := c.verify(t)
			got.expectVerdicts(t, "unverified:file_unavailable")
			if len(got.client.requests) != 0 || got.run.Calls != 0 || got.run.Status != "success" {
				t.Errorf("requests=%d run=%+v", len(got.client.requests), got.run)
			}
		})
	}
	t.Run("missing", func(t *testing.T) {
		c := newVerifyCase(t)
		c.setHead(t, c.base)
		c.verify(t).expectVerdicts(t, "unverified:file_unavailable")
	})
}

// setHead는 context의 meta.json이 가리키는 head를 바꾼다.
func (c *verifyCase) setHead(t *testing.T, head string) {
	t.Helper()
	meta := readJSON[contextMeta](t, filepath.Join(c.contextDir, "meta.json"))
	meta.HeadSHA = head
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, c.contextDir, "meta.json", string(data))
}

func TestVerifyFileSizeLimit(t *testing.T) {
	c := newVerifyCase(t)
	c.maxBytes = len(verifyHead)
	c.verify(t).expectVerdicts(t, "confirmed_by_source:")
	c.maxBytes--
	got := c.verify(t)
	got.expectVerdicts(t, "unverified:file_too_large")
	if len(got.client.requests) != 0 {
		t.Errorf("requests=%d", len(got.client.requests))
	}
}

func TestVerifyLimitsCalls(t *testing.T) {
	c := newVerifyCase(t)
	c.maxFindings = 2
	c.findings = []map[string]any{
		verifyFinding("낮음", "low"), verifyFinding("높음 1", "high"), verifyFinding("중간", "medium"), verifyFinding("높음 2", "high"),
	}
	got := c.verify(t)
	// 심각도 높은 둘을 부르고 결과는 입력 순서다.
	got.expectVerdicts(t, "unverified:over_limit", "confirmed_by_source:", "unverified:over_limit", "confirmed_by_source:")
	if len(got.client.requests) != 2 || got.run.Calls != 2 || got.run.Status != "success" {
		t.Errorf("requests=%d run=%+v", len(got.client.requests), got.run)
	}
}

func TestVerifyParallelLimit(t *testing.T) {
	c := newVerifyCase(t)
	c.findings = nil
	for i := range 12 {
		c.findings = append(c.findings, verifyFinding(fmt.Sprintf("지적 %d", i), "high"))
	}
	var mu sync.Mutex
	running, peak := 0, 0
	release := make(chan struct{})
	c.reply = func(ctx context.Context, req model.Request) (model.Response, error) {
		mu.Lock()
		running++
		if running > peak {
			peak = running
		}
		if running == maxParallelChecks {
			select {
			case <-release:
			default:
				close(release)
			}
		}
		mu.Unlock()
		// 한도만큼 함께 떠 있어야 풀린다.
		select {
		case <-release:
		case <-ctx.Done():
		}
		mu.Lock()
		running--
		mu.Unlock()
		return answer(sourceClaim)(ctx, req)
	}
	got := c.verify(t)
	if got.code != 0 || got.run.Status != "success" || got.run.Calls != 12 || peak != 4 {
		t.Errorf("code=%d run=%+v peak=%d", got.code, got.run, peak)
	}
}

// 호출 하나라도 실패하면 상태가 그 실패를 말하고, 여럿이면 failure, timeout, undecidable 순서다.
func TestVerifyRunStatus(t *testing.T) {
	block := func(ctx context.Context) (model.Response, error) {
		<-ctx.Done()
		return model.Response{}, ctx.Err()
	}
	reply := func(ctx context.Context, req model.Request) (model.Response, error) {
		switch {
		case strings.Contains(req.User, `"body":"오류"`):
			return model.Response{}, errors.New("boom")
		case strings.Contains(req.User, `"body":"느림"`):
			return block(ctx)
		case strings.Contains(req.User, `"body":"깨짐"`):
			return answer("글")(ctx, req)
		case strings.Contains(req.User, `"body":"잘림"`):
			r, err := answer(sourceClaim)(ctx, req)
			r.Truncated = true
			return r, err
		case strings.Contains(req.User, `"body":"긺"`):
			return answer(sourceClaim+strings.Repeat(" ", maxClaimBytes))(ctx, req)
		}
		return answer(sourceClaim)(ctx, req)
	}
	for _, c := range []struct {
		status, reason string
		bodies         []string
		want           []string
	}{
		{"failure", "call_failed", []string{"깨짐", "느림", "오류"},
			[]string{"unverified:bad_output", "unverified:timeout", "unverified:call_failed"}},
		{"timeout", "timeout", []string{"깨짐", "느림", "정상"},
			[]string{"unverified:bad_output", "unverified:timeout", "confirmed_by_source:"}},
		{"undecidable", "bad_output", []string{"깨짐", "잘림", "긺", "정상"},
			[]string{"unverified:bad_output", "unverified:bad_output", "unverified:bad_output", "confirmed_by_source:"}},
	} {
		t.Run(c.status, func(t *testing.T) {
			vc := newVerifyCase(t)
			vc.timeout, vc.reply, vc.findings = 1, reply, nil
			for _, body := range c.bodies {
				vc.findings = append(vc.findings, verifyFinding(body, "high"))
			}
			got := vc.verify(t)
			got.expectVerdicts(t, c.want...)
			if got.run.Status != c.status || got.run.Reason != c.reason || got.run.Calls != len(c.bodies) {
				t.Errorf("run = %+v", got.run)
			}
		})
	}
}

// 시간이 다 되면 아직 부르지 않은 지적은 부르지 않고 timeout으로 남긴다.
func TestVerifyTimeoutStopsCalls(t *testing.T) {
	c := newVerifyCase(t)
	c.timeout, c.findings = 1, nil
	for i := range 6 {
		c.findings = append(c.findings, verifyFinding(fmt.Sprintf("지적 %d", i), "high"))
	}
	c.reply = func(ctx context.Context, _ model.Request) (model.Response, error) {
		<-ctx.Done()
		return model.Response{}, ctx.Err()
	}
	got := c.verify(t)
	got.expectVerdicts(t, slices.Repeat([]string{"unverified:timeout"}, 6)...)
	if len(got.client.requests) != 4 || got.run.Calls != 4 || got.run.Status != "timeout" || got.run.CostUSD != nil {
		t.Errorf("requests=%d run=%+v", len(got.client.requests), got.run)
	}
}

// TestVerifyFailureNeverPublishesStatement는 이슈 완료 조건이다. 검증이 실패한 지적은 plan까지 모두 질문이다.
func TestVerifyFailureNeverPublishesStatement(t *testing.T) {
	for name, reply := range map[string]func(context.Context, model.Request) (model.Response, error){
		"error": func(context.Context, model.Request) (model.Response, error) {
			return model.Response{}, errors.New("boom")
		},
		"timeout": func(ctx context.Context, _ model.Request) (model.Response, error) {
			<-ctx.Done()
			return model.Response{}, ctx.Err()
		},
		"broken": answer(`{"claim":"supports"}`),
	} {
		t.Run(name, func(t *testing.T) {
			c := newVerifyCase(t)
			c.timeout, c.reply = 1, reply
			got := c.verify(t)
			if got.code != 0 {
				t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
			}
			rv, judged := c.plan(t, got)
			if len(rv.Comments) != 1 || len(judged.Accepted) != 1 || judged.Accepted[0].Form != "question" ||
				judged.Accepted[0].Grade != verify.Unverified {
				t.Fatalf("review = %+v judged = %+v", rv, judged)
			}
			body := rv.Comments[0].Body
			if !strings.Contains(body, "**[질문]") || !strings.Contains(body, unverifiedLead) || !strings.Contains(body, "확인: 미검증") {
				t.Errorf("body = %q", body)
			}
		})
	}
}

// TestVerifyLargeCounterexamplesReachPlan은 이슈 완료 조건이다. 모델이 큰 반례를 내도 verdicts.json이
// 분석 artifact의 항목 한도를 넘지 않아 plan이 지적을 게시한다.
func TestVerifyLargeCounterexamplesReachPlan(t *testing.T) {
	t.Parallel()
	const count = 20 // 저장소 규칙의 max_findings
	c := newVerifyCase(t)
	c.findings = nil
	for i := range count {
		c.findings = append(c.findings, verifyFinding(fmt.Sprintf("지적 %d", i), "high"))
	}
	c.reply = answer(`{"evidence":[{"line":4,"quote":"if err != nil {"}],"counterexample":"` +
		strings.Repeat("<", 32000) + `","test":null,"claim":"contradicts"}`)
	got := c.verify(t)
	got.expectVerdicts(t, slices.Repeat([]string{"unverified:source_refutation"}, count)...)
	if rv, judged := c.plan(t, got); len(rv.Comments) != count || len(judged.Accepted) != count {
		t.Errorf("댓글 %d개, 지적 %d건", len(rv.Comments), len(judged.Accepted))
	}
}

// TestVerifyLargeEvidenceReachesPlan은 이슈 완료 조건이다(#55). U+2028은 JSON에서 세 바이트가 여섯 바이트로 늘어난다.
// 근거를 그 글자로 응답 한도까지 채워도 verdicts.json이 분석 artifact의 항목 한도를 넘지 않는다.
func TestVerifyLargeEvidenceReachesPlan(t *testing.T) {
	t.Parallel()
	const (
		count  = 20 // 저장소 규칙의 max_findings
		filler = "\u2028"
		good   = `{"line":4,"quote":"if err != nil {"}`
	)
	fill := func(parts int, build func(string) string) string {
		return build(strings.Repeat(filler, (maxClaimBytes-len(build("")))/len(filler)/parts))
	}
	for name, c := range map[string]struct{ text, want string }{
		"one_quote": {fill(1, func(s string) string {
			return `{"evidence":[{"line":4,"quote":"` + s + `"}],"counterexample":"","test":null,"claim":"supports"}`
		}), "unverified:evidence_mismatch"},
		"many_quotes": {fill(20, func(s string) string {
			quotes := slices.Repeat([]string{`{"line":4,"quote":"` + s + `"}`}, 20)
			return `{"evidence":[` + strings.Join(quotes, ",") + `],"counterexample":"","test":null,"claim":"supports"}`
		}), "unverified:evidence_mismatch"},
		"test_name": {fill(1, func(s string) string {
			return `{"evidence":[` + good + `],"counterexample":"","test":{"name":"` + s + `","log_line":"l"},"claim":"supports"}`
		}), "confirmed_by_source:"},
		"log_line": {fill(1, func(s string) string {
			return `{"evidence":[` + good + `],"counterexample":"","test":{"name":"T","log_line":"` + s + `"},"claim":"supports"}`
		}), "confirmed_by_source:"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			vc := newVerifyCase(t)
			vc.findings = nil
			for i := range count {
				vc.findings = append(vc.findings, verifyFinding(fmt.Sprintf("지적 %d", i), "high"))
			}
			vc.reply = answer(c.text)
			got := vc.verify(t)
			got.expectVerdicts(t, slices.Repeat([]string{c.want}, count)...)
			if size := len(readSource(t, got.out)); size > maxFindingsBytes {
				t.Errorf("verdicts.json이 %d바이트다", size)
			}
			if rv, judged := vc.plan(t, got); len(rv.Comments) != count || len(judged.Accepted) != count {
				t.Errorf("댓글 %d개, 지적 %d건", len(rv.Comments), len(judged.Accepted))
			}
		})
	}
}

// largestClaim은 응답 한도 안에서 판정 하나를 가장 크게 만드는 응답이다. U+2028은 응답의 세 바이트가 verdicts.json에서
// 여섯 바이트가 되고, 이스케이프한 제어 문자는 길이 한도에서 한 바이트로 세지만 파일에서는 여섯 바이트다.
// 근거를 20개로 나누면 들여쓰기도 가장 많이 붙는다.
func largestClaim(t *testing.T) string {
	t.Helper()
	const (
		wide    = "\u2028"
		control = `\u0001`
	)
	// 해석 뒤 500바이트씩 20개로 근거 한도 10000바이트를 채운다.
	quote := `{"line":4,"quote":"` + strings.Repeat(wide, 166) + strings.Repeat(control, 2) + `"}`
	quotes := strings.Join(slices.Repeat([]string{quote}, 20), ",")
	logLine := strings.Repeat(control, 2000)
	for n := 0; 3*n <= verify.MaxCounterexampleBytes; n++ {
		counterexample := strings.Repeat(wide, n) + strings.Repeat(control, verify.MaxCounterexampleBytes-3*n)
		text := `{"evidence":[` + quotes + `],"counterexample":"` + counterexample +
			`","test":{"name":"","log_line":"` + logLine + `"},"claim":"supports"}`
		if len(text) <= maxClaimBytes {
			return text
		}
	}
	t.Fatal("응답 한도에 드는 반례가 없다")
	return ""
}

// TestVerifyMaxFindingsReachesPlan은 이슈 완료 조건이다(#82). 규칙이 허용하는 가장 큰 max_findings에서 모든 응답이
// 판정을 가장 크게 만들고 나머지 지적이 over_limit으로 남아도 plan이 verdicts.json을 읽는다.
func TestVerifyMaxFindingsReachesPlan(t *testing.T) {
	t.Parallel()
	const count = 100 // finding.Validate가 받는 지적 수의 한도
	c := newVerifyCase(t)
	c.maxFindings = policy.MaxVerifierFindings
	c.findings = nil
	for i := range count {
		c.findings = append(c.findings, verifyFinding(fmt.Sprintf("지적 %d", i), "high"))
	}
	c.reply = answer(largestClaim(t))
	got := c.verify(t)
	got.expectVerdicts(t, append(
		slices.Repeat([]string{"unverified:evidence_mismatch"}, policy.MaxVerifierFindings),
		slices.Repeat([]string{"unverified:over_limit"}, count-policy.MaxVerifierFindings)...)...)
	// 한도에 걸려 버려진 값이 있으면 가장 큰 판정이 아니다.
	if v := got.file.Verdicts[0]; len(v.Evidence) != 20 || v.Test == nil || len(v.Counterexample) != verify.MaxCounterexampleBytes {
		t.Fatalf("근거 %d개, test 있음 %t, 반례 %d바이트", len(v.Evidence), v.Test != nil, len(v.Counterexample))
	}
	if size := len(readSource(t, got.out)); size > maxFindingsBytes {
		t.Errorf("verdicts.json이 %d바이트다", size)
	}
	if _, judged := c.plan(t, got); len(judged.Accepted) != count {
		t.Errorf("지적 %d건", len(judged.Accepted))
	}
}

// TestVerifyRejectsMaxFindingsAboveLimit은 상한을 넘는 설정이 모델을 부르기 전에 막히는지 본다(#82).
func TestVerifyRejectsMaxFindingsAboveLimit(t *testing.T) {
	t.Parallel()
	c := newVerifyCase(t)
	c.maxFindings = policy.MaxVerifierFindings + 1
	got := c.verify(t)
	if got.code != exitInput || got.run.Status != "failure" || got.run.Reason != "bad_input" || len(got.client.requests) != 0 {
		t.Errorf("code=%d run=%+v requests=%d", got.code, got.run, len(got.client.requests))
	}
	if !strings.Contains(got.stderr, "max_findings") {
		t.Errorf("stderr = %q", got.stderr)
	}
	if _, err := os.Stat(got.out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("verdicts.json이 남았다: %v", err)
	}
}

// everyoneRules는 저장소의 규칙에서 표시 대상만 everyone으로 바꾼 복사본이다. 게시 본문을 보려는 것이다.
func everyoneRules(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "severity.yaml", readSource(t, "../../rules/severity.yaml"))
	shipped := readSource(t, "../../rules/review.yaml")
	changed := strings.Replace(shipped, "audience: author", "audience: everyone", 1)
	if changed == shipped {
		t.Fatal("바꿀 표시 대상이 없다")
	}
	writeFile(t, dir, "review.yaml", changed)
	return dir
}

// plan은 context와 verify의 출력을 그대로 plan에 넣는다.
func (c *verifyCase) plan(t *testing.T, got verifyRun) (review, findingResult) {
	t.Helper()
	read := func(path string) string { return readSource(t, path) }
	data := zipBytes(t,
		zipEntry{name: "meta.json", body: read(filepath.Join(c.contextDir, "meta.json"))},
		zipEntry{name: "findings.json", body: got.findings},
		zipEntry{name: "verdicts.json", body: read(got.out)})
	prDir := t.TempDir()
	writeFile(t, prDir, "pull.json", `{"state":"open","head":{"sha":"`+c.head+`"},"base":{"ref":"main"},"changed_files":1}`)
	writeFile(t, prDir, "files.json", `[[{"filename":"a.go"}]]`)
	writeFile(t, prDir, "reviews.json", `[[]]`)
	writeFile(t, prDir, "comments.json", `[[]]`)
	writeFile(t, prDir, "pr.diff", read(filepath.Join(c.contextDir, "review.diff")))
	sum := sha256.Sum256(data)
	out := filepath.Join(t.TempDir(), "plan")
	code, _, stderr := exec(t, "plan", "--pr-dir", prDir, "--pr", "12", "--base-ref", "main", "--base", c.base, "--head", c.head,
		"--analysis-artifact", artifactDir(t, data), "--analysis-digest", hex.EncodeToString(sum[:]),
		"--rules", everyoneRules(t), "--out", out)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	return readJSON[review](t, filepath.Join(out, "review.json")), readJSON[findingResult](t, filepath.Join(out, "result.json"))
}

func TestVerifyNoFindings(t *testing.T) {
	c := newVerifyCase(t)
	c.findings = []map[string]any{}
	got := c.verify(t)
	got.expectVerdicts(t)
	if got.run.Status != "success" || got.run.Calls != 0 || got.run.CostUSD != nil || len(got.client.requests) != 0 {
		t.Errorf("run = %+v", got.run)
	}
	if !strings.Contains(readSource(t, got.out), `"verdicts": []`) {
		t.Error("verdicts는 빈 배열이어야 한다")
	}
}

func TestVerifyRefusesCustomerScope(t *testing.T) {
	c := newVerifyCase(t)
	path := filepath.Join(c.contextDir, "meta.json")
	meta := readJSON[contextMeta](t, path)
	meta.DataScope = "customer"
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, c.contextDir, "meta.json", string(data))
	c.verify(t).expectFailure(t, "data_scope")
}

func (r verifyRun) expectFailure(t *testing.T, reason string) {
	t.Helper()
	if r.code != 1 || r.run.Status != "failure" || r.run.Reason != reason || r.run.Calls != 0 ||
		len(r.client.requests) != 0 || len(r.run.Verdicts) != 0 || strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("code=%d run=%+v requests=%d stderr=%q, want %s", r.code, r.run, len(r.client.requests), r.stderr, reason)
	}
	assertNoFile(t, r.out)
}

func TestVerifySetupFailures(t *testing.T) {
	for reason, mutate := range map[string]func(*testing.T, *verifyCase){
		"no_api_key":       func(_ *testing.T, c *verifyCase) { c.key = "" },
		"unknown_provider": func(_ *testing.T, c *verifyCase) { c.provider = "none" },
		"bad_input":        func(t *testing.T, c *verifyCase) { writeFile(t, c.contextDir, "test.json", "x") },
	} {
		t.Run(reason, func(t *testing.T) {
			c := newVerifyCase(t)
			mutate(t, c)
			c.verify(t).expectFailure(t, reason)
		})
	}
	t.Run("no_head_commit", func(t *testing.T) {
		c := newVerifyCase(t)
		c.setHead(t, strings.Repeat("0", 40))
		c.verify(t).expectFailure(t, "bad_input")
	})
}

func TestVerifierPromptEvidenceFirst(t *testing.T) {
	prompt := readSource(t, verifierPrompt)
	_, example, ok := strings.Cut(prompt, `{"evidence":[{`)
	if !ok {
		t.Fatal("예시 JSON이 없다")
	}
	claim := strings.Index(example, `"claim"`)
	for _, first := range []string{"quote", "counterexample", "test"} {
		if at := strings.Index(example, `"`+first+`"`); at < 0 || claim < 0 || at > claim {
			t.Errorf("%s가 claim보다 앞이어야 한다", first)
		}
	}
}
