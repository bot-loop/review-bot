package doccheck

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

var (
	testAsked = []Guideline{{ID: "SEC-01", Text: "하나"}, {ID: "SEC-02", Text: "둘 @team"}, {ID: "SEC-03", Text: "셋"}}
	testLines = []string{"# 제목", "", "  본문 한 줄", "## 비밀값", "키는 저장소에 둠"}
)

func check(t *testing.T, entries ...string) Answer {
	t.Helper()
	decoded, err := Decode(`{"items":[` + strings.Join(entries, ",") + `]}`)
	if err != nil {
		t.Fatal(err)
	}
	return Check(decoded, testAsked, testLines)
}

func missing(id, body string) string {
	b, _ := json.Marshal(body) // 문자열이라 실패하지 않는다
	return `{"id":"` + id + `","evidence":[],"body":` + string(b) + `,"status":"missing"}`
}

func met(evidence string) string {
	return `{"id":"SEC-01","evidence":` + evidence + `,"body":"","status":"met"}`
}

// expectDropped는 모든 답이 한 이유로만 버려졌는지 본다.
func expectDropped(t *testing.T, got Answer, reason string, n int) {
	t.Helper()
	if !reflect.DeepEqual(got.Dropped, map[string]int{reason: n}) || len(got.Opinions)+len(got.Met)+len(got.NotApplicable) != 0 ||
		len(got.Unanswered) != len(testAsked) {
		t.Errorf("answer = %+v, want dropped %s %d", got, reason, n)
	}
}

