package quiz

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/finding"
)

var testHead = strings.Repeat("a", 40)

var testDiff = finding.Diff{"app/client.go": &finding.FileDiff{Path: "app/client.go"}}

// testLine은 diff 밖의 파일도 돌려준다. 경로 확인은 Check가 해야 한다.
func testLine(path string, n int) (string, bool) {
	lines := map[string][]string{
		"app/client.go": {"package app", "\tresp, err := c.Do(req)", ""},
		"app/other.go":  {"\tresp, err := c.Do(req)"},
	}[path]
	if n < 1 || n > len(lines) {
		return "", false
	}
	return lines[n-1], true
}

func good() Question {
	return Question{
		Evidence: []Evidence{{Path: "app/client.go", Line: 2, Quote: "resp, err := c.Do(req)"}},
		Kind:     "output", Question: "무엇을 반환하나요?", Choices: []string{"nil", "오류", "패닉"},
		Explanation: "err를 확인하지 않음", Answer: 3,
	}
}

func checkWith(edit func(*Question)) ([]Question, map[string]int) {
	q := good()
	edit(&q)
	return Check([]Question{q}, testDiff, testLine, 5)
}

func expectDrop(t *testing.T, reason string, edit func(*Question)) {
	t.Helper()
	kept, dropped := checkWith(edit)
	if len(kept) != 0 || !reflect.DeepEqual(dropped, map[string]int{reason: 1}) {
		t.Errorf("kept=%+v dropped=%v, want %s", kept, dropped, reason)
	}
}

func TestCheckKeepsGoodQuestion(t *testing.T) {
	kept, dropped := checkWith(func(q *Question) {
		q.Evidence[0].Quote = "  resp, err := c.Do(req)  "
		q.Kind = "failing_test"
		q.Question = "<b>@team</b> 무엇을 반환하나요?"
	})
	if len(kept) != 1 || len(dropped) != 0 {
		t.Fatalf("kept=%+v dropped=%v", kept, dropped)
	}
	if want := "&lt;b>＠team&lt;/b> 무엇을 반환하나요?"; kept[0].Question != want {
		t.Errorf("question = %q, want %q", kept[0].Question, want)
	}
}

func TestCheckLimit(t *testing.T) {
	qs := make([]Question, 7)
	for i := range qs {
		qs[i] = good()
		qs[i].Question = string(rune('a' + i))
	}
	qs[0].Kind = "essay"
	kept, dropped := Check(qs, testDiff, testLine, 5)
	if len(kept) != 5 || kept[0].Question != "b" || kept[4].Question != "f" ||
		!reflect.DeepEqual(dropped, map[string]int{DropKind: 1, DropLimit: 1}) {
		t.Errorf("kept=%d %+v dropped=%v", len(kept), kept, dropped)
	}
}

func TestCheckRejectsWrongQuote(t *testing.T) {
	expectDrop(t, DropEvidence, func(q *Question) { q.Evidence[0].Quote = "resp := c.Do(req)" })
}

func TestCheckRejectsPathOutsideDiff(t *testing.T) {
	expectDrop(t, DropEvidence, func(q *Question) { q.Evidence[0] = Evidence{"app/other.go", 1, "resp, err := c.Do(req)"} })
}

func TestCheckRejects(t *testing.T) {
	cases := map[string]struct {
		reason string
		edit   func(*Question)
	}{
		"kind":             {DropKind, func(q *Question) { q.Kind = "essay" }},
		"no_evidence":      {DropEvidence, func(q *Question) { q.Evidence = nil }},
		"six_evidence":     {DropEvidence, func(q *Question) { e := q.Evidence[0]; q.Evidence = []Evidence{e, e, e, e, e, e} }},
		"second_evidence":  {DropEvidence, func(q *Question) { q.Evidence = append(q.Evidence, Evidence{"app/client.go", 1, "x"}) }},
		"line_out":         {DropEvidence, func(q *Question) { q.Evidence[0].Line = 9 }},
		"blank_line":       {DropEvidence, func(q *Question) { q.Evidence[0] = Evidence{"app/client.go", 3, ""} }},
		"empty_question":   {DropText, func(q *Question) { q.Question = " " }},
		"empty_after":      {DropText, func(q *Question) { q.Explanation = "[x]: http://e.invalid" }},
		"newline":          {DropText, func(q *Question) { q.Question = "a\nb" }},
		"line_separator":   {DropText, func(q *Question) { q.Explanation = "a\u2028b" }},
		"fence":            {DropText, func(q *Question) { q.Choices[0] = "```go" }},
		"tilde_fence":      {DropText, func(q *Question) { q.Choices[0] = "~~~" }},
		"joined_fence":     {DropText, func(q *Question) { q.Question = "``[](u)`" }},
		"long_question":    {DropText, func(q *Question) { q.Question = strings.Repeat("a", 601) }},
		"long_choice":      {DropText, func(q *Question) { q.Choices[0] = strings.Repeat("a", 201) }},
		"long_explanation": {DropText, func(q *Question) { q.Explanation = strings.Repeat("a", 1001) }},
		"long_sanitized":   {DropText, func(q *Question) { q.Choices[0] = strings.Repeat("<", 60) }},
		"one_choice":       {DropChoices, func(q *Question) { q.Choices = []string{"a"}; q.Answer = 1 }},
		"five_choices":     {DropChoices, func(q *Question) { q.Choices = []string{"a", "b", "c", "d", "e"} }},
		"same_choices":     {DropChoices, func(q *Question) { q.Choices = []string{"a", "b", " a "} }},
		"answer_zero":      {DropAnswer, func(q *Question) { q.Answer = 0 }},
		"answer_over":      {DropAnswer, func(q *Question) { q.Answer = 4 }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) { expectDrop(t, c.reason, c.edit) })
	}
}

