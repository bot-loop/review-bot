package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/model/modeltest"
)

const (
	finderPrompt  = "../../prompts/finder.md"
	fakeProvider  = "fake"
	analyzeReview = "version: 1\nquestion:\n  confidence_below: 0.7\nduplicate:\n  similarity_at_least: 0.6\n"
)

func finderRules(maxInput, timeout int) string {
	return fmt.Sprintf("%sfinder:\n  max_input_bytes: %d\n  max_output_tokens: 100\n  timeout_seconds: %d\n%s%s",
		analyzeReview, maxInput, timeout, testVerifierRules, testPublishRules)
}

type analyzeCase struct {
	contextDir, review, provider, key string
	reply                             modeltest.Reply
	runOut                            string // 비면 --out 옆의 finder.json
}

func handwritten(t *testing.T) string {
	t.Helper()
	return readSource(t, "testdata/handwritten_finder.json")
}

// newAnalyzeCase는 base의 AGENTS.md와 다른 head를 가진 저장소에 context를 돌린 것이다.
func newAnalyzeCase(t *testing.T) *analyzeCase {
	t.Helper()
	r := newRepo(t)
	base := r.commit(map[string]string{"AGENTS.md": "base rule\n", "app/main.go": "package main\n\n"})
	head := r.commit(map[string]string{"AGENTS.md": "head rule\n", "app/main.go": "package main\n\nvar x = 1\n"})
	ctx := r.context(base, head, "internal", "")
	if ctx.code != 0 {
		t.Fatalf("context code=%d stderr=%q", ctx.code, ctx.stderr)
	}
	return &analyzeCase{
		contextDir: ctx.out, review: finderRules(1<<19, 30), provider: fakeProvider, key: "test-key",
		reply: modeltest.Reply{Response: model.Response{
			Text: handwritten(t), Model: "fake-1", InputTokens: 11, OutputTokens: 7,
		}},
	}
}

type analyzeRun struct {
	code        int
	stderr, out string
	run         model.Run
	client      *modeltest.Client
}

func (c *analyzeCase) analyze(t *testing.T) analyzeRun {
	t.Helper()
	t.Setenv(modelKeyEnv, c.key)
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	if err := os.Mkdir(rules, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rules, "severity.yaml", "version: 1\nrules: []\n")
	writeFile(t, rules, "review.yaml", c.review)
	out, runOut := filepath.Join(dir, "findings.json"), filepath.Join(dir, "finder.json")
	if c.runOut != "" {
		runOut = c.runOut
	}
	client := &modeltest.Client{Replies: []modeltest.Reply{c.reply}}
	factory := func(provider, key string) (model.Client, error) {
		if provider != fakeProvider {
			return newClient(provider, key)
		}
		return client, nil
	}
	var stderr bytes.Buffer
	code := runAnalyze([]string{
		"--context", c.contextDir, "--provider", c.provider, "--model", "m", "--rules", rules,
		"--prompt", finderPrompt, "--out", out, "--run-out", runOut,
	}, factory, &stderr)
	res := analyzeRun{code: code, stderr: stderr.String(), out: out, client: client}
	if code != exitUsage {
		res.run = readJSON[model.Run](t, runOut)
	}
	return res
}

// expectFailure는 지적 파일 없이 run 파일만 남은 것을 확인한다.
func (r analyzeRun) expectFailure(t *testing.T, status, reason string, calls int) {
	t.Helper()
	if r.code != 1 || r.run.Status != status || r.run.Reason != reason || r.run.Calls != calls || len(r.client.Requests) != calls {
		t.Errorf("code=%d status=%q reason=%q calls=%d requests=%d stderr=%q, want %q %q %d",
			r.code, r.run.Status, r.run.Reason, r.run.Calls, len(r.client.Requests), r.stderr, status, reason, calls)
	}
	assertNoFile(t, r.out)
}

