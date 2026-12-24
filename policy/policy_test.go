package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/finding"
)

const (
	noSeverityRules = "version: 1\nrules: []\n"
	goodReview      = "version: 1\nquestion:\n  confidence_below: 0.7\nduplicate:\n  similarity_at_least: 0.6\n" + goodFinder + goodVerifier + goodPublish + goodRerun
	goodPublish     = "publish:\n  audience: author\n"
	goodRerun       = "rerun:\n  max_runs_per_pr: 1\n"
	goodVerifier    = "verifier:\n  max_findings: 2\n  max_file_bytes: 10\n  max_output_tokens: 5\n  timeout_seconds: 900\n"
	goodFinder      = "finder:\n  max_input_bytes: 1000\n  max_output_tokens: 100\n  timeout_seconds: 900\n"
)

func rulesDir(t *testing.T, severity, review string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{severityFile: severity, reviewFile: review} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func load(t *testing.T, severity, review string) Rules {
	t.Helper()
	r, err := Load(rulesDir(t, severity, review))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLoadRejects(t *testing.T) {
	rule := func(body string) string { return "version: 1\nrules:\n  - " + body + "\n" }
	question := func(v string) string { return "version: 1\nquestion:\n  confidence_below: " + v + "\n" }
	review := func(v string) string { return question(v) + "duplicate:\n  similarity_at_least: 0.6\n" }
	duplicate := func(v string) string { return question("0.7") + "duplicate:\n  similarity_at_least: " + v + "\n" }
	finder := func(input, output, timeout string) string {
		return question("0.7") + "duplicate:\n  similarity_at_least: 0.6\nfinder:\n  max_input_bytes: " + input +
			"\n  max_output_tokens: " + output + "\n  timeout_seconds: " + timeout + "\n"
	}
	verifier := func(findings, size, output, timeout string) string {
		return review("0.7") + goodFinder + "verifier:\n  max_findings: " + findings + "\n  max_file_bytes: " + size +
			"\n  max_output_tokens: " + output + "\n  timeout_seconds: " + timeout + "\n"
	}
	published := review("0.7") + goodFinder + goodVerifier
	cases := []struct {
		name, severity, review, want string
	}{
		{"severity_unknown_key", noSeverityRules + "extra: 1\n", goodReview, "3번째 줄: 모르는 키"},
		{"severity_unknown_rule_key", rule(`{paths: ["a"], max: low, mix: low}`), goodReview, "3번째 줄: 모르는 키"},
		{"severity_duplicate_key", noSeverityRules + "version: 1\n", goodReview, "3번째 줄: 같은 키"},
		{"severity_two_documents", noSeverityRules + "---\n" + noSeverityRules, goodReview, severityFile},
		{"severity_empty_file", "", goodReview, severityFile},
		{"severity_type", "version: 1\nrules: 3\n", goodReview, severityFile},
		{"severity_no_version", "rules: []\n", goodReview, "version"},
		{"severity_version_2", "version: 2\nrules: []\n", goodReview, "version"},
		{"severity_no_rules", "version: 1\n", goodReview, "rules가 없다"},
		{"severity_null_rules", "version: 1\nrules:\n", goodReview, "rules가 없다"},
		{"unknown_max", rule(`{paths: ["a"], max: blocker}`), goodReview, "모르는 심각도"},
		{"unknown_min", rule(`{paths: ["a"], min: Low}`), goodReview, "모르는 심각도"},
		{"empty_max", rule(`{paths: ["a"], max: ""}`), goodReview, "모르는 심각도"},
		{"min_above_max", rule(`{paths: ["a"], max: low, min: high}`), goodReview, "min이 max보다"},
		{"no_bound", rule(`{paths: ["a"]}`), goodReview, "max와 min"},
		{"empty_paths", rule(`{paths: [], max: low}`), goodReview, "paths"},
		{"no_paths", rule(`{max: low}`), goodReview, "paths"},
		{"glob_open_bracket", rule(`{paths: ["a["], max: low}`), goodReview, "glob"},
		{"glob_trailing_escape", rule(`{paths: ['ok/a\'], max: low}`), goodReview, "glob"},
		{"review_unknown_key", noSeverityRules, goodReview + "extra: 1\n", "모르는 키"},
		{"review_duplicate_key", noSeverityRules, goodReview + "version: 1\n", "같은 키"},
		{"review_two_documents", noSeverityRules, goodReview + "---\n" + goodReview, reviewFile},
		{"review_no_version", noSeverityRules, "question:\n  confidence_below: 0.7\n", "version"},
		{"review_version_2", noSeverityRules, "version: 2\nquestion:\n  confidence_below: 0.7\n", "version"},
		{"review_no_question", noSeverityRules, "version: 1\n", "confidence_below"},
		{"review_no_threshold", noSeverityRules, "version: 1\nquestion: {}\n", "confidence_below"},
		{"threshold_negative", noSeverityRules, review("-0.1"), "0~1"},
		{"threshold_above_one", noSeverityRules, review("1.1"), "0~1"},
		{"threshold_nan", noSeverityRules, review(".nan"), "0~1"},
		{"threshold_type", noSeverityRules, review("high"), reviewFile},
		{"empty_glob", rule(`{paths: [""], max: low}`), goodReview, "빈 패턴"},
		{"multiline_value", `version: "a\nb"` + "\n", goodReview, "1번째 줄: 값의 형식"},
		{"review_no_duplicate", noSeverityRules, question("0.7"), "similarity_at_least"},
		{"review_no_similarity", noSeverityRules, question("0.7") + "duplicate: {}\n", "similarity_at_least"},
		{"similarity_zero", noSeverityRules, duplicate("0"), "1 이하"},
		{"similarity_negative", noSeverityRules, duplicate("-0.1"), "1 이하"},
		{"similarity_above_one", noSeverityRules, duplicate("1.1"), "1 이하"},
		{"similarity_nan", noSeverityRules, duplicate(".nan"), "1 이하"},
		{"review_no_finder", noSeverityRules, review("0.7"), "모두 있어야"},
		{"finder_missing_key", noSeverityRules, review("0.7") + "finder: {max_input_bytes: 1, max_output_tokens: 1}\n", "모두 있어야"},
		{"finder_zero_input", noSeverityRules, finder("0", "1", "1"), "1 이상"},
		{"finder_zero_output", noSeverityRules, finder("1", "0", "1"), "1 이상"},
		{"finder_zero_timeout", noSeverityRules, finder("1", "1", "0"), "1 이상"},
		{"finder_long_timeout", noSeverityRules, finder("1", "1", "901"), "900 이하"},
		{"review_no_verifier", noSeverityRules, review("0.7") + goodFinder, "verifier의"},
		{"verifier_missing_key", noSeverityRules, review("0.7") + goodFinder + "verifier: {max_findings: 1, max_file_bytes: 1, max_output_tokens: 1}\n", "모두 있어야"},
		{"verifier_zero_findings", noSeverityRules, verifier("0", "1", "1", "1"), "1 이상"},
		{"verifier_many_findings", noSeverityRules, verifier("24", "1", "1", "1"), "max_findings는 23 이하"},
		{"verifier_zero_bytes", noSeverityRules, verifier("1", "0", "1", "1"), "1 이상"},
		{"verifier_zero_output", noSeverityRules, verifier("1", "1", "0", "1"), "1 이상"},
		{"verifier_zero_timeout", noSeverityRules, verifier("1", "1", "1", "0"), "1 이상"},
		{"verifier_long_timeout", noSeverityRules, verifier("1", "1", "1", "901"), "900 이하"},
		{"review_no_publish", noSeverityRules, published + goodRerun, "publish.audience가 없다"},
		{"publish_no_audience", noSeverityRules, published + "publish: {}\n" + goodRerun, "publish.audience가 없다"},
		{"audience_unknown", noSeverityRules, published + "publish: {audience: reviewer}\n" + goodRerun, "author나 everyone"},
		{"audience_empty", noSeverityRules, published + "publish: {audience: \"\"}\n" + goodRerun, "author나 everyone"},
		{"review_no_rerun", noSeverityRules, published + goodPublish, "max_runs_per_pr이 없다"},
		{"rerun_no_limit", noSeverityRules, published + goodPublish + "rerun: {}\n", "max_runs_per_pr이 없다"},
		{"rerun_zero", noSeverityRules, published + goodPublish + "rerun: {max_runs_per_pr: 0}\n", "1 이상"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(rulesDir(t, c.severity, c.review))
			if err == nil {
				t.Fatal("오류여야 한다")
			}
			var pathErr *fs.PathError
			if errors.As(err, &pathErr) || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
				t.Errorf("err = %q, want %q를 담은 한 줄", err, c.want)
			}
		})
	}
}

