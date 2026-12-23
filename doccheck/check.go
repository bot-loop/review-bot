package doccheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/bot-loop/review-bot/finding"
)

// 모델의 답.
const (
	statusMet           = "met"
	statusMissing       = "missing"
	statusNotApplicable = "not_applicable"
)

// Answer.Dropped의 키. 답을 버린 이유다. 위에서부터 처음 맞는 것 하나만 센다.
const (
	DropJSON      = "bad_json"
	DropMissingID = "missing_id"
	DropUnknownID = "unknown_id"
	DropDuplicate = "duplicate_id"
	DropStatus    = "bad_status"
	DropEvidence  = "bad_evidence"
	DropBody      = "bad_body"
)

const (
	maxEvidence  = 5
	maxBodyBytes = 1000 // Clean 뒤의 바이트
)

// Opinion은 지침 항목 하나에 모델이 쓴 글이다. 누락 의견과 해당 없음의 이유에 함께 쓴다.
type Opinion struct {
	Item string `json:"item"` // 지침 번호
	Text string `json:"text"` // 지침 문장. Clean 뒤
	Body string `json:"body"` // Clean 뒤
}

// Met은 문서에서 확인한 항목이다. 인용은 문서의 글이라 남기지 않는다.
type Met struct {
	Item  string `json:"item"`
	Lines []int  `json:"lines"`
}

// Answer는 문서 하나의 답을 검사한 결과다. 목록은 모두 지침 순서다.
type Answer struct {
	Opinions      []Opinion      `json:"opinions"`
	NotApplicable []Opinion      `json:"not_applicable"`
	Met           []Met          `json:"met"`
	Unanswered    []string       `json:"unanswered"`
	Dropped       map[string]int `json:"dropped"`
}

// entryDoc은 모델이 낸 답 하나다. 빠진 필드를 알 수 있게 포인터로 받는다.
type entryDoc struct {
	ID       *string `json:"id"`
	Evidence []struct {
		Line  *int    `json:"line"`
		Quote *string `json:"quote"`
	} `json:"evidence"`
	Body   *string `json:"body"`
	Status *string `json:"status"`
}

// reply는 검사를 통과한 답이다.
type reply struct {
	status string
	body   string
	lines  []int
}

// Decode는 모델 응답 {"items":[…]}을 항목별로 나눈다. 항목의 내용은 Check가 하나씩 본다.
// 오류 문구에는 모델이 쓴 글이 섞일 수 있어 밖으로 옮기지 않는다.
func Decode(text string) ([]json.RawMessage, error) {
	var doc struct {
		Items *[]json.RawMessage `json:"items"`
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("JSON 값 뒤에 내용이 더 있다")
	}
	if doc.Items == nil {
		return nil, errors.New("items가 없다")
	}
	return *doc.Items, nil
}

// Check는 답을 하나씩 검사해 받아들인 것을 지침 순서로 나누고, 버린 답을 이유별로 센다.
// asked는 이 문서에 물은 항목, lines는 문서의 줄이다.
func Check(entries []json.RawMessage, asked []Guideline, lines []string) Answer {
	out := Answer{
		Opinions: []Opinion{}, NotApplicable: []Opinion{}, Met: []Met{}, Unanswered: []string{}, Dropped: map[string]int{},
	}
	accepted := map[string]reply{}
	for _, raw := range entries {
		id, r, reason := checkEntry(raw, asked, accepted, lines)
		if reason != "" {
			out.Dropped[reason]++
			continue
		}
		accepted[id] = r
	}
	for _, g := range asked {
		r, ok := accepted[g.ID]
		if !ok {
			out.Unanswered = append(out.Unanswered, g.ID)
			continue
		}
		opinion := Opinion{Item: g.ID, Text: Clean(g.Text), Body: r.body}
		switch r.status {
		case statusMissing:
			out.Opinions = append(out.Opinions, opinion)
		case statusNotApplicable:
			out.NotApplicable = append(out.NotApplicable, opinion)
		case statusMet:
			out.Met = append(out.Met, Met{Item: g.ID, Lines: r.lines})
		}
	}
	return out
}

func checkEntry(raw json.RawMessage, asked []Guideline, accepted map[string]reply, lines []string) (id string, r reply, reason string) {
	var doc *entryDoc // null은 nil로 남는다
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil || doc == nil {
		return "", r, DropJSON
	}
	if doc.ID == nil || strings.TrimSpace(*doc.ID) == "" {
		return "", r, DropMissingID
	}
	id = *doc.ID
	if !slices.ContainsFunc(asked, func(g Guideline) bool { return g.ID == id }) {
		return "", r, DropUnknownID
	}
	if _, ok := accepted[id]; ok {
		return "", r, DropDuplicate
	}
	if doc.Status == nil {
		return "", r, DropStatus
	}
	r.status = *doc.Status
	switch r.status {
	case statusMet:
		var ok bool
		if r.lines, ok = checkEvidence(doc, lines); !ok {
			return "", r, DropEvidence
		}
	case statusMissing, statusNotApplicable:
		if doc.Body == nil {
			return "", r, DropBody
		}
		// 길면 자르지 않고 버린다. 자르면 가리기 전 값의 일부가 남는 경로가 생긴다.
		if r.body = Clean(*doc.Body); r.body == "" || len(r.body) > maxBodyBytes {
			return "", r, DropBody
		}
	default:
		return "", r, DropStatus
	}
	return id, r, ""
}

// checkEvidence는 근거로 든 줄이 모두 문서의 그 줄과 같고 제목이 아닌 줄이 하나는 있는지 본다.
func checkEvidence(doc *entryDoc, lines []string) ([]int, bool) {
	if len(doc.Evidence) < 1 || len(doc.Evidence) > maxEvidence {
		return nil, false
	}
	var out []int
	onlyHeadings := true
	for _, e := range doc.Evidence {
		if e.Line == nil || e.Quote == nil || *e.Line < 1 || *e.Line > len(lines) {
			return nil, false
		}
		actual := strings.TrimSpace(lines[*e.Line-1])
		if actual == "" || strings.TrimSpace(*e.Quote) != actual {
			return nil, false
		}
		if !strings.HasPrefix(actual, "#") {
			onlyHeadings = false
		}
		out = append(out, *e.Line)
	}
	return out, !onlyHeadings
}

// Clean은 모델이 쓴 글에서 멘션·이미지·링크·HTML을 글자로 남기고 비밀값을 가린다.
func Clean(s string) string {
	s, _ = finding.Sanitize(s)
	s, _ = finding.MaskSecrets(s)
	return strings.TrimSpace(s)
}