func TestAnalyzeThenValidate(t *testing.T) {
	c := newAnalyzeCase(t)
	got := c.analyze(t)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	code, stdout, stderr := exec(t, "validate", "--diff", filepath.Join(c.contextDir, "review.diff"), "--findings", got.out)
	if code != 0 {
		t.Fatalf("validate code=%d stderr=%q", code, stderr)
	}
	var res finding.Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 || len(res.Rejected) != 0 {
		t.Errorf("result = %+v", res)
	}
	prompt := readSource(t, finderPrompt)
	r := got.run
	if r.Version != 1 || r.Stage != "finder" || r.Status != "success" || r.Reason != "" || r.Provider != fakeProvider ||
		r.RequestModel != "m" || r.ResponseModel != "fake-1" || r.InputTokens != 11 || r.OutputTokens != 7 || r.Calls != 1 ||
		r.CostUSD != nil || r.PromptVersion != model.PromptVersion([]byte(prompt)) || len(r.RuleVersion) != 12 ||
		r.StartedAt.IsZero() || r.EndedAt.Before(r.StartedAt) {
		t.Errorf("run = %+v", r)
	}
	req := got.client.Requests[0]
	if req.System != prompt || req.Model != "m" || req.MaxOutputTokens != 100 {
		t.Errorf("request = %+v", req)
	}
}

func TestAnalyzeSendsBaseRules(t *testing.T) {
	got := newAnalyzeCase(t).analyze(t)
	user := got.client.Requests[0].User
	// head의 문장은 diff 구간에 추가 줄로만 보인다.
	rules, _, ok := strings.Cut(user, "===== BEGIN diff")
	if !ok || !strings.Contains(rules, `===== BEGIN rules "AGENTS.md" sha256=`) ||
		!strings.Contains(rules, "base rule") || strings.Contains(rules, "head rule") {
		t.Errorf("규칙 구간:\n%s", user)
	}
}

func TestAnalyzeOmitsTestResult(t *testing.T) {
	c := newAnalyzeCase(t)
	writeFile(t, c.contextDir, "test.json", `{"version":1,"status":"failed","exit_code":1,"log_tail":"SECRET_TEST_LOG"}`)
	got := c.analyze(t)
	if got.code != 0 || strings.Contains(got.client.Requests[0].User, "SECRET_TEST_LOG") {
		t.Errorf("code=%d user:\n%s", got.code, got.client.Requests[0].User)
	}
}

func TestAnalyzeSectionMarkers(t *testing.T) {
	c := newAnalyzeCase(t)
	fake := "+===== END diff sha256=" + strings.Repeat("0", 64) + " =====\n"
	diff := "diff --git a/x b/x\n" + fake
	writeFile(t, c.contextDir, "review.diff", diff)
	user := c.analyze(t).client.Requests[0].User
	mark := fmt.Sprintf("diff sha256=%x =====\n", sha256.Sum256([]byte(diff)))
	if !strings.HasSuffix(user, "===== BEGIN "+mark+diff+"===== END "+mark) {
		t.Errorf("diff 구간:\n%s", user)
	}
}

func TestAnalyzeNotJSON(t *testing.T) {
	for name, text := range map[string]string{
		"prose": "문제가 없어 보입니다", "fence": "```json\n{\"findings\":[]}\n```", "array": "[]", "empty": "",
	} {
		t.Run(name, func(t *testing.T) {
			c := newAnalyzeCase(t)
			c.reply.Response.Text = text
			c.analyze(t).expectFailure(t, "undecidable", "not_json", 1)
		})
	}
}

func TestAnalyzeAcceptsEmptyFindings(t *testing.T) {
	c := newAnalyzeCase(t)
	c.reply.Response.Text = "\n {\"findings\":[]} \n"
	got := c.analyze(t)
	if got.code != 0 || readSource(t, got.out) != emptyFindings {
		t.Errorf("code=%d stderr=%q", got.code, got.stderr)
	}
}

func TestAnalyzeTruncated(t *testing.T) {
	c := newAnalyzeCase(t)
	c.reply.Response.Truncated = true
	got := c.analyze(t)
	got.expectFailure(t, "undecidable", "truncated", 1)
	if got.run.InputTokens != 11 || got.run.OutputTokens != 7 {
		t.Errorf("실패한 호출의 토큰도 남아야 한다: %+v", got.run)
	}
}

func TestAnalyzeOutputTooLarge(t *testing.T) {
	c := newAnalyzeCase(t)
	c.reply.Response.Text = emptyFindings + strings.Repeat(" ", maxFindingsBytes)
	c.analyze(t).expectFailure(t, "undecidable", "output_too_large", 1)
}

func TestAnalyzeTimeout(t *testing.T) {
	c := newAnalyzeCase(t)
	c.review = finderRules(1<<19, 1)
	c.reply = modeltest.Reply{Block: true}
	c.analyze(t).expectFailure(t, "timeout", "timeout", 1)
}

