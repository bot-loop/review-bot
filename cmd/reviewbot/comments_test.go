package main

import (
	"os"
	stdexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
)

// botComment는 이전 head에서 이 워크플로가 x.go에 남긴 지적 댓글이다.
func botComment(id int64, start, end int, body string) apiComment {
	it := policy.Item{
		Finding: finding.Finding{
			ID: finding.ID("x.go", start, end, body), Severity: finding.SeverityHigh, Category: "correctness",
			Confidence: 0.9, Body: body, EvidenceLines: []int{start},
		},
		Form: policy.Statement,
	}
	c := apiComment{
		ID: id, Path: "x.go", Line: &end, Side: "RIGHT", SubjectType: "line",
		OriginalCommitID: baseSHA, Body: commentBody(it),
	}
	c.User.Login, c.User.Type = botLogin, "Bot"
	if start != end {
		c.StartLine = &start
	}
	return c
}

func TestCommentBodyRoundTrip(t *testing.T) {
	c := newPlanCase()
	long := modelFinding(2, 3, "high", 0.9, "첫 줄\n\n```go\nx := 1\n```\n")
	long["counterexample"] = "반례 글"
	c.findings = []map[string]any{long, modelFinding(2, 2, "low", 0.1, "질문 본문")}
	r := c.run(t).expect(t, actionFindings, reasonOK, true)
	if len(r.review.Comments) != 2 || r.judged.Accepted[1].Form != policy.Question {
		t.Fatalf("comments = %+v", r.review.Comments)
	}
	for i, it := range r.judged.Accepted {
		for _, comment := range []string{r.review.Comments[i].Body, strings.ReplaceAll(r.review.Comments[i].Body, "\n", "\r\n")} {
			if got, ok := findingBody(comment); !ok || got != it.Body {
				t.Errorf("findingBody(%q) = %q, %t, want %q", comment, got, ok, it.Body)
			}
		}
	}
}

func TestCommentBodySkipsOtherComments(t *testing.T) {
	good := botComment(7, 1, 3, "본문")
	got := commentTargets([]apiComment{good}, headSHA)
	if want := (policy.Target{Ref: "comment:7", Path: "x.go", Start: 1, End: 3, Body: "본문"}); len(got) != 1 || got[0] != want {
		t.Fatalf("targets = %+v", got)
	}
	cases := map[string]func(*apiComment){
		"reply":         func(c *apiComment) { id := int64(1); c.InReplyToID = &id },
		"file_comment":  func(c *apiComment) { c.SubjectType = "file" },
		"old_side":      func(c *apiComment) { c.Side = "LEFT" },
		"user_type":     func(c *apiComment) { c.User.Type = "User" },
		"other_bot":     func(c *apiComment) { c.User.Login = "other[bot]" },
		"marker_second": func(c *apiComment) { c.Body = "인용\n" + c.Body },
		"marker_id":     func(c *apiComment) { c.Body = strings.Replace(c.Body, "id=", "id=x", 1) },
		"no_start":      func(c *apiComment) { c.Body = strings.Replace(c.Body, bodyStart, "", 1) },
		"no_end":        func(c *apiComment) { c.Body = strings.Replace(c.Body, bodyEnd, "", 1) },
		"two_starts":    func(c *apiComment) { c.Body += "\n" + bodyStart },
		"two_ends":      func(c *apiComment) { c.Body += "\n" + bodyEnd },
		"end_first": func(c *apiComment) {
			first, _, _ := strings.Cut(c.Body, "\n")
			c.Body = first + "\n" + bodyEnd + "\n본문\n" + bodyStart + "\n"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := good
			mutate(&c)
			if got := commentTargets([]apiComment{c}, headSHA); len(got) != 0 {
				t.Errorf("targets = %+v", got)
			}
		})
	}
}

func TestPlanDuplicateWithheld(t *testing.T) {
	c := newPlanCase()
	c.comments = []apiComment{botComment(41, 2, 2, "오류를 확인하지 않고 resp.Body를 닫습니다")}
	c.findings = []map[string]any{
		modelFinding(2, 3, "high", 0.9, "오류를 확인하지 않고 resp.Body를 읽습니다"),
		modelFinding(2, 2, "low", 0.9, "다른 지적"),
	}
	r := c.run(t).expect(t, actionFindings, reasonOK, true)
	if len(r.review.Comments) != 1 || !strings.Contains(r.review.Comments[0].Body, "다른 지적") {
		t.Errorf("comments = %+v", r.review.Comments)
	}
	if r.result.Accepted != 1 || r.result.Withheld[policy.ReasonDuplicate] != 1 {
		t.Errorf("plan = %+v", r.result)
	}
	if len(r.judged.Accepted) != 1 || len(r.judged.Withheld) != 1 {
		t.Fatalf("result = %+v", r.judged)
	}
	w := r.judged.Withheld[0]
	if w.Reason != "duplicate" || w.DuplicateOf != "comment:41" || w.Similarity != 5.0/7 || w.EndLine != 3 {
		t.Errorf("withheld = %+v", w)
	}
	if want := marker(actionFindings, headSHA) + "\n자동 리뷰 지적 1건. 제외: 중복 1건"; r.review.Body != want {
		t.Errorf("body = %q", r.review.Body)
	}
	if !strings.Contains(r.summary, "- withheld `duplicate`: 1") {
		t.Errorf("summary = %q", r.summary)
	}

	// 전부 중복이면 게시하지 않는다.
	c.findings = c.findings[:1]
	r = c.run(t).expect(t, actionNone, reasonNoFindings, false)
	if r.result.Accepted != 0 || r.result.Withheld[policy.ReasonDuplicate] != 1 ||
		len(r.judged.Accepted) != 0 || r.judged.Accepted == nil || len(r.judged.Withheld) != 1 {
		t.Errorf("plan = %+v result = %+v", r.result, r.judged)
	}
}

