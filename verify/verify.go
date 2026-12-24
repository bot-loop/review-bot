// Package verify는 검증 모델의 주장을 네 등급으로 판정한다. 판정 함수는 순수 함수다.
// 모델 출력과 테스트 로그는 신뢰할 수 없는 입력으로 다룬다.
package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/bot-loop/review-bot/finding"
)

// Grade는 지적 하나의 검증 등급이다.
type Grade string

// 네 등급.
const (
	ConfirmedByTest   Grade = "confirmed_by_test"
	RefutedByTest     Grade = "refuted_by_test"
	ConfirmedBySource Grade = "confirmed_by_source"
	Unverified        Grade = "unverified"
)

// Grades는 네 등급 전부다.
var Grades = []Grade{ConfirmedByTest, ConfirmedBySource, RefutedByTest, Unverified}

// GradeReason은 unverified인 까닭이다. 다른 등급에서는 비운다.
type GradeReason string

// unverified의 이유. 위에서부터 처음 맞는 것을 쓴다.
const (
	ReasonOverLimit        GradeReason = "over_limit"
	ReasonFileUnavailable  GradeReason = "file_unavailable"
	ReasonFileTooLarge     GradeReason = "file_too_large"
	ReasonTimeout          GradeReason = "timeout"
	ReasonCallFailed       GradeReason = "call_failed"
	ReasonBadOutput        GradeReason = "bad_output"
	ReasonUnclear          GradeReason = "unclear"
	ReasonEvidenceMismatch GradeReason = "evidence_mismatch"
	ReasonSourceRefutation GradeReason = "source_refutation"
	ReasonNoVerdict        GradeReason = "no_verdict" // plan이 붙인다
)

// test job 결과 가운데 판정에 쓰는 상태. 그 밖의 상태는 테스트 근거가 되지 않는다.
const (
	testPassed = "passed"
	testFailed = "failed"
)

// claim 값.
const (
	supports    = "supports"
	contradicts = "contradicts"
	unclear     = "unclear"
)

// MaxCounterexampleBytes는 무력화 뒤 반례의 한도다. finding.Validate가 지적의 반례에 거는 한도와 같다.
const MaxCounterexampleBytes = 2000

const (
	// pytestID는 pytest의 테스트 식별자다. 공백과 대괄호는 끝의 매개변수 자리에만 올 수 있다.
	pytestID = `(?P<name>[^\s\[]+::[^\s\[]+(?:\[.*?\])?)`
	// xdistPrefix는 pytest-xdist가 결과 앞에 붙이는 작업자와 진행률이다.
	xdistPrefix = `(?:\[gw\d+\] \[ *\d+%\] )?`
	// unittestID는 unittest의 테스트 식별자다. 괄호 안은 클래스 경로이고, subTest의 메시지와 매개변수가 뒤에 붙는다.
	unittestID = `(?P<name>[^\s()]+ \([^\s()]+\)(?: \[.*\])?(?: \(.*\))?)`
	// checkTime은 체크 표시를 쓰는 도구가 이름 뒤에 붙이는 걸린 시간이다.
	checkTime = ` +(?:\(\d+(?:\.\d+)? ?m?s\)|\d+(?:\.\d+)?m?s)`
)

// resultForms는 테스트 하나의 결과를 적는 로그 줄의 형식이다. 줄 전체와 맞아야 한다.
// mark는 결과 표기, name은 테스트 식별자 전체의 자리다. 표기는 이름의 글자와 섞이지 않게 이 자리에서만 읽는다.
var resultForms = []*regexp.Regexp{
	// go test
	regexp.MustCompile(`^--- (?P<mark>PASS|FAIL): (?P<name>\S+) \(\d+\.\d+s\)$`),
	// pytest -v
	regexp.MustCompile(`^` + pytestID + ` (?P<mark>PASSED|FAILED)(?: +\[ *\d+%\])?$`),
	// pytest 요약, pytest-xdist. 메시지는 실패 줄에만 붙는다. 통과 줄은 끝까지가 식별자다.
	regexp.MustCompile(`^` + xdistPrefix + `(?P<mark>PASSED) ` + pytestID + `$`),
	regexp.MustCompile(`^` + xdistPrefix + `(?P<mark>FAILED) ` + pytestID + `(?: - .*)?$`),
	// gotestsum의 testname 형식과 실패 요약. 요약의 식별자는 패키지와 테스트 이름이다.
	regexp.MustCompile(`^(?P<mark>PASS|FAIL) (?P<name>\S+) \(\d+\.\d+s\)$`),
	regexp.MustCompile(`^=== (?P<mark>FAIL): (?P<name>\S+ \S+) \(\d+\.\d+s\)$`),
	// unittest -v와 실패 요약. ERROR는 준비 단계와 모듈 읽기의 오류에도 쓰여 읽지 않는다.
	// 이름이 test인 메서드의 줄이 cargo test 형식과도 맞아 그보다 앞에 둔다.
	regexp.MustCompile(`^` + unittestID + ` \.\.\. (?P<mark>ok|FAIL)$`),
	regexp.MustCompile(`^(?P<mark>FAIL): ` + unittestID + `$`),
	// cargo-nextest. 식별자는 바이너리와 테스트 이름이다. TRY가 붙은 줄은 재시도 중의 결과라 맞지 않는다.
	regexp.MustCompile(`^(?P<mark>PASS|FAIL) \[ *\d+\.\d+s\](?: \( *\d+/\d+\))? (?P<name>\S+ \S+)$`),
	// cargo test
	regexp.MustCompile(`^test (?P<name>.+?)(?: - should panic)? \.\.\. (?P<mark>ok|FAILED)$`),
	// TAP
	regexp.MustCompile(`^(?P<mark>not ok|ok) +\d+ +(?:- +)?(?P<name>.+?)(?: +# time=\S+)?$`),
	// 체크 표시를 쓰는 도구. 뒤에 걸린 시간이 붙을 수 있다. 표기 뒤가 두 칸인 줄은 gotestsum의 패키지 결과다.
	regexp.MustCompile(`^(?P<mark>[✕✗✘×✓✔]) (?P<name>\S.*?)(?:` + checkTime + `)?$`),
	// ✖는 제목 줄(node의 "✖ failing tests:")과 집계 줄(eslint의 "✖ 2 problems")에도 쓰여 걸린 시간이 있어야 한다.
	regexp.MustCompile(`^(?P<mark>✖) (?P<name>\S.*?)` + checkTime + `$`),
}

