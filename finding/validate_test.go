package finding

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func loadBasicDiff(t *testing.T) Diff {
	t.Helper()
	data, err := os.ReadFile("testdata/basic.diff")
	if err != nil {
		t.Fatal(err)
	}
	d, err := ParseDiff(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// baseFinding은 basic.diff의 app/main.go 3번째 줄(추가 줄)에 단 멀쩡한 지적이다.
func baseFinding() map[string]any {
	return map[string]any{
		"path":           "app/main.go",
		"start_line":     3,
		"end_line":       3,
		"severity":       "medium",
		"category":       "correctness",
		"confidence":     0.8,
		"body":           "호출하는 쪽 확인이 빠졌다.",
		"evidence_lines": []int{3},
		"counterexample": "",
	}
}

func rawFinding(t *testing.T, mutate func(m map[string]any)) json.RawMessage {
	t.Helper()
	m := baseFinding()
	if mutate != nil {
		mutate(m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func validateOne(t *testing.T, d Diff, raw json.RawMessage) Result {
	t.Helper()
	return Validate(d, File{Findings: []json.RawMessage{raw}})
}

func TestValidate(t *testing.T) {
	d := loadBasicDiff(t)
	set := func(k string, v any) func(map[string]any) {
		return func(m map[string]any) { m[k] = v }
	}
	del := func(k string) func(map[string]any) {
		return func(m map[string]any) { delete(m, k) }
	}
	lines := func(s, e int) func(map[string]any) {
		return func(m map[string]any) { m["start_line"], m["end_line"] = s, e }
	}
	at := func(path string, s, e int) func(map[string]any) {
		return func(m map[string]any) { m["path"], m["start_line"], m["end_line"] = path, s, e }
	}

	tests := []struct {
		name   string
		mutate func(map[string]any)
		want   []Reason // nil이면 통과
	}{
		{"정상", nil, nil},
		{"확신 0 경계", set("confidence", 0), nil},
		{"확신 1 경계", set("confidence", 1), nil},
		{"범위 200줄 경계는 위치 검사까지 간다", lines(1, 200), []Reason{ReasonOutsideHunk}},
		{"새 파일", at("app/new.go", 1, 3), nil},
		{"이름 바뀐 파일은 새 경로를 쓴다", at("docs/manual.txt", 6, 6), nil},
		{"이름 바뀌기 전 경로", at("docs/guide.txt", 6, 6), []Reason{ReasonPathNotInDiff}},

		{"필드 없음 path", del("path"), []Reason{ReasonMissingField}},
		{"필드 없음 start_line", del("start_line"), []Reason{ReasonMissingField}},
		{"필드 없음 end_line", del("end_line"), []Reason{ReasonMissingField}},
		{"필드 없음 severity", del("severity"), []Reason{ReasonMissingField}},
		{"필드 없음 category", del("category"), []Reason{ReasonMissingField}},
		{"필드 없음 confidence", del("confidence"), []Reason{ReasonMissingField}},
		{"필드 없음 body", del("body"), []Reason{ReasonMissingField}},
		{"빈 문자열 path", set("path", ""), []Reason{ReasonMissingField}},
		{"빈 문자열 body", set("body", ""), []Reason{ReasonMissingField}},

		{"절대 경로", set("path", "/etc/passwd"), []Reason{ReasonBadPath}},
		{"상위 경로", set("path", "a/../b.go"), []Reason{ReasonBadPath}},
		{"상위 경로만", set("path", ".."), []Reason{ReasonBadPath}},
		{"역슬래시 경로", set("path", `app\main.go`), []Reason{ReasonBadPath}},
		{"NUL 경로", set("path", "app/main.go\x00.txt"), []Reason{ReasonBadPath}},
		{"제어 문자 경로", set("path", "app/main.go\n"), []Reason{ReasonBadPath}},
		{"C1 제어 문자 경로", set("path", "app/main\u0085.go"), []Reason{ReasonBadPath}},
		{"512바이트 초과 경로", set("path", strings.Repeat("a", 513)), []Reason{ReasonBadPath}},
		{"512바이트 경로는 길이로는 안 걸린다", set("path", strings.Repeat("a", 512)), []Reason{ReasonPathNotInDiff}},

		{"줄 뒤집힘", lines(10, 5), []Reason{ReasonBadLineRange}},
		{"시작 0", lines(0, 3), []Reason{ReasonBadLineRange}},
		{"시작 음수", lines(-1, 3), []Reason{ReasonBadLineRange}},
		{"범위 201줄", lines(1, 201), []Reason{ReasonBadLineRange}},

		{"알 수 없는 severity", set("severity", "blocker"), []Reason{ReasonUnknownSev}},
		{"대문자 severity", set("severity", "High"), []Reason{ReasonUnknownSev}},
		{"category 형식", set("category", "Bug Fix"), []Reason{ReasonBadCategory}},
		{"category 대문자 시작", set("category", "Bug"), []Reason{ReasonBadCategory}},
		{"category 32자 초과", set("category", "a"+strings.Repeat("b", 32)), []Reason{ReasonBadCategory}},
		{"category 32자", set("category", "a"+strings.Repeat("b", 31)), nil},
		{"확신 1.5", set("confidence", 1.5), []Reason{ReasonBadConfidence}},
		{"확신 음수", set("confidence", -0.1), []Reason{ReasonBadConfidence}},

		{"빈 근거", set("evidence_lines", []int{}), []Reason{ReasonEmptyEvidence}},
		{"근거 null", set("evidence_lines", nil), []Reason{ReasonEmptyEvidence}},
		{"근거 필드 없음", del("evidence_lines"), []Reason{ReasonEmptyEvidence}},
		{"근거 0", set("evidence_lines", []int{0}), []Reason{ReasonBadEvidence}},
		{"근거 음수가 섞임", set("evidence_lines", []int{5, -2}), []Reason{ReasonBadEvidence}},
		{"근거 21개", set("evidence_lines", seq(1, 21)), []Reason{ReasonBadEvidence}},
		{"근거 20개", set("evidence_lines", seq(1, 20)), nil},
		{"같은 근거 반복은 개수에 안 센다", set("evidence_lines", append(seq(1, 20), seq(1, 20)...)), nil},

		{"없는 파일", at("app/ghost.go", 3, 3), []Reason{ReasonPathNotInDiff}},
		{"삭제 파일", at("app/old.go", 1, 1), []Reason{ReasonPathNotInDiff}},
		{"바이너리", at("assets/logo.png", 1, 1), []Reason{ReasonNoHunk}},
		{"hunk 밖(끝+1)", lines(9, 9), []Reason{ReasonOutsideHunk}},
		{"hunk 밖(시작-1)", at("docs/manual.txt", 2, 2), []Reason{ReasonOutsideHunk}},
		{"hunk 끝을 넘는 범위", lines(5, 9), []Reason{ReasonOutsideHunk}},
		{"두 hunk 걸침", lines(8, 25), []Reason{ReasonOutsideHunk}},
		{"문맥 줄만", lines(1, 2), []Reason{ReasonNoAddedLine}},
		{"문맥 줄만(둘째 hunk)", lines(29, 31), []Reason{ReasonNoAddedLine}},
		{"추가 줄을 걸친 범위", lines(1, 3), nil},
		{"둘째 hunk 추가 줄", lines(28, 28), nil},

		{"본문 4000바이트", set("body", strings.Repeat("a", 4000)), nil},
		{"본문 4001바이트", set("body", strings.Repeat("a", 4001)), []Reason{ReasonBodyTooLong}},
		{"반례 2000바이트", set("counterexample", strings.Repeat("a", 2000)), nil},
		{"반례 2001바이트", set("counterexample", strings.Repeat("a", 2001)), []Reason{ReasonBodyTooLong}},
		{"긴 URL은 무력화 뒤 길이로 잰다", set("body", "https://e.x/"+strings.Repeat("a", 5000)), nil},
		{"무력화로 늘어난 본문은 늘어난 길이로 잰다", set("body", strings.Repeat("<", 1001)), []Reason{ReasonBodyTooLong}},
		{"공백 본문", set("body", "   \n\t"), []Reason{ReasonEmptyBody}},
		{"무력화로 사라지는 본문", set("body", "[1]: https://e.x"), []Reason{ReasonEmptyBody}},

		{"이유 여러 개", func(m map[string]any) { m["severity"] = "x"; m["category"] = "Y" }, []Reason{ReasonUnknownSev, ReasonBadCategory}},
		{"이유 여러 개는 표 순서", func(m map[string]any) {
			m["confidence"] = 9
			m["category"] = "Y"
			m["start_line"] = 0
			m["body"] = strings.Repeat("a", 4001)
		}, []Reason{ReasonBadLineRange, ReasonBadCategory, ReasonBadConfidence, ReasonBodyTooLong}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := validateOne(t, d, rawFinding(t, tc.mutate))
			if tc.want == nil {
				if len(res.Accepted) != 1 || len(res.Rejected) != 0 {
					t.Fatalf("통과해야 한다: %+v", res)
				}
				return
			}
			if len(res.Accepted) != 0 || len(res.Rejected) != 1 {
				t.Fatalf("버려야 한다: %+v", res)
			}
			if got := res.Rejected[0].Reasons; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("이유 = %v, want %v", got, tc.want)
			}
		})
	}
}

func seq(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

func TestValidateAccepted(t *testing.T) {
	d := loadBasicDiff(t)
	res := validateOne(t, d, rawFinding(t, func(m map[string]any) {
		m["evidence_lines"] = []int{5, 3, 5}
	}))
	if len(res.Accepted) != 1 {
		t.Fatalf("%+v", res)
	}
	f := res.Accepted[0]
	if len(f.ID) != 16 || f.Severity != f.SeverityRaw || f.Severity != SeverityMedium {
		t.Errorf("id/severity: %+v", f)
	}
	if !reflect.DeepEqual(f.EvidenceLines, []int{3, 5}) {
		t.Errorf("evidence = %v, want [3 5]", f.EvidenceLines)
	}
	if res.Version != 1 {
		t.Errorf("version = %d", res.Version)
	}
}

func TestValidateBadJSON(t *testing.T) {
	d := loadBasicDiff(t)
	cases := map[string]string{
		"모르는 필드 id":           `{"id":"x","path":"app/main.go"}`,
		"모르는 필드 severity_raw": `{"severity_raw":"low"}`,
		"null":                `null`,
		"숫자":                  `5`,
		"문자열":                 `"x"`,
		"배열":                  `[]`,
		"줄 번호가 문자열":           `{"path":"app/main.go","start_line":"3"}`,
		"줄 번호가 소수":            `{"path":"app/main.go","start_line":3.5}`,
		"근거가 문자열 배열":          `{"evidence_lines":["3"]}`,
		"객체 뒤에 쓰레기":           `{"path":"a"} {"path":"b"}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			res := validateOne(t, d, json.RawMessage(raw))
			if len(res.Accepted) != 0 || len(res.Rejected) != 1 {
				t.Fatalf("%+v", res)
			}
			if got := res.Rejected[0].Reasons; !reflect.DeepEqual(got, []Reason{ReasonBadJSON}) {
				t.Fatalf("이유 = %v", got)
			}
		})
	}
}

func TestValidateSanitizesBodyAndCounterexample(t *testing.T) {
	d := loadBasicDiff(t)
	res := validateOne(t, d, rawFinding(t, func(m map[string]any) {
		m["body"] = "@octocat <img src=x> ![a](https://e.x/a.png)"
		m["counterexample"] = "@team [여기](https://e.x) www.e.x"
	}))
	if len(res.Accepted) != 1 {
		t.Fatalf("%+v", res)
	}
	f := res.Accepted[0]
	wantBody := "＠octocat &lt;img src=x> [이미지 제거: a]"
	wantCounter := "＠team 여기 [링크 제거]"
	if f.Body != wantBody || f.Counterexample != wantCounter {
		t.Errorf("body=%q counter=%q", f.Body, f.Counterexample)
	}
	if !reflect.DeepEqual(f.Sanitized, []string{"mention", "image", "link", "html"}) {
		t.Errorf("sanitized = %v", f.Sanitized)
	}
}

func TestValidateMentionOnlyBodySurvives(t *testing.T) {
	d := loadBasicDiff(t)
	res := validateOne(t, d, rawFinding(t, func(m map[string]any) { m["body"] = "@" }))
	if len(res.Accepted) != 1 || res.Accepted[0].Body != "＠" {
		t.Fatalf("%+v", res)
	}
}

func TestValidateDuplicate(t *testing.T) {
	d := loadBasicDiff(t)
	same := rawFinding(t, nil)
	reworded := rawFinding(t, func(m map[string]any) { m["body"] = "  호출하는   쪽 확인이 빠졌다. " })
	// 무력화 뒤 본문이 같으면 같은 지적이다(id는 무력화한 본문으로 만든다).
	mentionA := rawFinding(t, func(m map[string]any) { m["body"] = "@octocat 확인" })
	mentionB := rawFinding(t, func(m map[string]any) { m["body"] = "＠octocat 확인" })
	otherLine := rawFinding(t, func(m map[string]any) { m["start_line"], m["end_line"] = 3, 5 })
	res := Validate(d, File{Findings: []json.RawMessage{same, same, reworded, otherLine, mentionA, mentionB}})
	if len(res.Accepted) != 3 {
		t.Fatalf("accepted = %d: %+v", len(res.Accepted), res)
	}
	if len(res.Rejected) != 3 {
		t.Fatalf("rejected = %+v", res.Rejected)
	}
	for i, wantIdx := range []int{1, 2, 5} {
		r := res.Rejected[i]
		if r.Index != wantIdx || !reflect.DeepEqual(r.Reasons, []Reason{ReasonDuplicateID}) {
			t.Errorf("rejected[%d] = %+v", i, r)
		}
	}
}

func TestValidateTooMany(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("diff --git a/big.go b/big.go\n--- a/big.go\n+++ b/big.go\n@@ -0,0 +1,150 @@\n")
	for i := 1; i <= 150; i++ {
		fmt.Fprintf(&sb, "+line %d\n", i)
	}
	d, err := ParseDiff(strings.NewReader(sb.String()))
	if err != nil {
		t.Fatal(err)
	}
	var f File
	for i := 1; i <= 101; i++ {
		f.Findings = append(f.Findings, rawFinding(t, func(m map[string]any) {
			m["path"], m["start_line"], m["end_line"] = "big.go", i, i
		}))
	}
	res := Validate(d, f)
	if len(res.Accepted) != 100 || len(res.Rejected) != 1 {
		t.Fatalf("accepted=%d rejected=%d", len(res.Accepted), len(res.Rejected))
	}
	r := res.Rejected[0]
	if r.Index != 100 || !reflect.DeepEqual(r.Reasons, []Reason{ReasonTooMany}) {
		t.Errorf("rejected = %+v", r)
	}
}

func TestValidateEmptyResultIsNotNull(t *testing.T) {
	res := Validate(loadBasicDiff(t), File{Findings: []json.RawMessage{}})
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"version":1,"accepted":[],"rejected":[]}`; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}

func TestValidateRejectedRecord(t *testing.T) {
	d := loadBasicDiff(t)
	long := strings.Repeat("가", 100) // 300바이트
	res := validateOne(t, d, rawFinding(t, func(m map[string]any) { m["path"], m["start_line"], m["end_line"] = long, 7, 8 }))
	if len(res.Rejected) != 1 {
		t.Fatalf("%+v", res)
	}
	r := res.Rejected[0]
	if len(r.Path) > 200 || !strings.HasPrefix(long, r.Path) || r.Path == "" {
		t.Errorf("path = %q (%d바이트)", r.Path, len(r.Path))
	}
	if r.StartLine != 7 || r.EndLine != 8 || r.Index != 0 {
		t.Errorf("%+v", r)
	}
}

func TestDecodeFile(t *testing.T) {
	ok := map[string]string{
		"빈 배열":  `{"findings":[]}`,
		"지적 하나": `{"findings":[{}]}`,
	}
	for name, in := range ok {
		if _, err := DecodeFile(strings.NewReader(in)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"최상위 배열":        `[]`,
		"최상위 모르는 필드":    `{"findings":[],"extra":1}`,
		"findings 없음":   `{}`,
		"findings null": `{"findings":null}`,
		"findings 객체":   `{"findings":{}}`,
		"null":          `null`,
		"뒤에 내용":         `{"findings":[]} {}`,
		"빈 입력":          ``,
		"깨진 JSON":       `{"findings":[`,
	}
	for name, in := range bad {
		if _, err := DecodeFile(strings.NewReader(in)); err == nil {
			t.Errorf("%s: 오류여야 한다", name)
		}
	}
}

func TestSeverityRank(t *testing.T) {
	want := map[Severity]int{SeverityCritical: 4, SeverityHigh: 3, SeverityMedium: 2, SeverityLow: 1, "x": 0, "": 0}
	for s, r := range want {
		if s.Rank() != r {
			t.Errorf("%q.Rank() = %d, want %d", s, s.Rank(), r)
		}
	}
}
