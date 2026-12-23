package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/model/modeltest"
	"github.com/bot-loop/review-bot/quiz"
)

const (
	quizPrompt    = "../../prompts/quiz.md"
	testQuizRules = "version: 1\nmax_questions: 5\nmax_input_bytes: 262144\nmax_output_tokens: 100\ntimeout_seconds: 30\n"
)

type quizCase struct {
	repo                                        fixtureRepo
	contextDir, head, rules, provider, key, out string
	reply                                       modeltest.Reply
}

func newQuizCase(t *testing.T) *quizCase {
	t.Helper()
	r := newRepo(t)
	base := r.commit(map[string]string{"app/main.go": "package main\n\n"})
	head := r.commit(map[string]string{"app/main.go": "package main\n\nvar x = 1\n"})
	ctx := r.context(base, head, "internal", "")
	if ctx.code != 0 {
		t.Fatalf("context code=%d stderr=%q", ctx.code, ctx.stderr)
	}
	return &quizCase{
		repo: r, contextDir: ctx.out, head: head, rules: testQuizRules, provider: fakeProvider, key: "test-key",
		out: filepath.Join(t.TempDir(), "quiz"),
		reply: modeltest.Reply{Response: model.Response{
			Text: readSource(t, "testdata/handwritten_quiz.json"), Model: "fake-1", InputTokens: 11, OutputTokens: 7,
		}},
	}
}

type quizRun struct {
	code        int
	stderr, out string
	run         model.Run
	client      *modeltest.Client
}

func (c *quizCase) generate(t *testing.T) quizRun {
	t.Helper()
	t.Setenv(modelKeyEnv, c.key)
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	if err := os.Mkdir(rules, 0o700); err != nil {
		t.Fatal(err)
	}
	if c.rules != "" {
		writeFile(t, rules, "quiz.yaml", c.rules)
	}
	runOut := filepath.Join(dir, "quiz-run.json")
	client := &modeltest.Client{Replies: []modeltest.Reply{c.reply}}
	factory := func(provider, key string) (model.Client, error) {
		if provider != fakeProvider {
			return newClient(provider, key)
		}
		return client, nil
	}
	var stdout, stderr bytes.Buffer
	code := runQuiz([]string{
		"generate", "--context", c.contextDir, "--repo-dir", c.repo.dir, "--provider", c.provider, "--model", "m",
		"--rules", rules, "--prompt", quizPrompt, "--out", c.out, "--run-out", runOut,
	}, factory, &stdout, &stderr)
	res := quizRun{code: code, stderr: stderr.String(), out: c.out, client: client}
	if code != exitUsage {
		res.run = readJSON[model.Run](t, runOut)
	}
	return res
}

func (r quizRun) expectFailure(t *testing.T, status, reason string, calls int) {
	t.Helper()
	if r.code != 1 || r.run.Status != status || r.run.Reason != reason || r.run.Calls != calls || len(r.client.Requests) != calls {
		t.Errorf("code=%d status=%q reason=%q calls=%d requests=%d stderr=%q, want %q %q %d",
			r.code, r.run.Status, r.run.Reason, r.run.Calls, len(r.client.Requests), r.stderr, status, reason, calls)
	}
	assertNoFile(t, r.out)
}

func TestQuizGenerate(t *testing.T) {
	c := newQuizCase(t)
	// 근거 줄은 작업 폴더가 아니라 head 커밋에서 읽는다.
	writeFile(t, c.repo.dir, "app/main.go", "바뀐 작업 폴더\n")
	got := c.generate(t)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	q := readJSON[quiz.Quiz](t, filepath.Join(got.out, "quiz.json"))
	if q.Version != 1 || q.HeadSHA != c.head || len(q.Questions) != 1 || q.Questions[0].Answer != 2 ||
		!reflect.DeepEqual(q.Dropped, map[string]int{quiz.DropEvidence: 1}) {
		t.Errorf("quiz.json = %+v", q)
	}
	if md := readSource(t, filepath.Join(got.out, "quiz.md")); md != q.Markdown() || !strings.Contains(md, "`app/main.go:3`") {
		t.Errorf("quiz.md =\n%s", md)
	}
	r := got.run
	prompt := readSource(t, quizPrompt)
	if r.Stage != "quiz" || r.Status != "success" || r.Calls != 1 || r.InputTokens != 11 || r.OutputTokens != 7 ||
		r.ResponseModel != "fake-1" || r.PromptVersion != model.PromptVersion([]byte(prompt)) || len(r.RuleVersion) != 12 ||
		r.EndedAt.Before(r.StartedAt) {
		t.Errorf("run = %+v", r)
	}
	req := got.client.Requests[0]
	patch := readSource(t, filepath.Join(c.contextDir, "review.diff"))
	if req.System != prompt || req.MaxOutputTokens != 100 || req.User != modelInput(nil, []byte(patch)) {
		t.Errorf("request = %+v", req)
	}
}