func TestCheck(t *testing.T) {
	got := check(t,
		`{"id":"SEC-03","evidence":[{"line":4,"quote":"## 비밀값"},{"line":3,"quote":"본문 한 줄 "}],"body":"읽지 않음","status":"met"}`,
		`{"id":"SEC-02","evidence":[{"line":99,"quote":"읽지 않음"}],"body":" 이유 ","status":"not_applicable"}`,
		missing("SEC-01", "없음"),
	)
	want := Answer{
		Opinions:      []Opinion{{Item: "SEC-01", Text: "하나", Body: "없음"}},
		NotApplicable: []Opinion{{Item: "SEC-02", Text: "둘 ＠team", Body: "이유"}},
		Met:           []Met{{Item: "SEC-03", Lines: []int{4, 3}}},
		Unanswered:    []string{}, Dropped: map[string]int{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answer = %+v, want %+v", got, want)
	}
}

func TestCheckKeepsGuidelineOrder(t *testing.T) {
	got := check(t, missing("SEC-03", "c"), missing("SEC-01", "a"), missing("SEC-02", "b"))
	var ids []string
	for _, o := range got.Opinions {
		ids = append(ids, o.Item)
	}
	if strings.Join(ids, " ") != "SEC-01 SEC-02 SEC-03" {
		t.Errorf("ids = %v", ids)
	}
}

func TestCheckDropsBadJSON(t *testing.T) {
	expectDropped(t, check(t,
		`null`, `1`, `"SEC-01"`, `[]`,
		`{"id":1,"evidence":[],"body":"b","status":"missing"}`,
		`{"id":"SEC-01","evidence":[],"body":"b","status":"missing","severity":"high"}`,
		`{"id":"SEC-01","evidence":[{"line":3,"quote":"본문 한 줄","path":"x"}],"body":"","status":"met"}`,
		`{"id":"SEC-01","evidence":[{"line":"3","quote":"본문 한 줄"}],"body":"","status":"met"}`,
	), DropJSON, 8)
	// 하나가 틀려도 나머지는 쓴다.
	if got := check(t, `1`, missing("SEC-01", "b")); len(got.Opinions) != 1 {
		t.Errorf("answer = %+v", got)
	}
}

func TestCheckDropsMissingID(t *testing.T) {
	expectDropped(t, check(t,
		`{"evidence":[],"body":"b","status":"missing"}`,
		`{"id":null,"evidence":[],"body":"b","status":"missing"}`,
		missing("", "b"), missing(" \\t", "b"),
	), DropMissingID, 4)
}

func TestCheckDropsUnknownID(t *testing.T) {
	expectDropped(t, check(t, missing("SEC-99", "b"), missing("sec-01", "b"), missing("SEC-01 ", "b")), DropUnknownID, 3)
}

func TestCheckDropsDuplicateID(t *testing.T) {
	got := check(t, missing("SEC-01", "앞"), missing("SEC-01", "뒤"))
	if len(got.Opinions) != 1 || got.Opinions[0].Body != "앞" || !reflect.DeepEqual(got.Dropped, map[string]int{DropDuplicate: 1}) {
		t.Errorf("answer = %+v", got)
	}
	// 앞의 답이 버려졌으면 뒤의 답을 쓴다.
	got = check(t, met("[]"), missing("SEC-01", "뒤"))
	if len(got.Opinions) != 1 || got.Opinions[0].Body != "뒤" || !reflect.DeepEqual(got.Dropped, map[string]int{DropEvidence: 1}) {
		t.Errorf("answer = %+v", got)
	}
}

func TestCheckDropsBadStatus(t *testing.T) {
	expectDropped(t, check(t,
		`{"id":"SEC-01","evidence":[],"body":"b"}`,
		`{"id":"SEC-01","evidence":[],"body":"b","status":null}`,
		`{"id":"SEC-01","evidence":[],"body":"b","status":"Missing"}`,
	), DropStatus, 3)
}

func TestCheckRejectsUnsupportedMet(t *testing.T) {
	const ok = `{"line":3,"quote":"본문 한 줄"}`
	for name, evidence := range map[string]string{
		"none":          `[]`,
		"null":          `null`,
		"other_quote":   `[{"line":3,"quote":"본문"}]`,
		"other_line":    `[{"line":5,"quote":"본문 한 줄"}]`,
		"one_bad":       `[` + ok + `,{"line":5,"quote":"다름"}]`,
		"line_zero":     `[{"line":0,"quote":""}]`,
		"line_after":    `[{"line":6,"quote":""}]`,
		"blank_line":    `[` + ok + `,{"line":2,"quote":""}]`,
		"no_line":       `[{"quote":"본문 한 줄"}]`,
		"no_quote":      `[{"line":3}]`,
		"six_evidences": `[` + strings.Repeat(ok+",", 5) + ok + `]`,
	} {
		t.Run(name, func(t *testing.T) { expectDropped(t, check(t, met(evidence)), DropEvidence, 1) })
	}
	if got := check(t, met(`[`+strings.Repeat(ok+",", 4)+ok+`]`)); len(got.Met) != 1 {
		t.Errorf("근거 5줄을 버렸다: %+v", got)
	}
}

func TestCheckRejectsHeadingOnlyEvidence(t *testing.T) {
	const heading = `{"line":4,"quote":"## 비밀값"}`
	expectDropped(t, check(t, met(`[`+heading+`]`)), DropEvidence, 1)
	if got := check(t, met(`[`+heading+`,{"line":5,"quote":"키는 저장소에 둠"}]`)); len(got.Met) != 1 {
		t.Errorf("본문 줄이 함께 있는 근거를 버렸다: %+v", got)
	}
}

func TestCheckReportsUnanswered(t *testing.T) {
	got := check(t, missing("SEC-02", "b"), missing("SEC-03", ""))
	if !reflect.DeepEqual(got.Unanswered, []string{"SEC-01", "SEC-03"}) {
		t.Errorf("unanswered = %v", got.Unanswered)
	}
}

func TestCheckBodyLimit(t *testing.T) {
	if got := check(t, missing("SEC-01", strings.Repeat("a", 1000))); len(got.Opinions) != 1 {
		t.Errorf("1000바이트를 버렸다: %+v", got.Dropped)
	}
	expectDropped(t, check(t,
		missing("SEC-01", strings.Repeat("a", 1001)),
		missing("SEC-01", " \n"),
		missing("SEC-01", "[x]: y"),
		`{"id":"SEC-01","evidence":[],"status":"missing"}`,
		`{"id":"SEC-01","evidence":[],"body":"","status":"not_applicable"}`,
	), DropBody, 5)
}

func TestCheckCleansBody(t *testing.T) {
	token := strings.Repeat("a1B2", 9)
	for name, tc := range map[string]struct{ body, want string }{
		"secret":       {"키 gh" + "p_" + token + " 가 있음", "키 {비밀값 가림} 가 있음"},
		"split_secret": {"키 gh[p_](x)" + token, "키 {비밀값 가림}"},
		"mention":      {"@team 확인", "＠team 확인"},
		"link":         {"[여기](https://example.com)", "여기"},
		"html":         {"<img src=x>", "&lt;img src=x>"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, status := range []string{"missing", "not_applicable"} {
				got := check(t, strings.Replace(missing("SEC-01", tc.body), `"missing"`, strconv.Quote(status), 1))
				written := append(got.Opinions, got.NotApplicable...)
				if len(written) != 1 || written[0].Body != tc.want {
					t.Errorf("%s: answer = %+v, want body %q", status, got, tc.want)
				}
			}
		})
	}
}

func TestDecodeRejects(t *testing.T) {
	for name, text := range map[string]string{
		"empty":        "",
		"array":        `[]`,
		"null":         `null`,
		"unknown_key":  `{"items":[],"summary":"누락 없음"}`,
		"no_items":     `{}`,
		"null_items":   `{"items":null}`,
		"object_items": `{"items":{}}`,
		"code_fence":   "```json\n{\"items\":[]}\n```",
		"trailing":     `{"items":[]} 이상입니다`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Decode(text); err == nil {
				t.Errorf("오류가 없다: %v", got)
			}
		})
	}
	if got, err := Decode("\n{\"items\":[1]}\n"); err != nil || len(got) != 1 {
		t.Errorf("앞뒤 줄바꿈: %v %v", got, err)
	}
}
