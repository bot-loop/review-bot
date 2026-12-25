package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/eval"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/model/modeltest"
)

const (
	evalFixtures = "../../eval/testdata/goldset"
	evalKeyEnv   = "EVAL_TEST_KEY"
)

type evalCase struct {
	dir, goldset string
	replies      []modeltest.Reply
}

// newEvalCase는 설정 둘(a, b)과 프롬프트·규칙을 임시 폴더에 둔다. 경로는 설정 폴더 기준 상대 경로다.
func newEvalCase(t *testing.T) *evalCase {
	t.Helper()
	t.Setenv(evalKeyEnv, "test-key")
	dir := t.TempDir()
	for _, sub := range []string{"configs", "rules", "prompts"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(dir, "rules"), "severity.yaml", "version: 1\nrules: []\n")
	writeFile(t, filepath.Join(dir, "rules"), "review.yaml", finderRules(1<<19, 30))
	writeFile(t, filepath.Join(dir, "prompts"), "finder.md", "prompt\n")
	c := &evalCase{dir: dir, goldset: evalFixtures}
	c.config(t, "a", "baseline", "model-a")
	c.config(t, "b", "candidate", "model-b")
	return c
}

func (c *evalCase) config(t *testing.T, file, name, modelName string) {
	t.Helper()
	writeFile(t, filepath.Join(c.dir, "configs"), file+".yaml", "version: 1\nname: "+name+"\nprovider: "+fakeProvider+
		"\nmodel: "+modelName+"\nprompt: ../prompts/finder.md\nrules: ../rules\napi_key_env: "+evalKeyEnv+"\n")
}

func (c *evalCase) args(out string, extra ...string) []string {
	return append([]string{
		"--goldset", c.goldset, "--config", filepath.Join(c.dir, "configs", "a.yaml"),
		"--config", filepath.Join(c.dir, "configs", "b.yaml"), "--runs", "2", "--out", out,
	}, extra...)
}

type evalRun struct {
	code        int
	stderr, out string
	client      *modeltest.Client
}

func runEvalArgs(t *testing.T, c *evalCase, args []string) evalRun {
	t.Helper()
	client := &modeltest.Client{Replies: c.replies}
	factory := func(provider, key string) (model.Client, error) {
		if provider != fakeProvider {
			return newClient(provider, key)
		}
		return client, nil
	}
	var stderr bytes.Buffer
	code := runEval(args, factory, &stderr)
	return evalRun{code: code, stderr: stderr.String(), client: client}
}

func (c *evalCase) eval(t *testing.T, extra ...string) evalRun {
	t.Helper()
	out := filepath.Join(t.TempDir(), "eval")
	got := runEvalArgs(t, c, c.args(out, extra...))
	got.out = out
	return got
}

func (r evalRun) file(t *testing.T, name string) string {
	t.Helper()
	return readSource(t, filepath.Join(r.out, name))
}

func (r evalRun) result(t *testing.T) eval.Result {
	t.Helper()
	return readJSON[eval.Result](t, filepath.Join(r.out, "eval.json"))
}

func (r evalRun) records(t *testing.T) []record.Run {
	t.Helper()
	var out []record.Run
	for _, line := range strings.Split(strings.TrimSuffix(r.file(t, "runs.jsonl"), "\n"), "\n") {
		if line == "" {
			continue
		}
		run, err := record.DecodeRun(strings.NewReader(line))
		if err != nil {
			t.Fatal(err)
		}
		if err := run.Validate([]string{fakeProvider}); err != nil {
			t.Fatal(err)
		}
		out = append(out, run)
	}
	return out
}

// hit은 path의 start~end를 가리키는 지적 하나를 만든다.
func hit(path string, start, end int, body string) map[string]any {
	return map[string]any{
		"path": path, "start_line": start, "end_line": end, "severity": "high", "category": "correctness",
		"confidence": 0.9, "body": body, "evidence_lines": []int{start},
	}
}

func reply(t *testing.T, cost *float64, findings ...map[string]any) modeltest.Reply {
	t.Helper()
	data, err := json.Marshal(map[string]any{"findings": append([]map[string]any{}, findings...)})
	if err != nil {
		t.Fatal(err)
	}
	return modeltest.Reply{Response: model.Response{Text: string(data), Model: "fake-1", InputTokens: 11, OutputTokens: 7, CostUSD: cost}}
}