// passMarks는 resultForms의 mark 가운데 통과를 뜻하는 것이다. 나머지는 실패다.
var passMarks = []string{"PASS", "PASSED", "ok", "✓", "✔"}

// skipDirective는 TAP의 건너뜀·할 일 표시다. 붙은 줄은 "ok"여도 통과가 아니고 "not ok"여도 실패가 아니다.
var skipDirective = regexp.MustCompile(`(?i)(?:^|\s)#\s*(?:skip|todo)`)

// colorCode는 터미널 색상·굵기 제어열(SGR)이다. 화면을 옮기거나 지우는 다른 제어열은 넣지 않는다.
var colorCode = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

const (
	maxEvidence = 20
	// 근거 인용 길이의 합과 테스트 이름·로그 줄 길이의 합의 한도다. 응답은 32KiB까지 받지만 U+2028처럼 JSON에서
	// 두 배로 늘어나는 글자가 있어, 한도가 없으면 판정 20건으로 artifact 항목 한도 1MiB를 넘는다.
	maxEvidenceBytes = 10000
	maxTestRefBytes  = 2000
	// 이보다 짧은 이름은 무엇을 가리키는지 알기 어려워 테스트 근거로 쓰지 않는다.
	minTestNameBytes = 3
)

// Test는 test job의 결과다.
type Test struct{ Status, LogTail string }

// Evidence는 모델이 근거로 옮긴 파일의 줄 하나다.
type Evidence struct {
	Line  int    `json:"line"`
	Quote string `json:"quote"`
}

// TestRef는 모델이 근거로 옮긴 테스트 이름과 로그 한 줄이다.
type TestRef struct {
	Name    string `json:"name"`
	LogLine string `json:"log_line"`
}

// Claim은 검증 모델의 출력이다. DecodeClaim으로 읽는다.
type Claim struct {
	Evidence       []Evidence `json:"evidence"`
	Counterexample string     `json:"counterexample"`
	Test           *TestRef   `json:"test"`
	Claim          string     `json:"claim"`
}

// Verdict는 지적 하나의 판정이다.
type Verdict struct {
	ID             string      `json:"id"`
	Grade          Grade       `json:"grade"`
	Reason         GradeReason `json:"reason"`
	Evidence       []Evidence  `json:"evidence"`
	Counterexample string      `json:"counterexample"` // finding.Sanitize 뒤. 한도를 넘으면 빈 값
	Test           *TestRef    `json:"test"`
}

// Skip은 주장 없이 끝난 지적의 판정이다.
func Skip(id string, reason GradeReason) Verdict {
	return Verdict{ID: id, Grade: Unverified, Reason: reason, Evidence: []Evidence{}}
}

// DecodeClaim은 검증 모델의 출력을 엄격하게 읽는다. 모르는 필드, 빠진 필드, 뒤따르는 값,
// 모르는 claim은 오류다. test는 null일 수 있지만 있어야 한다.
func DecodeClaim(text string) (Claim, error) {
	var none Claim
	var raw struct {
		Evidence *[]struct {
			Line  *int    `json:"line"`
			Quote *string `json:"quote"`
		} `json:"evidence"`
		Counterexample *string         `json:"counterexample"`
		Test           json.RawMessage `json:"test"`
		Claim          *string         `json:"claim"`
	}
	if err := decodeStrict([]byte(strings.TrimSpace(text)), &raw); err != nil {
		return none, err
	}
	if raw.Evidence == nil || raw.Counterexample == nil || raw.Test == nil || raw.Claim == nil {
		return none, errors.New("빠진 필드가 있다")
	}
	c := Claim{Evidence: []Evidence{}, Counterexample: *raw.Counterexample, Claim: *raw.Claim}
	if !slices.Contains([]string{supports, contradicts, unclear}, c.Claim) {
		return none, errors.New("모르는 claim이다")
	}
	for _, e := range *raw.Evidence {
		if e.Line == nil || e.Quote == nil {
			return none, errors.New("evidence에 빠진 필드가 있다")
		}
		c.Evidence = append(c.Evidence, Evidence{Line: *e.Line, Quote: *e.Quote})
	}
	if string(raw.Test) != "null" {
		var ref struct {
			Name    *string `json:"name"`
			LogLine *string `json:"log_line"`
		}
		if err := decodeStrict(raw.Test, &ref); err != nil {
			return none, err
		}
		if ref.Name == nil || ref.LogLine == nil {
			return none, errors.New("test에 빠진 필드가 있다")
		}
		c.Test = &TestRef{Name: *ref.Name, LogLine: *ref.LogLine}
	}
	return c, nil
}

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSON 값 뒤에 내용이 더 있다")
	}
	return nil
}