func TestQuizWithoutQuestionsWritesOnlyJSON(t *testing.T) {
	c := newQuizCase(t)
	c.reply.Response.Text = `{"questions":[]}`
	got := c.generate(t)
	if got.code != 0 {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	if data := readSource(t, filepath.Join(got.out, "quiz.json")); !strings.Contains(data, `"questions": []`) {
		t.Errorf("quiz.json = %s", data)
	}
	assertNoFile(t, filepath.Join(got.out, "quiz.md"))
}

func TestQuizShowsSafePath(t *testing.T) {
	q := quiz.Quiz{Questions: []quiz.Question{{Evidence: []quiz.Evidence{{Path: "a`</details>@x", Line: 1}}, Answer: 1}}}
	shown := displayed(q)
	if got := shown.Questions[0].Evidence[0].Path; got != "a_&lt;/details>＠x" {
		t.Errorf("path = %q", got)
	}
	if q.Questions[0].Evidence[0].Path != "a`</details>@x" {
		t.Error("원본 경로가 바뀌었다")
	}
}

// 경로와 파일의 줄은 PR 작성자가 정한다. generate가 쓴 댓글 본문까지 본다.
func TestQuizCommentEscapesPath(t *testing.T) {
	const path, line = "a`b</details>@team.go", "// </details> @everyone"
	c := newQuizCase(t)
	base := c.head
	c.head = c.repo.commit(map[string]string{path: line + "\n"})
	ctx := c.repo.context(base, c.head, "internal", "")
	if ctx.code != 0 {
		t.Fatalf("context code=%d stderr=%q", ctx.code, ctx.stderr)
	}
	c.contextDir = ctx.out
	c.reply.Response.Text = `{"questions":[{"evidence":[{"path":"` + path + `","line":1,"quote":"` + line + `"}],` +
		`"kind":"output","question":"?","choices":["a","b"],"explanation":"e","answer":2}]}`
	got := c.generate(t)
	if got.code != 0 {
		t.Fatalf("code=%d stderr=%q", got.code, got.stderr)
	}
	q := readJSON[quiz.Quiz](t, filepath.Join(got.out, "quiz.json"))
	if len(q.Questions) != 1 || !reflect.DeepEqual(q.Questions[0].Evidence, []quiz.Evidence{{Path: path, Line: 1, Quote: line}}) {
		t.Fatalf("quiz.json = %+v", q)
	}
	md := readSource(t, filepath.Join(got.out, "quiz.md"))
	if !strings.HasSuffix(md, "\n**1.** B. e (근거: `a_b&lt;/details>＠team.go:1`)\n\n</details>\n") ||
		strings.Count(md, "</details>") != 1 || strings.Contains(md, "@") || strings.Contains(md, "everyone") {
		t.Errorf("quiz.md =\n%s", md)
	}
}

func TestQuizModelFailures(t *testing.T) {
	cases := map[string]struct {
		edit           func(*quizCase)
		status, reason string
		calls          int
	}{
		"call_failed": {func(c *quizCase) { c.reply = modeltest.Reply{Err: os.ErrClosed} }, "failure", runCallFailed, 1},
		"timeout": {func(c *quizCase) {
			c.reply = modeltest.Reply{Block: true}
			c.rules = strings.Replace(c.rules, "timeout_seconds: 30", "timeout_seconds: 1", 1)
		}, "timeout", runTimeout, 1},
		"truncated":        {func(c *quizCase) { c.reply.Response.Truncated = true }, "undecidable", runTruncated, 1},
		"not_json":         {func(c *quizCase) { c.reply.Response.Text = "문제 없음" }, "undecidable", runNotJSON, 1},
		"input_too_large":  {func(c *quizCase) { c.rules = strings.Replace(c.rules, "262144", "10", 1) }, "failure", runInputTooLarge, 0},
		"no_api_key":       {func(c *quizCase) { c.key = "" }, "failure", runNoAPIKey, 0},
		"unknown_provider": {func(c *quizCase) { c.provider = "none" }, "failure", runUnknownProvider, 0},
		"bad_rules":        {func(c *quizCase) { c.rules = "version: 2\n" }, "failure", runBadInput, 0},
		"no_head_commit":   {func(c *quizCase) { c.repo = newRepo(c.repo.t) }, "failure", runBadInput, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := newQuizCase(t)
			tc.edit(c)
			c.generate(t).expectFailure(t, tc.status, tc.reason, tc.calls)
		})
	}
}