// twoCases는 nil-response, off-by-one 순서의 8회 응답이다. 회차 안에서는 A, B 순이다.
// A는 nil-response를 한 번만 맞히고 off-by-one은 못 맞힌다. B는 둘 다 맞힌다.
func twoCases(t *testing.T, cost *float64) []modeltest.Reply {
	t.Helper()
	nilHit := hit("app/client.go", 12, 12, "nil")
	offHit := hit("app/page.go", 6, 6, "off")
	wrong := hit("app/client.go", 9, 9, "wrong")
	return []modeltest.Reply{
		reply(t, cost, nilHit, wrong), reply(t, cost, nilHit), reply(t, cost), reply(t, cost, nilHit),
		reply(t, cost), reply(t, cost, offHit), reply(t, cost), reply(t, cost, offHit),
	}
}

func TestEvalTwoCases(t *testing.T) {
	c := newEvalCase(t)
	cost := 0.5
	c.replies = twoCases(t, &cost)
	got := c.eval(t, "--include-drafts")
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	var order []string
	for _, req := range got.client.Requests {
		file := "page"
		if strings.Contains(req.User, "app/client.go") {
			file = "client"
		}
		order = append(order, file+" "+req.Model)
		if req.System != "prompt\n" || req.MaxOutputTokens != 100 || !strings.HasPrefix(req.User, "===== BEGIN diff ") {
			t.Errorf("request = %+v", req)
		}
	}
	wantOrder := []string{
		"client model-a", "client model-b", "client model-a", "client model-b",
		"page model-a", "page model-b", "page model-a", "page model-b",
	}
	if !slices.Equal(order, wantOrder) {
		t.Errorf("order = %v", order)
	}

	res := got.result(t)
	if res.Version != 1 || res.Runs != 2 || len(res.Configs) != 2 || len(res.Cases) != 2 || len(res.Skipped) != 0 {
		t.Fatalf("result = %+v", res)
	}
	if a := res.Configs[0]; a.Key != "A" || a.Name != "baseline" || a.Model != "model-a" ||
		a.PromptVersion != model.PromptVersion([]byte("prompt\n")) || len(a.RuleVersion) != 12 {
		t.Errorf("config = %+v", a)
	}
	// 사례별 {탐지, 오탐}: A1, B1, A2, B2
	for i, want := range [][4][2]int{{{1, 1}, {1, 0}, {0, 0}, {1, 0}}, {{0, 0}, {1, 0}, {0, 0}, {1, 0}}} {
		cr := res.Cases[i]
		for j, run := range cr.Runs {
			if *run.Detected != want[j][0] || *run.FalsePositives != want[j][1] || *run.CostUSD != cost ||
				run.Config != []string{"A", "B"}[j%2] || run.Run != j/2+1 {
				t.Errorf("%s run %d = %+v", cr.Case, j, run)
			}
		}
		if !cr.Draft || cr.Expected != 1 {
			t.Errorf("case = %+v", cr)
		}
	}
	if res.Cases[0].DetectedComparison != eval.Overlap || res.Cases[1].DetectedComparison != eval.BBetter ||
		res.Cases[0].FalsePositiveComparison != eval.Overlap {
		t.Errorf("comparisons = %+v", res.Cases)
	}
	md := got.file(t, "eval.md")
	for _, want := range []string{"| A baseline | 1 | 1/1 | 1 | 0 | 0.5 |", "| b_better | 1 | 0 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("%q가 없다:\n%s", want, md)
		}
	}

	records := got.records(t)
	if len(records) != 8 {
		t.Fatalf("records = %d", len(records))
	}
	attrs := records[7].Attrs
	if attrs[record.TaskKey] != "goldset/off-by-one" || attrs[record.ReviewSHA] != "0000000000000000000000000000000000000004" ||
		attrs[record.ExpectedSource] != "human" || attrs[record.Trigger] != "human" || attrs[record.PRNumber] != nil {
		t.Errorf("attrs = %v", attrs)
	}
}

