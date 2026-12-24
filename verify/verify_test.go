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

// claim은 근거가 모두 맞는 주장이다. 반증에는 통과 줄을, 나머지에는 실패 줄을 붙인다.
func claim(kind string) Claim {
	c := Claim{
		Evidence: []Evidence{{Line: 4, Quote: "if err != nil {"}},
		Test:     &TestRef{Name: "TestParse", LogLine: "--- FAIL: TestParse (0.00s)"},
		Claim:    kind,
	}
	if kind == "contradicts" {
		c.Test = &TestRef{Name: "TestOther", LogLine: "--- PASS: TestOther (0.00s)"}
	}
	return c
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

// 옮긴 줄이 그 테스트의 결과를 적은 줄이고, 결과가 주장·test job 상태와 같아야 테스트 근거다.
func TestJudgeTestLineOutcome(t *testing.T) {
	const pass, fail, none = "pass", "fail", "none"
	for _, c := range []struct{ name, line, outcome string }{
		{"TestParse", "--- FAIL: TestParse (0.00s)", fail},
		{"TestParse", "--- PASS: TestParse (0.00s)", pass},
		{"tests/a.py::test_x", "FAILED tests/a.py::test_x - AssertionError", fail},
		{"tests/a.py::test_x", "tests/a.py::test_x PASSED   [ 50%]", pass},
		{"parse::empty", "test parse::empty ... FAILED", fail},
		{"parse::empty", "test parse::empty ... ok", pass},
		{"reads empty", "not ok 3 - reads empty", fail},
		{"reads empty", "ok 3 - reads empty", pass},
		{"reads empty", "✕ reads empty (5 ms)", fail},
		{"reads empty", "✓ reads empty (5 ms)", pass},
		// 결과가 없는 줄.
		{"TestParse", "=== RUN   TestParse", none},
		{"TestParse", "--- SKIP: TestParse (0.00s)", none},
		{"TestParse", "a_test.go:9: TestParse got 1", none},
		// 결과가 둘인 줄.
		{"TestParse", "TestParse: want PASS, got FAIL", none},
		// 테스트 이름에 든 낱말은 결과가 아니다.
		{"TestParse/FAIL", "=== RUN   TestParse/FAIL", none},
		{"TestParse/PASS", "=== RUN   TestParse/PASS", none},
		{"TestParse/PASS", "--- FAIL: TestParse/PASS (0.00s)", fail},
		{"FAIL", "--- FAIL: TestParse (0.00s)", none},
		{"TestFAILED", "=== RUN   TestFAILED", none},
		// 이름을 어떻게 잘라 대도 결과가 뒤집히지 않는다(#53).
		{"--- PASS: TestX", "--- PASS: TestX/FAIL (0.00s)", none},
		{"TestX", "--- PASS: TestX/FAIL (0.00s)", none},
		{"TestX/FAIL", "--- PASS: TestX/FAIL (0.00s)", pass},
		{"not", "not ok 3 - reads", none},
		{"not ok", "not ok 3 - reads", none},
		{"reads", "not ok 3 - reads", fail},
		{"TestX", "=== RUN   TestX/FAIL", none},
		{"FAILED tests/a.py::test_x[", "FAILED tests/a.py::test_x[PASSED]", none},
		{"tests/a.py::test_x", "FAILED tests/a.py::test_x[PASSED]", none},
		{"FAILED", "test parse::ok ... FAILED", none},
		{"✕ reads", "✕ reads ok (5 ms)", none},
		// 이름과 메시지에 다른 결과의 표기가 있어도 정해진 자리의 표기만 읽는다.
		{"tests/a.py::test_x[PASSED]", "FAILED tests/a.py::test_x[PASSED] - want PASSED [ok]", fail},
		{"tests/a.py::test_x[a FAILED]", "tests/a.py::test_x[a FAILED] PASSED [100%]", pass},
		{"tests/a.py::test_x", "[gw0] [ 50%] FAILED tests/a.py::test_x", fail},
		{"tests/a.py::test_x[x]", "PASSED tests/a.py::test_x[x] - y]", none},
		{"tests/a.py::test_x[x] - y]", "[gw1] [100%] PASSED tests/a.py::test_x[x] - y]", pass},
		{"tests/a.py::test_x[x]", "FAILED tests/a.py::test_x[x] - assert [1] == []", fail},
		{"parse::ok ... ok", "test parse::ok ... ok ... FAILED", fail},
		{"parse::empty", "test parse::empty - should panic ... ok", pass},
		{"prints not ok", "ok 3 - prints not ok # time=5ms", pass},
		{"prints ✓", "✖ prints ✓ (0.5ms)", fail},
		{"a.test.ts > reads FAIL", "✓ a.test.ts > reads FAIL 5ms", pass},
		// 표기가 정해진 자리에 없는 줄.
		{"TestX", "stdout --- PASS: TestX (0.00s)", none},
		{"TestX", "--- PASS: TestX (0.00s) FAIL", none},
		{"tests/a.py::test_x", "log tests/a.py::test_x PASSED", none},
		{"tests/a.py::test_x", "tests/a.py::test_x PASSED but FAIL", none},
		{"tests/a.py::test_x", "log PASSED tests/a.py::test_x", none},
		{"tests/a.py::test_x", "PASSED tests/a.py::test_x FAIL", none},
		{"tests/a.py::test_x", "log FAILED tests/a.py::test_x", none},
		{"tests/a.py::test_x", "FAILED tests/a.py::test_x PASSED", none},
		{"parse::empty", "log test parse::empty ... ok", none},
		{"parse::empty", "test parse::empty ... ok FAIL", none},
		{"reads", "log ok 3 - reads", none},
		{"reads", "log ✓ reads", none},
		// 메시지에 든 소문자 ok는 결과가 아니다(#54).
		{"TestX", "a_test.go:9: TestX: ok = false", none},
		// 테스트 하나의 결과가 아닌 줄.
		{"example.com/pkg", "ok  \texample.com/pkg\t0.10s", none},
		{"example.com/pkg", "FAIL\texample.com/pkg\t0.10s", none},
		// 건너뜀·할 일 표시가 붙은 줄.
		{"reads", "ok 3 - reads # SKIP no db", none},
		{"reads # SKIP no db", "ok 3 - reads # SKIP no db", none},
		{"reads # todo", "not ok 3 - reads # todo", none},
		{"# skip", "ok 3 # skip", none},
		{"reads # TODO", "✔ reads # TODO", none},
		{"reads #12", "ok 3 - reads #12", pass},
		{`reads \# todo`, `ok 3 - reads \# todo`, pass},
		// 체크 표시 형식의 제목·집계·패키지 줄은 테스트 하나의 결과가 아니다(#81).
		{"failing tests:", "✖ failing tests:", none},
		{"failing tests:", "✖ failing tests: (0.049292ms)", fail},
		{"2 problems (2 errors, 0 warnings)", "✖ 2 problems (2 errors, 0 warnings)", none},
		{"example", "✖  example (226ms)", none},
		{" example", "✖  example (226ms)", none},
		{"example", "✓  example (226ms)", none},
		{" example", "✓  example (226ms)", none},
		{"✖ reads empty", "✖ reads empty (5 ms)", none},
		{"reads empty", "log ✖ reads empty (5 ms)", none},
		// unittest(#81). 실패 요약의 줄은 -v 없이도 나온다.
		{"test_x (tests.test_a.A.test_x)", "test_x (tests.test_a.A.test_x) ... FAIL", fail},
		{"test_x (tests.test_a.A.test_x)", "test_x (tests.test_a.A.test_x) ... ok", pass},
		{"test_x (tests.test_a.A.test_x)", "FAIL: test_x (tests.test_a.A.test_x)", fail},
		{"test_x (test_a.A.test_x) [m] (i=1)", "  test_x (test_a.A.test_x) [m] (i=1) ... FAIL", fail},
		{"test_x (test_a.A.test_x) [m] (i=1)", "FAIL: test_x (test_a.A.test_x) [m] (i=1)", fail},
		{"test_x (test_a.A.test_x) (s='a ... ok')", "test_x (test_a.A.test_x) (s='a ... ok') ... FAIL", fail},
		{"test_x (test_a.A.test_x)", "FAIL: test_x (test_a.A.test_x) [m] (i=1)", none},
		{"test_x", "test_x (test_a.A.test_x) ... FAIL", none},
		{"test (test_a.A.test)", "test (test_a.A.test) ... ok", pass},
		{"test_x (test_a.A.test_x)", "test_x (test_a.A.test_x) ... ERROR", none},
		{"test_x (test_a.A.test_x)", "ERROR: test_x (test_a.A.test_x)", none},
		{"setUpClass (test_a.A)", "ERROR: setUpClass (test_a.A)", none},
		{"test_x (test_a.A.test_x)", "test_x (test_a.A.test_x) ... skipped 'no db ... ok'", none},
		{"test_x (test_a.A.test_x)", "test_x (test_a.A.test_x) ... expected failure", none},
		{"test_x (test_a.A.test_x)", "test_x (test_a.A.test_x) ... unexpected success", none},
		{"Reads empty input.", "Reads empty input. ... ok", none},
		{"test_x (test_a.A.test_x)", "log test_x (test_a.A.test_x) ... ok", none},
		{"test_x (test_a.A.test_x)", "test_x (test_a.A.test_x) ... ok FAIL", none},
		{"test_x (test_a.A.test_x)", "log FAIL: test_x (test_a.A.test_x)", none},
		{"test_x (test_a.A.test_x)", "FAIL: test_x (test_a.A.test_x) ok", none},
		// gotestsum(#81). 묶음마다 앞줄은 testname 형식, 뒷줄은 실패 요약이다.
		{"in.TestX/a_b", "PASS in.TestX/a_b (0.00s)", pass},
		{"TestX/PASS", "FAIL TestX/PASS (0.00s)", fail},
		{"in TestX/PASS", "=== FAIL: in TestX/PASS (0.00s)", fail},
		{". TestX", "=== FAIL: . TestX (0.00s)", fail},
		{"TestX", "FAIL in.TestX (0.00s)", none},
		{"TestX", "=== FAIL: in TestX (0.00s)", none},
		{"TestX", "SKIP TestX (0.00s)", none},
		{". TestX", "=== SKIP: . TestX (0.00s)", none},
		{"broken", "FAIL broken", none},
		{"broken", "=== FAIL: broken  (0.00s)", none},
		{"broken ", "=== FAIL: broken  (0.00s)", none},
		{"TestX", "FAIL TestX (-1.00s)", none},
		{". TestX", "=== FAIL: . TestX (unknown)", none},
		{"TestX", "PASS TestX (re-run 1) (0.00s)", none},
		{"TestX", "log PASS TestX (0.00s)", none},
		{"TestX", "PASS TestX (0.00s) FAIL", none},
		{". TestX", "log === FAIL: . TestX (0.00s)", none},
		{". TestX", "=== FAIL: . TestX (0.00s) PASS", none},
		// cargo-nextest(#81).
		{"demo tests::bad", "        FAIL [   0.015s] (3/6) demo tests::bad", fail},
		{"demo::it reads", "        PASS [   0.015s] ( 5/16) demo::it reads", pass},
		{"demo tests::good", "        PASS [   0.004s] demo tests::good", pass},
		{"tests::bad", "FAIL [   0.015s] (3/6) demo tests::bad", none},
		{"demo tests::bad", "TRY 1 FAIL [   0.015s] (───) demo tests::bad", none},
		{"demo tests::bad", "TRY 2 FAIL [   0.010s] (5/6) demo tests::bad", none},
		{"demo tests::bad", "FLAKY 2/2 [   0.010s] (6/6) demo tests::bad", none},
		{"demo tests::bad", "SIGABRT [   0.017s] (4/6) demo tests::bad", none},
		{"demo tests::bad", "SKIP [         ] (───) demo tests::bad", none},
		{"demo tests::bad", "log PASS [   0.015s] (3/6) demo tests::bad", none},
		{"demo tests::bad", "PASS [   0.015s] (3/6) demo tests::bad FAIL", none},
		{"demo", "PASS [   0.015s] (3/6) demo", none},
		{"demo tests::bad FAIL", "PASS [   0.015s] (3/6) demo tests::bad FAIL", none},
		// 형식에 넣지 않은 줄. 번호 없는 TAP 줄은 일반 문장과 구분되지 않는다.
		{"reads empty", "ok - reads empty", none},
		{"reads empty", "not ok - reads empty", none},
		// 짧은 이름.
		{"ab", "ok 3 - ab", none},
		{"abc", "ok 3 - abc", pass},
	} {
		t.Run(c.line+"/"+c.name, func(t *testing.T) {
			result := Test{LogTail: "앞 줄\n" + c.line + "\n"}
			ref := &TestRef{Name: c.name, LogLine: c.line}

			supported := claim("supports")
			supported.Test, result.Status = ref, "failed"
			want := ConfirmedBySource
			if c.outcome == fail {
				want = ConfirmedByTest
			}
			expect(t, Judge(target, lines, result, supported), want, "")

			refuted := claim("contradicts")
			refuted.Test, result.Status = ref, "passed"
			if c.outcome == pass {
				expect(t, Judge(target, lines, result, refuted), RefutedByTest, "")
			} else {
				expect(t, Judge(target, lines, result, refuted), Unverified, ReasonSourceRefutation)
			}
		})
	}
}

// 색상 코드는 지우고 대조한다(#81). 모델이 코드를 옮기든 빼든 같은 결과다.
func TestJudgeIgnoresLogColor(t *testing.T) {
	const pass, fail, none = "pass", "fail", "none"
	for name, c := range map[string]struct{ log, line, id, outcome string }{
		"node_fail":     {"\x1b[31m✖ reads bad \x1b[90m(0.41ms)\x1b[39m\x1b[39m", "✖ reads bad (0.41ms)", "reads bad", fail},
		"node_pass":     {"  \x1b[32m✔ reads ok \x1b[90m(0.05ms)\x1b[39m\x1b[39m", "✔ reads ok (0.05ms)", "reads ok", pass},
		"node_title":    {"\x1b[31m✖ failing tests:\x1b[39m", "✖ failing tests:", "failing tests:", none},
		"node_todo":     {"\x1b[31m✖ reads \x1b[90m(0.06ms)\x1b[39m # TODO\x1b[39m", "✖ reads (0.06ms) # TODO", "reads", none},
		"nextest":       {"\x1b[31;1m        FAIL\x1b[0m [   0.011s] (3/6) \x1b[35;1mdemo\x1b[0m \x1b[36mtests\x1b[0m\x1b[36m::\x1b[0m\x1b[34;1mbad\x1b[0m", "FAIL [   0.011s] (3/6) demo tests::bad", "demo tests::bad", fail},
		"unittest":      {"test_x (test_a.A.test_x) ... \x1b[32mok\x1b[0m", "test_x (test_a.A.test_x) ... ok", "test_x (test_a.A.test_x)", pass},
		"unittest_fail": {"\x1b[31mFAIL\x1b[0m\x1b[1;31m: test_x (test_a.A.test_x)\x1b[0m", "FAIL: test_x (test_a.A.test_x)", "test_x (test_a.A.test_x)", fail},
		"gotestsum":     {"=== \x1b[31mFAIL\x1b[0m: . TestX (0.00s)", "=== FAIL: . TestX (0.00s)", ". TestX", fail},
		"plain_log":     {"--- FAIL: TestX (0.00s)", "\x1b[31m--- FAIL: TestX\x1b[0m (0.00s)", "\x1b[1mTestX\x1b[0m", fail},
		// 색상을 지운 뒤의 글자는 로그와 같아야 한다.
		"other_text": {"\x1b[31m--- FAIL: TestY (0.00s)\x1b[0m", "--- FAIL: TestX (0.00s)", "TestX", none},
		// 이름 길이는 코드를 뺀 뒤에 잰다.
		"short_name": {"ok 3 - \x1b[1mab\x1b[0m", "ok 3 - \x1b[1mab\x1b[0m", "\x1b[1mab\x1b[0m", none},
		// 색상이 아닌 제어열은 지우지 않는다.
		"cursor": {"--- FAIL: \x1b[2KTestX (0.00s)", "--- FAIL: TestX (0.00s)", "TestX", none},
	} {
		t.Run(name, func(t *testing.T) {
			for _, line := range []string{c.line, c.log} {
				result := Test{LogTail: "앞 줄\n" + c.log + "\n"}
				supported, refuted := claim("supports"), claim("contradicts")
				supported.Test = &TestRef{Name: c.id, LogLine: line}
				refuted.Test = supported.Test

				want := ConfirmedBySource
				if c.outcome == fail {
					want = ConfirmedByTest
				}
				result.Status = "failed"
				expect(t, Judge(target, lines, result, supported), want, "")

				result.Status = "passed"
				if c.outcome == pass {
					expect(t, Judge(target, lines, result, refuted), RefutedByTest, "")
				} else {
					expect(t, Judge(target, lines, result, refuted), Unverified, ReasonSourceRefutation)
				}
			}
		})
	}
}

// 무력화로 길어진 뒤의 길이를 잰다. 넘으면 자르지 않고 버린다.
func TestJudgeCounterexampleLimit(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"limit":   {strings.Repeat("<", 500), strings.Repeat("&lt;", 500)},
		"over":    {strings.Repeat("a", 2001), ""},
		"escaped": {strings.Repeat("<", 501), ""},
	} {
		t.Run(name, func(t *testing.T) {
			in := claim("contradicts")
			in.Test, in.Counterexample = nil, c.in
			v := judge("passed", in)
			expect(t, v, Unverified, ReasonSourceRefutation)
			if v.Counterexample != c.want {
				t.Errorf("반례 %d바이트를 남김, want %d", len(v.Counterexample), len(c.want))
			}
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

// 인용 길이의 합이 10000바이트를 넘게 되는 근거만 버린다. 버린 근거는 지적을 뒷받침하지 못하지만, 파일과 다르면 전체가 실패다.
func TestJudgeQuoteLimit(t *testing.T) {
	fit, over := strings.Repeat("a", 10000), strings.Repeat("b", 10001)
	file := []string{"package a", fit, "func F() {", over, "return"}
	quote := func(n int) Evidence { return Evidence{Line: n, Quote: file[n-1]} }
	short, wrong := quote(5), Evidence{Line: 4, Quote: over + "b"}
	for name, c := range map[string]struct {
		in, kept []Evidence
		line     int // 지적이 가리킨 줄
		grade    Grade
		reason   GradeReason
	}{
		"limit":           {[]Evidence{quote(2)}, []Evidence{quote(2)}, 2, ConfirmedBySource, ""},
		"over":            {[]Evidence{quote(4)}, nil, 4, Unverified, ReasonEvidenceMismatch},
		"over_then_short": {[]Evidence{quote(4), short}, []Evidence{short}, 5, ConfirmedBySource, ""},
		"over_touches":    {[]Evidence{quote(4), short}, []Evidence{short}, 4, Unverified, ReasonEvidenceMismatch},
		"over_wrong":      {[]Evidence{wrong, short}, []Evidence{short}, 5, Unverified, ReasonEvidenceMismatch},
		"sum":             {[]Evidence{short, quote(2)}, []Evidence{short}, 5, ConfirmedBySource, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := finding.Finding{ID: target.ID, StartLine: c.line, EndLine: c.line}
			v := Judge(f, file, Test{}, Claim{Evidence: c.in, Claim: "supports"})
			expect(t, v, c.grade, c.reason)
			if !slices.Equal(v.Evidence, c.kept) {
				t.Errorf("근거 %d개를 남김, want %d", len(v.Evidence), len(c.kept))
			}
		})
	}
}

// 이름과 로그 줄의 합이 2000바이트를 넘으면 테스트 근거를 버린다. 확인은 소스 등급으로, 반증은 질문으로 내려간다.
func TestJudgeTestRefLimit(t *testing.T) {
	const frame = len("--- FAIL:  (0.00s)")
	for _, c := range []struct {
		name  string
		bytes int
		kept  bool
	}{{"limit", 2000, true}, {"over", 2002, false}} {
		t.Run(c.name, func(t *testing.T) {
			name := strings.Repeat("T", (c.bytes-frame)/2)
			fail, pass := "--- FAIL: "+name+" (0.00s)", "--- PASS: "+name+" (0.00s)"
			if len(name)+len(fail) != c.bytes {
				t.Fatalf("입력이 %d바이트다", len(name)+len(fail))
			}
			supported, refuted := claim("supports"), claim("contradicts")
			supported.Test = &TestRef{Name: name, LogLine: fail}
			refuted.Test = &TestRef{Name: name, LogLine: pass}
			up := Judge(target, lines, Test{Status: "failed", LogTail: fail}, supported)
			down := Judge(target, lines, Test{Status: "passed", LogTail: pass}, refuted)
			if c.kept {
				expect(t, up, ConfirmedByTest, "")
				expect(t, down, RefutedByTest, "")
			} else {
				expect(t, up, ConfirmedBySource, "")
				expect(t, down, Unverified, ReasonSourceRefutation)
			}
			if (up.Test != nil) != c.kept || (down.Test != nil) != c.kept {
				t.Errorf("테스트 근거를 남김 = %t, %t, want %t", up.Test != nil, down.Test != nil, c.kept)
			}
		})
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