// max_findings는 상한과 같은 값까지 받는다(#82). 하나 더 큰 값은 TestLoadRejects가 본다.
func TestLoadAcceptsMaxVerifierFindings(t *testing.T) {
	r := load(t, noSeverityRules, strings.Replace(goodReview, "max_findings: 2\n", "max_findings: 23\n", 1))
	if got := r.Verifier().MaxFindings; got != 23 {
		t.Errorf("max_findings = %d", got)
	}
}

// 규칙 파일도 PR 작성자가 쓸 수 있다. 문구 전체를 비교해 키와 값이 나오지 않는지 본다.
func TestLoadParseErrorHidesInput(t *testing.T) {
	const key, value = `"\eSECRETKEY": 1`, `version: "\eSECRETVALUE"`
	for _, c := range []struct{ name, severity, review, want string }{
		{"severity_key", key, goodReview, "severity.yaml: 1번째 줄: 모르는 키가 있다"},
		{"severity_value", value, goodReview, "severity.yaml: 1번째 줄: 값의 형식이 맞지 않는다"},
		{"review_key", noSeverityRules, key, "review.yaml: 1번째 줄: 모르는 키가 있다"},
		{"review_value", noSeverityRules, value, "review.yaml: 1번째 줄: 값의 형식이 맞지 않는다"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Load(rulesDir(t, c.severity, c.review)); err == nil || err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
}

// 해석을 지난 값도 PR 작성자가 쓴 것이다. 값 검사의 오류는 위치와 종류만 적는다.
func TestLoadValueErrorHidesInput(t *testing.T) {
	const secret = `\eghp_FAKESECRETVALUE`
	for _, c := range []struct{ name, rule, want string }{
		{"glob", `{paths: ["a", "` + secret + `["], max: low}`, "severity.yaml: rules[0]: paths[1]: glob: syntax error in pattern"},
		{"glob_empty_segment", `{paths: ["` + secret + `//a"], max: low}`, "severity.yaml: rules[0]: paths[0]: glob: 빈 조각"},
		{"max", `{paths: ["a"], max: "` + secret + `"}`, "severity.yaml: rules[0]: max: 모르는 심각도"},
		{"min", `{paths: ["a"], max: low, min: "` + secret + `"}`, "severity.yaml: rules[0]: min: 모르는 심각도"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Load(rulesDir(t, "version: 1\nrules:\n  - "+c.rule+"\n", goodReview)); err == nil || err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
	t.Run("audience", func(t *testing.T) {
		review := strings.Replace(goodReview, "audience: author", `audience: "`+secret+`"`, 1)
		const want = "review.yaml: publish.audience는 author나 everyone여야 한다"
		if _, err := Load(rulesDir(t, noSeverityRules, review)); err == nil || err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
	})
}

func TestLoadMissingFile(t *testing.T) {
	for _, name := range []string{severityFile, reviewFile} {
		dir := rulesDir(t, noSeverityRules, goodReview)
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		_, err := Load(dir)
		var pathErr *fs.PathError
		if !errors.As(err, &pathErr) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestLoadVersion(t *testing.T) {
	sum := sha256.Sum256([]byte(noSeverityRules + "\x00" + goodReview))
	if got, want := load(t, noSeverityRules, goodReview).Version(), hex.EncodeToString(sum[:])[:12]; got != want {
		t.Errorf("version = %q, want %q", got, want)
	}
}

// TestShippedRules는 저장소에 든 규칙이 읽히고 적힌 대로 동작하는지 본다.
func TestShippedRules(t *testing.T) {
	r, err := Load("../rules")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]finding.Severity{
		"a_test.go":           finding.SeverityMedium,
		"pkg/a_test.go":       finding.SeverityMedium,
		"pkg/testdata/in.txt": finding.SeverityMedium,
		"docs/design/a.txt":   finding.SeverityLow,
		"README.md":           finding.SeverityLow,
		"pkg/a.go":            finding.SeverityCritical,
	} {
		if got := r.Severity(path, finding.SeverityCritical); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if r.Form(0.7) != Statement || r.Form(0.69) != Question {
		t.Error("문턱은 0.7이어야 한다")
	}
	if got, want := r.Finder(), (Finder{MaxInputBytes: 524288, MaxOutputTokens: 16000, TimeoutSeconds: 300}); got != want {
		t.Errorf("finder = %+v, want %+v", got, want)
	}
	if r.Audience() != AudienceAuthor || r.MaxRunsPerPR() != 5 {
		t.Errorf("audience = %q, max_runs_per_pr = %d", r.Audience(), r.MaxRunsPerPR())
	}
	want := Verifier{MaxFindings: 20, MaxFileBytes: 262144, MaxOutputTokens: 4000, TimeoutSeconds: 480}
	if got := r.Verifier(); got != want {
		t.Errorf("verifier = %+v, want %+v", got, want)
	}
}