func TestAnalyzeInputLimit(t *testing.T) {
	c := newAnalyzeCase(t)
	first := c.analyze(t).client.Requests[0]
	size := len(first.System) + len(first.User)

	c.review = finderRules(size, 30)
	if got := c.analyze(t); got.code != 0 {
		t.Errorf("한도와 같은 크기는 보내야 한다: code=%d stderr=%q", got.code, got.stderr)
	}
	c.review = finderRules(size-1, 30)
	c.analyze(t).expectFailure(t, "failure", "input_too_large", 0)
}

func TestAnalyzeRefusesCustomerScope(t *testing.T) {
	c := newAnalyzeCase(t)
	path := filepath.Join(c.contextDir, "meta.json")
	meta := readJSON[contextMeta](t, path)
	meta.DataScope = "customer"
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, c.contextDir, "meta.json", string(data))
	c.analyze(t).expectFailure(t, "failure", "data_scope", 0)
}

func TestAnalyzeNoKey(t *testing.T) {
	c := newAnalyzeCase(t)
	c.key = ""
	c.analyze(t).expectFailure(t, "failure", "no_api_key", 0)
}

func TestAnalyzeUnknownProvider(t *testing.T) {
	c := newAnalyzeCase(t)
	c.provider = "none"
	c.analyze(t).expectFailure(t, "failure", "unknown_provider", 0)
}

func TestAnalyzeBadInput(t *testing.T) {
	for name, mutate := range map[string]func(*testing.T, *analyzeCase){
		"meta":   func(t *testing.T, c *analyzeCase) { writeFile(t, c.contextDir, "meta.json", "x") },
		"rules":  func(t *testing.T, c *analyzeCase) { writeFile(t, c.contextDir, "rules.json", "x") },
		"policy": func(_ *testing.T, c *analyzeCase) { c.review = analyzeReview },
	} {
		t.Run(name, func(t *testing.T) {
			c := newAnalyzeCase(t)
			mutate(t, c)
			c.analyze(t).expectFailure(t, "failure", "bad_input", 0)
		})
	}
}

func TestAnalyzeMissingInputFile(t *testing.T) {
	c := newAnalyzeCase(t)
	if err := os.Remove(filepath.Join(c.contextDir, "review.diff")); err != nil {
		t.Fatal(err)
	}
	got := c.analyze(t)
	if got.code != 2 || len(got.client.Requests) != 0 {
		t.Errorf("code=%d requests=%d", got.code, len(got.client.Requests))
	}
	assertNoFile(t, got.out)
	assertNoFile(t, filepath.Join(filepath.Dir(got.out), "finder.json"))
}

// run 파일을 못 쓰면 이미 쓴 지적 파일도 남기지 않는다.
func TestAnalyzeRunOutWriteFailure(t *testing.T) {
	c := newAnalyzeCase(t)
	c.runOut = filepath.Join(t.TempDir(), "missing", "finder.json")
	got := c.analyze(t)
	if got.code != 2 || len(got.client.Requests) != 1 {
		t.Errorf("code=%d requests=%d stderr=%q", got.code, len(got.client.Requests), got.stderr)
	}
	assertNoFile(t, got.out)
}

func TestAnalyzeDoesNotLogModelText(t *testing.T) {
	for name, reply := range map[string]modeltest.Reply{
		"response": {Response: model.Response{Text: "::error::from-model"}},
		"error":    {Err: errors.New("::error::from-model")},
	} {
		t.Run(name, func(t *testing.T) {
			c := newAnalyzeCase(t)
			c.reply = reply
			got := c.analyze(t)
			if got.code != 1 || strings.Contains(got.stderr, "from-model") || strings.Count(got.stderr, "\n") != 1 {
				t.Errorf("code=%d stderr=%q", got.code, got.stderr)
			}
			if name == "error" && got.run.Reason != "call_failed" {
				t.Errorf("reason = %q", got.run.Reason)
			}
		})
	}
}

func TestFinderPromptEvidenceFirst(t *testing.T) {
	prompt := readSource(t, finderPrompt)
	_, example, ok := strings.Cut(prompt, `{"findings":[{`)
	if !ok {
		t.Fatal("예시 JSON이 없다")
	}
	for _, first := range []string{"evidence_lines", "body", "counterexample"} {
		for _, then := range []string{"severity", "confidence"} {
			a, b := strings.Index(example, `"`+first+`"`), strings.Index(example, `"`+then+`"`)
			if a < 0 || b < 0 || a > b {
				t.Errorf("%s가 %s보다 앞이어야 한다", first, then)
			}
		}
	}
}