// expectShown은 댓글이 있어도 지적이 빠지지 않았는지 본다.
func expectShown(t *testing.T, c *planCase) {
	t.Helper()
	r := c.run(t).expect(t, actionFindings, reasonOK, true)
	if len(r.review.Comments) != 1 || len(r.judged.Withheld) != 0 || r.result.Withheld != nil {
		t.Errorf("plan = %+v", r.result)
	}
}

func TestPlanDuplicateIgnoresOtherAuthors(t *testing.T) {
	c := newPlanCase()
	copied := botComment(1, 2, 2, "본문")
	copied.User.Login, copied.User.Type = "someone", "User"
	c.comments = []apiComment{copied}
	expectShown(t, c)
}

func TestPlanDuplicateIgnoresOutdated(t *testing.T) {
	c := newPlanCase()
	outdated := botComment(1, 2, 2, "본문")
	outdated.Line = nil
	c.comments = []apiComment{outdated}
	expectShown(t, c)
}

func TestPlanSameHeadRerunNotDuplicate(t *testing.T) {
	c := newPlanCase()
	posted := botComment(1, 2, 2, "본문")
	posted.OriginalCommitID = headSHA
	c.comments = []apiComment{posted}
	expectShown(t, c)
}

func TestPlanDuplicateWithinRun(t *testing.T) {
	c := newPlanCase()
	c.findings = []map[string]any{
		modelFinding(2, 2, "low", 0.9, "nil 검사가 없습니다"),
		modelFinding(2, 3, "critical", 0.9, "nil 검사가 없습니다."),
	}
	r := c.run(t).expect(t, actionFindings, reasonOK, true)
	if len(r.judged.Accepted) != 1 || len(r.judged.Withheld) != 1 {
		t.Fatalf("result = %+v", r.judged)
	}
	kept, w := r.judged.Accepted[0], r.judged.Withheld[0]
	if kept.Severity != finding.SeverityCritical || w.Severity != finding.SeverityLow || w.DuplicateOf != "finding:"+kept.ID {
		t.Errorf("kept = %+v withheld = %+v", kept, w)
	}
}

// 뺀 질문형 지적은 questions에 세지 않는다.
func TestPlanDuplicateQuestionNotCounted(t *testing.T) {
	c := newPlanCase()
	c.comments = []apiComment{botComment(1, 2, 2, "본문")}
	c.findings = []map[string]any{modelFinding(2, 2, "high", 0.1, "본문"), modelFinding(3, 3, "high", 0.9, "다른 지적")}
	r := c.run(t).expect(t, actionFindings, reasonOK, true)
	if r.result.Questions != 0 || r.review.Body != marker(actionFindings, headSHA)+"\n자동 리뷰 지적 1건. 제외: 중복 1건" {
		t.Errorf("plan = %+v body = %q", r.result, r.review.Body)
	}
}

func TestPlanDuplicateNeedsReadableComments(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		code int
	}{"missing": {"", 2}, "broken": {"{", 1}} {
		t.Run(name, func(t *testing.T) {
			c := newPlanCase()
			c.rawComments = &tc.body
			if r := c.run(t); r.code != tc.code || !strings.Contains(r.stderr, "comments.json") {
				t.Errorf("code=%d stderr=%q", r.code, r.stderr)
			}
		})
	}
}

// pull.json은 마지막에 읽어야 다른 파일을 받는 동안 바뀐 head를 stale로 잡는다.
func TestFetchPRReadsPullLast(t *testing.T) {
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "pr")
	log := filepath.Join(bin, "log")
	writeFile(t, bin, "gh", "#!/bin/sh\necho \"$*\" >> \"$GH_LOG\"\necho '[[]]'\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := stdexec.Command("bash", "../../scripts/fetch-pr.sh", "o/r", "7", out)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GH_LOG="+log)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"api -H Accept: application/vnd.github.diff repos/o/r/pulls/7",
		"api --paginate --slurp repos/o/r/pulls/7/files?per_page=100",
		"api --paginate --slurp repos/o/r/pulls/7/reviews?per_page=100",
		"api --paginate --slurp repos/o/r/pulls/7/comments?per_page=100",
		"api repos/o/r/pulls/7",
	}
	if got := strings.TrimSpace(string(data)); got != strings.Join(want, "\n") {
		t.Errorf("gh 호출 = %q", got)
	}
	for _, name := range []string{"pr.diff", "files.json", "reviews.json", "comments.json", "pull.json"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Error(err)
		}
	}
}