// approve는 임시 정답 폴더에 승인한 nil-response와 초안 off-by-one을 둔다.
func approve(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(evalFixtures)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "nil-response", "expected.yaml")
	text := strings.Replace(readSource(t, path), "approved_by: []", "approved_by: [reviewer-login]", 1)
	writeFile(t, filepath.Dir(path), "expected.yaml", text)
	return dir
}

func TestEvalSkipsDrafts(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	c.replies = twoCases(t, nil)[:4]
	got := c.eval(t)
	if got.code != 0 || len(got.client.Requests) != 4 {
		t.Fatalf("code=%d requests=%d stderr=%q", got.code, len(got.client.Requests), got.stderr)
	}
	res := got.result(t)
	if len(res.Cases) != 1 || res.Cases[0].Case != "nil-response" || res.Cases[0].Draft ||
		!slices.Equal(res.Skipped, []eval.Skipped{{Case: "off-by-one", Reason: "draft"}}) {
		t.Errorf("result = %+v", res)
	}
}

func TestEvalUsageErrors(t *testing.T) {
	replaceConfig := func(old, replacement string) func(*testing.T, *evalCase, []string) []string {
		return func(t *testing.T, c *evalCase, args []string) []string {
			dir := filepath.Join(c.dir, "configs")
			text := readSource(t, filepath.Join(dir, "b.yaml"))
			if !strings.Contains(text, old) {
				t.Fatalf("%q가 없다", old)
			}
			writeFile(t, dir, "b.yaml", strings.Replace(text, old, replacement, 1))
			return args
		}
	}
	set := func(flag, value string) func(*testing.T, *evalCase, []string) []string {
		return func(_ *testing.T, _ *evalCase, args []string) []string {
			args[slices.Index(args, flag)+1] = value
			return args
		}
	}
	none := filepath.Join(t.TempDir(), "none")
	for name, tc := range map[string]struct {
		mutate func(*testing.T, *evalCase, []string) []string
		code   int
	}{
		"one_run":       {set("--runs", "1"), exitUsage},
		"no_runs_value": {set("--runs", "x"), exitUsage},
		"one_config": {func(_ *testing.T, _ *evalCase, args []string) []string {
			i := slices.Index(args, "--config")
			return slices.Delete(args, i, i+2)
		}, exitUsage},
		"three_configs": {func(_ *testing.T, _ *evalCase, args []string) []string {
			return append(args, "--config", args[slices.Index(args, "--config")+1])
		}, exitUsage},
		"extra_argument": {func(_ *testing.T, _ *evalCase, args []string) []string { return append(args, "x") }, exitUsage},
		"out_exists": {func(t *testing.T, _ *evalCase, args []string) []string {
			args[slices.Index(args, "--out")+1] = t.TempDir()
			return args
		}, exitUsage},
		"out_parent_missing": {set("--out", filepath.Join(none, "eval")), exitUsage},
		"missing_goldset":    {set("--goldset", none), exitUsage},
		"missing_config":     {set("--config", none), exitUsage},
		"missing_prompt":     {replaceConfig("finder.md", "none.md"), exitUsage},
		"missing_rules":      {replaceConfig("../rules", "../none"), exitUsage},
		"bad_goldset": {func(t *testing.T, c *evalCase, args []string) []string {
			c.goldset = approve(t)
			writeFile(t, c.goldset, "stray", "x")
			args[slices.Index(args, "--goldset")+1] = c.goldset
			return args
		}, exitInput},
		"shipped_goldset_empty": {set("--goldset", "../../goldset"), exitInput},
		"config_unknown_key":    {replaceConfig("version: 1", "version: 1\nkey: x"), exitInput},
		"config_version":        {replaceConfig("version: 1", "version: 2"), exitInput},
		"config_no_model":       {replaceConfig("model: model-b", "model: \"\""), exitInput},
		"config_key_as_name":    {replaceConfig(evalKeyEnv, "sk-secret-value"), exitInput},
		"config_pipe_name":      {replaceConfig("name: candidate", "name: \"a|b\""), exitInput},
		"bad_rules": {func(t *testing.T, c *evalCase, args []string) []string {
			writeFile(t, filepath.Join(c.dir, "rules"), "review.yaml", analyzeReview)
			return args
		}, exitInput},
		"unknown_provider": {replaceConfig("provider: "+fakeProvider, "provider: none"), exitInput},
		"empty_key":        {replaceConfig(evalKeyEnv, "EVAL_TEST_UNSET_KEY"), exitInput},
	} {
		t.Run(name, func(t *testing.T) {
			c := newEvalCase(t)
			out := filepath.Join(t.TempDir(), "eval")
			args := tc.mutate(t, c, c.args(out, "--include-drafts"))
			got := runEvalArgs(t, c, args)
			if got.code != tc.code || len(got.client.Requests) != 0 {
				t.Errorf("code=%d requests=%d stderr=%q, want %d", got.code, len(got.client.Requests), got.stderr, tc.code)
			}
			if strings.Contains(got.stderr, "sk-secret-value") {
				t.Errorf("설정 값을 옮겼다: %q", got.stderr)
			}
			assertNoFile(t, out)
		})
	}
}

