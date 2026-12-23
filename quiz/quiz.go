// Package quiz는 PR 작성자의 이해 확인 문제를 검사하고, 댓글 본문을 쓰고, 답을 채점한다.
// 모든 함수는 파일·git·모델에 접근하지 않는다.
package quiz

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/bot-loop/review-bot/finding"
)

// 문항 종류.
const (
	kindOutput      = "output"
	kindFailingTest = "failing_test"
)

// Quiz.Dropped의 키. 버린 문항의 이유다.
const (
	DropKind     = "bad_kind"
	DropEvidence = "bad_evidence"
	DropText     = "bad_text"
	DropChoices  = "bad_choices"
	DropAnswer   = "bad_answer"
	DropLimit    = "over_limit"
)

// 문항 검사 한도. 글 길이는 Sanitize 뒤의 바이트다.
const (
	maxEvidence         = 5
	minChoices          = 2
	maxChoices          = 4
	maxQuestionBytes    = 600
	maxChoiceBytes      = 200
	maxExplanationBytes = 1000
)

// Version은 quiz.json의 형식 판이다.
const Version = 1

// Question은 문항 하나다. 필드 순서는 근거가 정답보다 먼저다.
type Question struct {
	Evidence    []Evidence `json:"evidence"`
	Kind        string     `json:"kind"`
	Question    string     `json:"question"`
	Choices     []string   `json:"choices"`
	Explanation string     `json:"explanation"`
	Answer      int        `json:"answer"` // 1부터 센 보기 번호
}

// Evidence는 근거 줄 하나다. Quote는 Sanitize를 거치지 않은 파일의 줄이라 댓글에 쓰지 않는다.
type Evidence struct {
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Quote string `json:"quote"`
}

// Quiz는 quiz.json이다.
type Quiz struct {
	Version   int            `json:"version"`
	HeadSHA   string         `json:"head_sha"`
	Questions []Question     `json:"questions"`
	Dropped   map[string]int `json:"dropped"`
}

// 빠진 필드를 알 수 있게 포인터로 받는다.
type questionDoc struct {
	Evidence *[]struct {
		Path  *string `json:"path"`
		Line  *int    `json:"line"`
		Quote *string `json:"quote"`
	} `json:"evidence"`
	Kind        *string   `json:"kind"`
	Question    *string   `json:"question"`
	Choices     *[]string `json:"choices"`
	Explanation *string   `json:"explanation"`
	Answer      *int      `json:"answer"`
}

// Decode는 모델 응답 {"questions":[…]}을 읽는다. 모르는 필드, 빠진 필드, 뒤따르는 값은 오류다.
// 오류 문구에는 모델이 쓴 글이 섞일 수 있어 밖으로 옮기지 않는다.
func Decode(text string) ([]Question, error) {
	var doc struct {
		Questions *[]questionDoc `json:"questions"`
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("JSON 값 뒤에 내용이 더 있다")
	}
	if doc.Questions == nil {
		return nil, errors.New("questions가 없다")
	}
	out := []Question{}
	for i, in := range *doc.Questions {
		missing := fmt.Errorf("questions[%d]: 빠진 필드가 있다", i)
		if in.Evidence == nil || in.Kind == nil || in.Question == nil || in.Choices == nil ||
			in.Explanation == nil || in.Answer == nil {
			return nil, missing
		}
		q := Question{
			Kind: *in.Kind, Question: *in.Question, Choices: *in.Choices,
			Explanation: *in.Explanation, Answer: *in.Answer,
		}
		for _, e := range *in.Evidence {
			if e.Path == nil || e.Line == nil || e.Quote == nil {
				return nil, missing
			}
			q.Evidence = append(q.Evidence, Evidence{Path: *e.Path, Line: *e.Line, Quote: *e.Quote})
		}
		out = append(out, q)
	}
	return out, nil
}

// Check는 문항을 검사해 통과한 것을 limit개까지 남기고, 버린 문항을 이유별로 센다.
// line은 head 커밋 파일의 n번째 줄이다. 남는 문항의 글은 Sanitize를 거친 값이다(Evidence 제외).
func Check(qs []Question, d finding.Diff, line func(path string, n int) (string, bool), limit int) ([]Question, map[string]int) {
	kept, dropped := []Question{}, map[string]int{}
	for _, q := range qs {
		clean, reason := checkOne(q, d, line)
		if reason == "" && len(kept) >= limit {
			reason = DropLimit
		}
		if reason != "" {
			dropped[reason]++
			continue
		}
		kept = append(kept, clean)
	}
	return kept, dropped
}

