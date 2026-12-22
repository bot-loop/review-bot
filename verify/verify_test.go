package verify

import (
	"slices"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/finding"
)

var (
	lines  = []string{"package a", "", "func F() {", "\tif err != nil {", "\t\treturn", "\t}", "}"}
	target = finding.Finding{ID: "id1", StartLine: 4, EndLine: 5, EvidenceLines: []int{3}, Confidence: 1}
)

const logTail = "=== RUN TestParse\n    --- FAIL: TestParse (0.00s)\n--- PASS: TestOther (0.00s)\n"

func claim(kind string) Claim {
	return Claim{
		Evidence: []Evidence{{Line: 4, Quote: "if err != nil {"}},
		Test:     &TestRef{Name: "TestParse", LogLine: "--- FAIL: TestParse (0.00s)"},
		Claim:    kind,
	}
}

func judge(status string, c Claim) Verdict {
	return Judge(target, lines, Test{Status: status, LogTail: logTail}, c)
}

func expect(t *testing.T, v Verdict, grade Grade, reason GradeReason) {
	t.Helper()
	if v.ID != target.ID || v.Grade != grade || v.Reason != reason {
		t.Errorf("verdict = %q %q %q, want %q %q", v.ID, v.Grade, v.Reason, grade, reason)
	}
}

func TestJudgeGrades(t *testing.T) {
	expect(t, judge("failed", claim("supports")), ConfirmedByTest, "")
	expect(t, judge("passed", claim("contradicts")), RefutedByTest, "")
	c := claim("supports")
	c.Test = nil
	expect(t, judge("failed", c), ConfirmedBySource, "")
	expect(t, judge("failed", claim("unclear")), Unverified, ReasonUnclear)
}

func TestJudgeNeedsTestResult(t *testing.T) {
	for _, status := range []string{"not_run", "missing", "invalid", "passed", ""} {
		t.Run(status, func(t *testing.T) {
			expect(t, judge(status, claim("supports")), ConfirmedBySource, "")
		})
	}
}

func TestJudgeRejectsUnseenLogLine(t *testing.T) {
	for name, ref := range map[string]TestRef{
		"unseen":     {Name: "TestParse", LogLine: "--- FAIL: TestParse (9.99s)"},
		"partial":    {Name: "TestParse", LogLine: "FAIL: TestParse"},
		"empty":      {Name: "TestParse", LogLine: "  "},
		"short_name": {Name: "Te", LogLine: "--- FAIL: TestParse (0.00s)"},
		"other_name": {Name: "TestOther", LogLine: "--- FAIL: TestParse (0.00s)"},
	} {
		t.Run(name, func(t *testing.T) {
			c := claim("supports")
			c.Test = &ref
			expect(t, judge("failed", c), ConfirmedBySource, "")
		})
	}
}

func TestJudgeRefutationNeedsPassedTest(t *testing.T) {
	for _, status := range []string{"failed", "not_run", "missing", "invalid"} {
		t.Run(status, func(t *testing.T) {
			expect(t, judge(status, claim("contradicts")), Unverified, ReasonSourceRefutation)
		})
	}
}

func TestJudgeSourceRefutationIsUnverified(t *testing.T) {
	c := claim("contradicts")
	c.Test, c.Counterexample = nil, "<b>err는 늘 nil"
	v := judge("passed", c)
	expect(t, v, Unverified, ReasonSourceRefutation)
	if v.Counterexample != "&lt;b>err는 늘 nil" {
		t.Errorf("counterexample = %q", v.Counterexample)
	}
}

func TestJudgeRejectsWrongQuote(t *testing.T) {
	good := Evidence{Line: 4, Quote: "if err != nil {"}
	for name, bad := range map[string]Evidence{
		"text":  {Line: 5, Quote: "return err"},
		"line":  {Line: 5, Quote: "if err != nil {"},
		"blank": {Line: 2, Quote: ""},
		"zero":  {Line: 0, Quote: "package a"},
		"past":  {Line: 8, Quote: "}"},
	} {
		t.Run(name, func(t *testing.T) {
			// 맞는 근거가 함께 있어도 하나가 틀리면 전체 실패다.
			c := claim("supports")
			c.Evidence = []Evidence{good, bad}
			expect(t, judge("failed", c), Unverified, ReasonEvidenceMismatch)
		})
	}
}

func TestJudgeEvidenceMustTouchFinding(t *testing.T) {
	c := claim("supports")
	c.Evidence = []Evidence{{Line: 1, Quote: "package a"}}
	expect(t, judge("failed", c), Unverified, ReasonEvidenceMismatch)
	// 지적의 evidence_lines도 지적이 가리킨 곳이다.
	c.Evidence = []Evidence{{Line: 3, Quote: "func F() {"}}
	expect(t, judge("failed", c), ConfirmedByTest, "")
}

func TestJudgeAgreementAloneIsUnverified(t *testing.T) {
	c := claim("supports")
	c.Evidence = nil
	expect(t, judge("failed", c), Unverified, ReasonEvidenceMismatch)
}

func TestJudgeEvidenceLimit(t *testing.T) {
	c := claim("supports")
	c.Evidence = slices.Repeat(c.Evidence, 20)
	expect(t, judge("failed", c), ConfirmedByTest, "")
	c.Evidence = append(c.Evidence, c.Evidence[0])
	v := judge("failed", c)
	expect(t, v, Unverified, ReasonEvidenceMismatch)
	if len(v.Evidence) != 0 {
		t.Errorf("evidence %d개를 남김", len(v.Evidence))
	}
}

const okClaim = `{"evidence":[{"line":4,"quote":"q"}],"counterexample":"","test":{"name":"T","log_line":"l"},"claim":"supports"}`

func TestJudgeDecodeClaim(t *testing.T) {
	c, err := DecodeClaim("\n " + okClaim + " \n")
	if err != nil || len(c.Evidence) != 1 || c.Test == nil || c.Test.Name != "T" || c.Claim != "supports" {
		t.Fatalf("claim = %+v err = %v", c, err)
	}
	if c, err = DecodeClaim(strings.Replace(okClaim, `{"name":"T","log_line":"l"}`, "null", 1)); err != nil || c.Test != nil {
		t.Errorf("claim = %+v err = %v", c, err)
	}
	for name, text := range map[string]string{
		"fence":          "```json\n" + okClaim + "\n```",
		"trailing":       okClaim + "{}",
		"unknown_field":  strings.Replace(okClaim, "{", `{"grade":"confirmed_by_test",`, 1),
		"unknown_claim":  strings.Replace(okClaim, `"supports"`, `"verified"`, 1),
		"no_evidence":    strings.Replace(okClaim, `"evidence":[{"line":4,"quote":"q"}],`, "", 1),
		"null_evidence":  strings.Replace(okClaim, `[{"line":4,"quote":"q"}]`, "null", 1),
		"no_quote":       strings.Replace(okClaim, `,"quote":"q"`, "", 1),
		"no_counter":     strings.Replace(okClaim, `"counterexample":"",`, "", 1),
		"no_test":        strings.Replace(okClaim, `"test":{"name":"T","log_line":"l"},`, "", 1),
		"no_log_line":    strings.Replace(okClaim, `,"log_line":"l"`, "", 1),
		"test_unknown":   strings.Replace(okClaim, `"name":"T"`, `"name":"T","status":"passed"`, 1),
		"no_claim":       strings.Replace(okClaim, `,"claim":"supports"`, "", 1),
		"not_an_object":  "[]",
		"empty_response": "",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeClaim(text); err == nil {
				t.Errorf("받아들임: %s", text)
			}
		})
	}
}