// api_key_env에 키 값을 적으면 설정 검사에서 멈춘다. 환경 변수 조회까지 가지 않고 값도 옮기지 않는다.
func TestEvalRejectsKeyAsEnvName(t *testing.T) {
	c := newEvalCase(t)
	dir := filepath.Join(c.dir, "configs")
	text := readSource(t, filepath.Join(dir, "b.yaml"))
	if !strings.Contains(text, evalKeyEnv) {
		t.Fatalf("%q가 없다", evalKeyEnv)
	}
	writeFile(t, dir, "b.yaml", strings.Replace(text, evalKeyEnv, "sk-secret-value", 1))
	got := c.eval(t, "--include-drafts")
	want := "--config 2번째: version(1), name, provider, model, prompt, rules, api_key_env(환경 변수 이름)가 모두 있어야 한다\n"
	if got.code != exitInput || got.stderr != want {
		t.Errorf("code=%d stderr=%q, want %q", got.code, got.stderr, want)
	}
}

func TestEvalDraftsOnly(t *testing.T) {
	got := newEvalCase(t).eval(t)
	if got.code != 1 || len(got.client.Requests) != 0 || got.stderr != "쓸 수 있는 사례가 없다(초안 2건)\n" {
		t.Errorf("code=%d stderr=%q", got.code, got.stderr)
	}
}