// Judge는 주장 하나를 파일 내용과 테스트 결과에 대조해 등급을 정한다. lines는 지적한 파일의 줄이다.
// 주장 하나만 받으므로 여러 모델의 동의 수는 등급에 들어가지 않는다.
func Judge(f finding.Finding, lines []string, t Test, c Claim) Verdict {
	v := Verdict{ID: f.ID, Grade: Unverified, Evidence: withinLimit(c.Evidence)}
	if c.Test != nil && len(c.Test.Name)+len(c.Test.LogLine) <= maxTestRefBytes {
		v.Test = c.Test
	}
	// 무력화로 길어질 수 있어 그 뒤에 잰다.
	if s, _ := finding.Sanitize(c.Counterexample); len(s) <= MaxCounterexampleBytes {
		v.Counterexample = s
	}

	source := sourceHolds(f, lines, c.Evidence, v.Evidence)
	switch {
	case c.Claim != supports && c.Claim != contradicts:
		v.Reason = ReasonUnclear
	case !source:
		v.Reason = ReasonEvidenceMismatch
	case c.Claim == supports && testHolds(t, testFailed, v.Test):
		v.Grade = ConfirmedByTest
	case c.Claim == supports:
		v.Grade = ConfirmedBySource
	case testHolds(t, testPassed, v.Test):
		v.Grade = RefutedByTest
	default:
		v.Reason = ReasonSourceRefutation
	}
	return v
}

// withinLimit은 판정에 남길 근거다. 개수가 한도를 넘으면 모두 버리고, 인용 길이의 합이 한도를 넘게 되는 근거는
// 자르지 않고 그 근거만 버린다.
func withinLimit(evidence []Evidence) []Evidence {
	kept := []Evidence{}
	if len(evidence) > maxEvidence {
		return kept
	}
	size := 0
	for _, e := range evidence {
		if size+len(e.Quote) > maxEvidenceBytes {
			continue
		}
		size += len(e.Quote)
		kept = append(kept, e)
	}
	return kept
}

// sourceHolds는 근거의 모든 줄이 파일과 같고, 그 가운데 남긴 근거(kept) 한 줄 이상이 지적이 가리킨 곳인지 본다.
// 길이 때문에 버린 근거도 파일과 다르면 실패다.
func sourceHolds(f finding.Finding, lines []string, evidence, kept []Evidence) bool {
	for _, e := range evidence {
		if e.Line < 1 || e.Line > len(lines) {
			return false
		}
		quote := strings.TrimSpace(e.Quote)
		if quote == "" || quote != strings.TrimSpace(lines[e.Line-1]) {
			return false
		}
	}
	return slices.ContainsFunc(kept, func(e Evidence) bool {
		return (e.Line >= f.StartLine && e.Line <= f.EndLine) || slices.Contains(f.EvidenceLines, e.Line)
	})
}

// testHolds는 test job이 want 상태이고, 옮긴 로그 줄이 로그에 있으며, 그 줄이 이름 붙은 테스트의
// 같은 결과를 적은 줄인지 본다. 로그 줄과 이름은 색상 코드를 지우고 대조한다.
func testHolds(t Test, want string, ref *TestRef) bool {
	if ref == nil || t.Status != want {
		return false
	}
	line, name := strings.TrimSpace(stripColor(ref.LogLine)), stripColor(ref.Name)
	if len(name) < minTestNameBytes || lineOutcome(line, name) != want {
		return false
	}
	return slices.ContainsFunc(strings.Split(stripColor(t.LogTail), "\n"), func(l string) bool { return strings.TrimSpace(l) == line })
}

func stripColor(s string) string { return colorCode.ReplaceAllString(s, "") }

// lineOutcome은 로그 줄이 적은 name의 결과다. 줄이 resultForms의 형식이 아니거나 그 줄의 테스트 식별자
// 전체가 name과 다르면 빈 값이다.
func lineOutcome(line, name string) string {
	for _, form := range resultForms {
		m := form.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if id := m[form.SubexpIndex("name")]; id != name || skipDirective.MatchString(id) {
			return ""
		}
		if slices.Contains(passMarks, m[form.SubexpIndex("mark")]) {
			return testPassed
		}
		return testFailed
	}
	return ""
}