func TestQuizDecode(t *testing.T) {
	const ok = `{"questions":[{"evidence":[{"path":"a","line":1,"quote":"q"}],"kind":"output","question":"?","choices":["a","b"],"explanation":"e","answer":1}]}`
	qs, err := Decode(ok)
	if err != nil || len(qs) != 1 || qs[0].Evidence[0] != (Evidence{"a", 1, "q"}) || qs[0].Answer != 1 {
		t.Fatalf("qs=%+v err=%v", qs, err)
	}
	if qs, err := Decode(`{"questions":[]}`); err != nil || len(qs) != 0 {
		t.Errorf("empty: %+v %v", qs, err)
	}
	for name, text := range map[string]string{
		"not_json":       "문제 없음",
		"no_questions":   `{}`,
		"null_questions": `{"questions":null}`,
		"unknown":        `{"questions":[],"note":1}`,
		"unknown_inner":  strings.Replace(ok, `"kind"`, `"hint":1,"kind"`, 1),
		"trailing":       ok + `{}`,
		"no_answer":      strings.Replace(ok, `,"answer":1`, "", 1),
		"no_evidence":    strings.Replace(ok, `"evidence":[{"path":"a","line":1,"quote":"q"}],`, "", 1),
		"no_line":        strings.Replace(ok, `"line":1,`, "", 1),
	} {
		if _, err := Decode(text); err == nil {
			t.Errorf("%s: 오류가 없다", name)
		}
	}
}

func testQuiz(qs ...Question) Quiz {
	return Quiz{Version: Version, HeadSHA: testHead, Questions: qs, Dropped: map[string]int{}}
}

func TestQuizMarkdown(t *testing.T) {
	q := good()
	q.Choices = []string{"빈 문자열과 nil", "빈 문자열과 오류", "패닉"}
	q.Evidence = append(q.Evidence, Evidence{Path: "app/client.go", Line: 1, Quote: "package app"})
	want := "<!-- reviewbot:quiz v=1 head=" + testHead + " -->\n" +
		"## 이해 확인 문제\n\n" +
		"머지와 관계없는 문제입니다. PR 작성자가 `/quiz 1C 2A`처럼 댓글을 남기면 채점합니다.\n\n" +
		"**1.** 무엇을 반환하나요?\n\n- A. 빈 문자열과 nil\n- B. 빈 문자열과 오류\n- C. 패닉\n\n" +
		"<details>\n<summary>정답 보기</summary>\n\n" +
		"**1.** C. err를 확인하지 않음 (근거: `app/client.go:2`, `app/client.go:1`)\n\n</details>\n"
	if got := testQuiz(q).Markdown(); got != want {
		t.Errorf("markdown =\n%s\nwant\n%s", got, want)
	}
}

func TestQuizMarkdownHidesAnswer(t *testing.T) {
	first, second := good(), good()
	second.Explanation, second.Answer = "두 번째 해설", 2
	before, _, ok := strings.Cut(testQuiz(first, second).Markdown(), "<details>")
	if !ok {
		t.Fatal("<details>가 없다")
	}
	for _, hidden := range []string{"C. err", "B. 두", first.Explanation, second.Explanation, "app/client.go", "근거"} {
		if strings.Contains(before, hidden) {
			t.Errorf("접힌 곳 밖에 %q가 있다:\n%s", hidden, before)
		}
	}
}

func TestQuizMarkdownUnforgeable(t *testing.T) {
	attacks := []string{
		"</details>", marker(testHead), "```", "~~~", "a\n</details>", "a\r\n" + marker(testHead), "&lt;/details>",
	}
	var qs []Question
	for _, attack := range attacks {
		for _, edit := range []func(*Question){
			func(q *Question) { q.Question = attack },
			func(q *Question) { q.Choices[0] = attack },
			func(q *Question) { q.Explanation = attack },
		} {
			q := good()
			edit(&q)
			qs = append(qs, q)
		}
	}
	kept, _ := Check(qs, testDiff, testLine, len(qs))
	out := testQuiz(kept...).Markdown()
	if strings.Count(out, "</details>") != 1 || strings.Count(out, "<details>") != 1 ||
		strings.Count(out, "<!--") != 1 || strings.Contains(out, "```") || strings.Contains(out, "~~~") {
		t.Errorf("본문 구조를 바꿨다:\n%s", out)
	}
}

// Quote는 Sanitize를 거치지 않은 파일의 줄이다. 어떤 값이든 본문이 같아야 한다.
func TestQuizMarkdownIgnoresQuote(t *testing.T) {
	q := good()
	want := testQuiz(q).Markdown()
	for _, quote := range []string{"", "평범한 줄", "</details>\n@team"} {
		q.Evidence = []Evidence{{Path: q.Evidence[0].Path, Line: q.Evidence[0].Line, Quote: quote}}
		if got := testQuiz(q).Markdown(); got != want {
			t.Errorf("quote %q가 본문을 바꿨다:\n%s", quote, got)
		}
	}
}

func TestQuizPromptEvidenceFirst(t *testing.T) {
	data, err := os.ReadFile("../prompts/quiz.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	example := lines[len(lines)-1]
	if _, err := Decode(example); err != nil {
		t.Fatalf("예시를 해석할 수 없다: %v", err)
	}
	last := -1
	for _, key := range []string{"evidence", "kind", "question", "choices", "explanation", "answer"} {
		at := strings.Index(example, `"`+key+`":`)
		if at <= last {
			t.Errorf("%s의 순서가 틀렸다: %s", key, example)
		}
		last = at
	}
}