func TestQuizRefusesCustomerScope(t *testing.T) {
	c := newQuizCase(t)
	meta := filepath.Join(c.contextDir, "meta.json")
	writeFile(t, c.contextDir, "meta.json", strings.Replace(readSource(t, meta), `"internal"`, `"customer"`, 1))
	c.generate(t).expectFailure(t, "failure", runDataScope, 0)
}

func TestQuizUsageErrors(t *testing.T) {
	c := newQuizCase(t)
	c.rules = ""
	got := c.generate(t)
	if got.code != exitUsage || len(got.client.Requests) != 0 {
		t.Errorf("quiz.yaml 없음: code=%d requests=%d", got.code, len(got.client.Requests))
	}
	c = newQuizCase(t)
	c.out = t.TempDir()
	if got := c.generate(t); got.code != exitUsage || len(got.client.Requests) != 0 {
		t.Errorf("출력 폴더 있음: code=%d requests=%d", got.code, len(got.client.Requests))
	}
	for _, args := range [][]string{{"quiz"}, {"quiz", "other"}, {"quiz", "generate"}, {"quiz", "score"}} {
		if code, _, stderr := exec(t, args...); code != exitUsage || !strings.Contains(stderr, "quiz generate") {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
	}
}

func TestQuizDoesNotLogModelText(t *testing.T) {
	const secret = "SECRET-MODEL-TEXT"
	for name, reply := range map[string]modeltest.Reply{
		"unknown_field": {Response: model.Response{Text: `{"` + secret + `":1}`}},
		"not_json":      {Response: model.Response{Text: secret}},
		"call_error":    {Err: &os.PathError{Op: secret, Path: secret, Err: os.ErrClosed}},
	} {
		c := newQuizCase(t)
		c.reply = reply
		got := c.generate(t)
		if got.code != 1 || strings.Contains(got.stderr, "SECRET") || strings.Count(got.stderr, "\n") != 1 {
			t.Errorf("%s: code=%d stderr=%q", name, got.code, got.stderr)
		}
	}
}

// quizScoreArgs는 정답이 2번인 한 문항의 채점 입력 파일이다.
func quizScoreArgs(t *testing.T, quizJSON, pull, comments string) []string {
	t.Helper()
	dir := t.TempDir()
	return []string{"quiz", "score",
		"--quiz", writeFile(t, dir, "quiz.json", quizJSON),
		"--pull", writeFile(t, dir, "pull.json", pull),
		"--comments", writeFile(t, dir, "comments.json", comments),
	}
}

var (
	scoreHead     = strings.Repeat("a", 40)
	scoreQuizJSON = `{"version":1,"head_sha":"` + scoreHead + `","questions":[{"evidence":[{"path":"a","line":1,"quote":"q"}],` +
		`"kind":"output","question":"?","choices":["a","b"],"explanation":"e","answer":2}],"dropped":{}}`
)

const (
	scorePull = `{"number":7,"state":"open","title":"t","user":{"login":"dev","id":1},"base":{"ref":"main","repo":{"full_name":"example/repo"}}}`
	scoreAt   = `"created_at":"2000-01-01T00:00:00Z","updated_at":"2000-01-01T00:00:00Z"`
)

func scoreComments(answer string) string {
	return `[[{"id":1,"user":{"login":"github-actions[bot]","type":"Bot"},"body":"<!-- reviewbot:quiz v=1 head=` + scoreHead +
		` -->\r\n본문",` + scoreAt + `}],[{"id":123,"user":{"login":"dev","type":"User"},"body":"` + answer + `",` + scoreAt + `}]]`
}

func TestQuizWrongAnswerExitsZero(t *testing.T) {
	args := quizScoreArgs(t, scoreQuizJSON, scorePull, scoreComments("/quiz 1A"))
	code, stdout, stderr := exec(t, args...)
	want := `{
  "version": 1,
  "repository": "example/repo",
  "pr_number": 7,
  "head_sha": "` + scoreHead + `",
  "answer_comment": 123,
  "scores": [
    {
      "name": "quiz_attempted",
      "value": true
    },
    {
      "name": "quiz_correct",
      "question": 1,
      "value": false
    }
  ]
}
`
	if code != 0 || stderr != "" || stdout != want {
		t.Fatalf("code=%d stderr=%q stdout=%s", code, stderr, stdout)
	}
	out := filepath.Join(t.TempDir(), "result.json")
	if code, stdout, stderr := exec(t, append(args, "--out", out)...); code != 0 || stdout != "" || stderr != "" || readSource(t, out) != want {
		t.Errorf("--out: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestQuizScoreClosedWithoutAnswer(t *testing.T) {
	pull := strings.Replace(scorePull, `"open"`, `"closed"`, 1)
	code, stdout, _ := exec(t, quizScoreArgs(t, scoreQuizJSON, pull, scoreComments("LGTM"))...)
	if code != 0 || !strings.Contains(stdout, `"value": false`) || !strings.Contains(stdout, `"answer_comment": null`) {
		t.Errorf("code=%d stdout=%s", code, stdout)
	}
}

// 첫 답 댓글을 다른 글로 고친 뒤 정답을 새로 달아도 점수가 되지 않는다.
func TestQuizScoreRetryAfterEditedAnswer(t *testing.T) {
	comments := strings.Replace(scoreComments("/quiz 1B"), `{"id":123,`,
		`{"id":122,"user":{"login":"dev","type":"User"},"body":"LGTM","created_at":"2000-01-01T00:00:00Z","updated_at":"2000-01-01T00:01:00Z"},{"id":123,`, 1)
	code, stdout, stderr := exec(t, quizScoreArgs(t, scoreQuizJSON, scorePull, comments)...)
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	var got quiz.Result
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	attempted := true
	want := []quiz.Entry{
		{Name: "quiz_attempted", Value: &attempted},
		{Name: "quiz_correct", Question: 1, Undecidable: quiz.ReasonEdited},
	}
	if !reflect.DeepEqual(got.Scores, want) {
		t.Errorf("stdout = %s", stdout)
	}
}

func TestQuizScoreRejectsBadInput(t *testing.T) {
	comments := scoreComments("/quiz 1A")
	for name, in := range map[string][3]string{
		"quiz_not_json": {"x", scorePull, comments},
		"quiz_unknown":  {strings.Replace(scoreQuizJSON, `"version"`, `"x":1,"version"`, 1), scorePull, comments},
		"quiz_version":  {strings.Replace(scoreQuizJSON, `"version":1`, `"version":2`, 1), scorePull, comments},
		"quiz_head":     {strings.Replace(scoreQuizJSON, scoreHead, "abc", 1), scorePull, comments},
		"quiz_answer":   {strings.Replace(scoreQuizJSON, `"answer":2`, `"answer":3`, 1), scorePull, comments},
		"pull_state":    {scoreQuizJSON, strings.Replace(scorePull, `"open"`, `"x"`, 1), comments},
		"pull_author":   {scoreQuizJSON, strings.Replace(scorePull, `"login":"dev",`, "", 1), comments},
		"pull_repo":     {scoreQuizJSON, strings.Replace(scorePull, `"full_name":"example/repo"`, "", 1), comments},
		"pull_number":   {scoreQuizJSON, strings.Replace(scorePull, `"number":7`, `"number":0`, 1), comments},
		"one_page":      {scoreQuizJSON, scorePull, `[{"id":1}]`},
		"null_comments": {scoreQuizJSON, scorePull, `null`},
		"no_times":      {scoreQuizJSON, scorePull, strings.Replace(comments, `"created_at"`, `"x"`, 1)},
		"no_id":         {scoreQuizJSON, scorePull, strings.Replace(comments, `"id":123`, `"id":0`, 1)},
	} {
		code, stdout, stderr := exec(t, quizScoreArgs(t, in[0], in[1], in[2])...)
		if code != exitInput || stdout != "" || strings.Count(stderr, "\n") != 1 {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", name, code, stdout, stderr)
		}
	}
	args := quizScoreArgs(t, scoreQuizJSON, scorePull, comments)
	args[len(args)-1] = filepath.Join(t.TempDir(), "none")
	if code, _, _ := exec(t, args...); code != exitUsage {
		t.Errorf("입력 없음: code=%d", code)
	}
}