func TestEvalCountsOnlyValidFindings(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	outside := hit("app/client.go", 40, 40, "outside")
	for range 4 {
		c.replies = append(c.replies, reply(t, nil, outside, hit("app/client.go", 12, 13, "nil")))
	}
	got := c.eval(t)
	if got.code != 0 {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	for _, run := range got.result(t).Cases[0].Runs {
		if *run.Detected != 1 || *run.FalsePositives != 0 || run.Rejected != 1 || len(run.Unmatched) != 0 {
			t.Errorf("run = %+v", run)
		}
	}
}

func TestEvalFailedRunIsNull(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	ok := reply(t, nil)
	truncated, prose := ok, ok
	truncated.Response.Truncated = true
	prose.Response.Text = "문제 없음"
	c.replies = []modeltest.Reply{ok, {Err: errors.New("x")}, truncated, prose}
	got := c.eval(t)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	cr := got.result(t).Cases[0]
	var reasons []string
	for _, run := range cr.Runs[1:] {
		reasons = append(reasons, run.Status+" "+run.Reason)
		if run.Detected != nil || run.Duplicates != nil || run.FalsePositives != nil {
			t.Errorf("run = %+v", run)
		}
	}
	if !slices.Equal(reasons, []string{"failure call_failed", "undecidable truncated", "undecidable not_json"}) {
		t.Errorf("reasons = %v", reasons)
	}
	if cr.DetectedComparison != eval.Undecidable || cr.FalsePositiveComparison != eval.Undecidable {
		t.Errorf("case = %+v", cr)
	}
	if !strings.Contains(got.file(t, "eval.json"), `"detected": null`) || len(got.records(t)) != 4 {
		t.Errorf("eval.json:\n%s", got.file(t, "eval.json"))
	}
}

func TestEvalAllRunsFailed(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	writeFile(t, filepath.Join(c.dir, "rules"), "review.yaml", finderRules(10, 30))
	got := c.eval(t)
	if got.code != 1 || len(got.client.Requests) != 0 || strings.Count(got.stderr, "\n") != 1 {
		t.Fatalf("code=%d requests=%d stderr=%q", got.code, len(got.client.Requests), got.stderr)
	}
	for _, run := range got.result(t).Cases[0].Runs {
		if run.Reason != "input_too_large" || run.Detected != nil {
			t.Errorf("run = %+v", run)
		}
	}
	// 부르지 않은 모델은 기록하지 않는다.
	if records := got.file(t, "runs.jsonl"); records != "" {
		t.Errorf("runs.jsonl = %q", records)
	}
}

func TestEvalTimeout(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	writeFile(t, filepath.Join(c.dir, "rules"), "review.yaml", finderRules(1<<19, 1))
	c.replies = []modeltest.Reply{{Block: true}, reply(t, nil), reply(t, nil), reply(t, nil)}
	got := c.eval(t)
	if got.code != 0 {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	if run := got.result(t).Cases[0].Runs[0]; run.Status != "timeout" || run.Reason != "timeout" {
		t.Errorf("run = %+v", run)
	}
}

func TestEvalEvidenceFirst(t *testing.T) {
	c := newEvalCase(t)
	c.replies = twoCases(t, nil)
	text := c.eval(t, "--include-drafts").file(t, "eval.json")
	first := text[strings.Index(text, `"config": "A",`+"\n          \"run\""):]
	for _, evidence := range []string{`"matches"`, `"unmatched"`} {
		for _, number := range []string{`"detected"`, `"duplicates"`, `"false_positives"`} {
			a, b := strings.Index(first, evidence), strings.Index(first, number)
			if a < 0 || b < 0 || a > b {
				t.Errorf("%s가 %s보다 앞이어야 한다:\n%s", evidence, number, first)
			}
		}
	}
}

func TestEvalMarkdownHasNoAverage(t *testing.T) {
	c := newEvalCase(t)
	c.replies = twoCases(t, nil)
	md := c.eval(t, "--include-drafts").file(t, "eval.md")
	if strings.Count(md, "| 설정 | 회차 |") != 2 || strings.Contains(md, "평균") || strings.Contains(md, "합계") {
		t.Errorf("사례마다 표 하나만 있어야 한다:\n%s", md)
	}
	_, tail, ok := strings.Cut(md, "## 비교 값별 사례 수")
	if !ok || strings.Contains(tail, "%") || strings.Contains(tail, "/") {
		t.Errorf("끝에는 사례 수만 적는다:\n%s", tail)
	}
}

func TestEvalOmitsModelText(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	leak := hit("app/client.go", 12, 13, "FROM_MODEL_BODY")
	leak["counterexample"] = "FROM_MODEL_COUNTER"
	broken := hit("FROM_MODEL_PATH", 1, 1, "FROM_MODEL_BODY")
	prose := reply(t, nil)
	prose.Response.Text = "FROM_MODEL_PROSE"
	extra := hit("app/client.go", 9, 9, "FROM_MODEL_UNMATCHED")
	c.replies = []modeltest.Reply{reply(t, nil, leak, extra), reply(t, nil, broken), prose, {Err: errors.New("FROM_MODEL_ERROR")}}
	got := c.eval(t)
	if got.code != 0 {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	all := got.stderr + got.file(t, "eval.json") + got.file(t, "eval.md") + got.file(t, "runs.jsonl")
	if strings.Contains(all, "FROM_MODEL") {
		t.Errorf("모델이 쓴 글이 나갔다:\n%s", all)
	}
}

func TestEvalUnknownCost(t *testing.T) {
	c := newEvalCase(t)
	c.goldset = approve(t)
	c.replies = twoCases(t, nil)[:4]
	got := c.eval(t)
	text := got.file(t, "eval.json")
	if strings.Count(text, `"cost_usd": null`) != 4 || !strings.Contains(got.file(t, "eval.md"), "| 모름 |") {
		t.Errorf("eval.json:\n%s", text)
	}
	for _, run := range got.records(t) {
		if _, ok := run.Attrs[record.CostUSD]; ok {
			t.Errorf("모르는 비용을 적었다: %v", run.Attrs)
		}
	}
}

func TestEvalIsWired(t *testing.T) {
	code, _, stderr := exec(t, "eval")
	if code != 2 || !strings.Contains(stderr, "reviewbot eval --goldset") {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}