func checkOne(q Question, d finding.Diff, line func(string, int) (string, bool)) (Question, string) {
	if q.Kind != kindOutput && q.Kind != kindFailingTest {
		return q, DropKind
	}
	if len(q.Evidence) < 1 || len(q.Evidence) > maxEvidence {
		return q, DropEvidence
	}
	out := q
	out.Evidence = make([]Evidence, len(q.Evidence))
	for i, e := range q.Evidence {
		if _, ok := d[e.Path]; !ok {
			return q, DropEvidence
		}
		actual, ok := line(e.Path, e.Line)
		actual = strings.TrimSpace(actual)
		if !ok || actual == "" || strings.TrimSpace(e.Quote) != actual {
			return q, DropEvidence
		}
		out.Evidence[i] = Evidence{Path: e.Path, Line: e.Line, Quote: actual}
	}

	ok := true
	clean := func(s string, maxBytes int) string {
		c, valid := cleanText(s, maxBytes)
		ok = ok && valid
		return c
	}
	out.Question = clean(q.Question, maxQuestionBytes)
	out.Explanation = clean(q.Explanation, maxExplanationBytes)
	out.Choices = make([]string, len(q.Choices))
	for i, c := range q.Choices {
		out.Choices[i] = clean(c, maxChoiceBytes)
	}
	if !ok {
		return q, DropText
	}

	if len(out.Choices) < minChoices || len(out.Choices) > maxChoices {
		return q, DropChoices
	}
	seen := map[string]bool{}
	for _, c := range out.Choices {
		if seen[c] {
			return q, DropChoices
		}
		seen[c] = true
	}
	if q.Answer < 1 || q.Answer > len(out.Choices) {
		return q, DropAnswer
	}
	return out, ""
}

// cleanText는 모델이 쓴 한 줄 글을 Sanitize한다. 비었거나, 줄바꿈·코드 울타리가 있거나, 길면 false다.
// 링크를 지우면 백틱이 이어 붙을 수 있어 Sanitize 앞뒤를 모두 본다.
func cleanText(s string, maxBytes int) (string, bool) {
	out, _ := finding.Sanitize(s)
	out = strings.TrimSpace(out)
	for _, v := range []string{s, out} {
		if strings.Contains(v, "```") || strings.Contains(v, "~~~") || strings.ContainsFunc(v, isLineBreak) {
			return "", false
		}
	}
	return out, out != "" && len(out) <= maxBytes
}

// isLineBreak는 탭을 뺀 제어 문자와 유니코드 줄·문단 구분자다.
func isLineBreak(r rune) bool {
	return (unicode.IsControl(r) && r != '\t') || r == '\u2028' || r == '\u2029'
}

// marker는 퀴즈 댓글의 첫 줄이다.
func marker(head string) string {
	return fmt.Sprintf("<!-- reviewbot:quiz v=%d head=%s -->", Version, head)
}

// Markdown은 댓글 본문이다. 정답, 해설, 근거 줄은 <details> 안에만 둔다.
// 글은 Check를 거친 값이어야 하고, Evidence.Path는 호출자가 표시용으로 바꿔 넘긴다.
func (q Quiz) Markdown() string {
	var b strings.Builder
	b.WriteString(marker(q.HeadSHA) + "\n## 이해 확인 문제\n\n")
	b.WriteString("머지와 관계없는 문제입니다. PR 작성자가 `/quiz 1C 2A`처럼 댓글을 남기면 채점합니다.\n")
	for i, item := range q.Questions {
		fmt.Fprintf(&b, "\n**%d.** %s\n\n", i+1, item.Question)
		for j, c := range item.Choices {
			fmt.Fprintf(&b, "- %c. %s\n", 'A'+j, c)
		}
	}
	b.WriteString("\n<details>\n<summary>정답 보기</summary>\n")
	for i, item := range q.Questions {
		refs := make([]string, len(item.Evidence))
		for j, e := range item.Evidence {
			refs[j] = fmt.Sprintf("`%s:%d`", e.Path, e.Line)
		}
		fmt.Fprintf(&b, "\n**%d.** %c. %s (근거: %s)\n", i+1, 'A'+item.Answer-1, item.Explanation, strings.Join(refs, ", "))
	}
	b.WriteString("\n</details>\n")
	return b.String()
}
