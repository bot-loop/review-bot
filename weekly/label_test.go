package weekly

import (
	"errors"
	"strings"
	"testing"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
)

func TestLabelsAccept(t *testing.T) {
	file, err := DecodeLabels([]byte(fixture(t, "2026-W50.yaml")), testWeek, testRecord(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []Label{
		{"example/repo", 7, "0123456789012345", record.TruePositive, "", "reviewer-login"},
		{"example/repo", 7, "miss-0123456789abcdef", record.Missed, finding.SeverityHigh, "reviewer-login"},
		{"example/repo", 8, "1234567890123456", "", "", ""},
	}
	if len(file.Labels) != len(want) {
		t.Fatalf("labels = %+v", file.Labels)
	}
	for i := range want {
		if file.Labels[i] != want[i] {
			t.Errorf("labels[%d] = %+v, want %+v", i, file.Labels[i], want[i])
		}
	}
	if file.Sample != (policy.Sample{Seed: 1, Percent: 30, MinPerRule: 5}) || file.Week != testWeek {
		t.Errorf("file = %+v", file)
	}
}

func TestLabelsRejects(t *testing.T) {
	rec, good := testRecord(t), fixture(t, "2026-W50.yaml")
	const (
		first     = "finding: \"0123456789012345\"\n    label: true_positive\n    by: reviewer-login\n"
		candidate = "label: missed\n    severity: high\n"
		pending   = "label: null\n    by: \"\"\n"
	)
	for _, c := range []struct{ name, old, new, want string }{
		{"unknown_finding", `"0123456789012345"`, `"ffffffffffffffff"`, "labels[0]: 기록에 없는 지적"},
		// 지적 id는 있어도 다른 PR의 것이면 없는 것이다.
		{"finding_of_other_pr", `"1234567890123456"`, `"0123456789012345"`, "labels[2]: 기록에 없는 지적"},
		{"unknown_pr", "example/repo#8", "example/repo#99", "기록에 없는 PR"},
		{"unknown_label", "true_positive", "maybe", "여섯 라벨"},
		{"empty_label", "label: true_positive", `label: ""`, "여섯 라벨"},
		{"missed_on_finding", first, "finding: \"0123456789012345\"\n    label: missed\n    severity: low\n    by: reviewer-login\n", "지적에는 missed"},
		{"true_positive_on_candidate", candidate, "label: true_positive\n", "놓침 후보에는"},
		{"by_bot", "by: reviewer-login", `by: "dependabot[bot]"`, "GitHub 계정"},
		{"by_not_account", "by: reviewer-login", `by: "a b"`, "GitHub 계정"},
		{"no_author", first, "finding: \"0123456789012345\"\n    label: true_positive\n", "by가 없다"},
		{"author_without_label", pending, "label: null\n    by: reviewer-login\n", "by가 있다"},
		{"duplicate", "  # style low", "  - {pr: example/repo#7, finding: \"0123456789012345\", label: null}\n  # style low", "라벨이 둘"},
		{"missed_without_severity", candidate, "label: missed\n", "severity(critical"},
		{"missed_bad_severity", candidate, "label: missed\n    severity: huge\n", "severity(critical"},
		{"severity_on_finding", first, first + "    severity: high\n", "missed에만"},
		{"severity_before_label", pending, "label: null\n    severity: low\n", "missed에만"},
		{"week", "week: 2026-W50", "week: 2026-W51", "week"},
		{"version", "version: 1", "version: 2", "version"},
		{"unknown_key", "version: 1", "version: 1\nextra: 1", "2번째 줄: 모르는 키"},
		{"unknown_entry_key", "label: true_positive", "labl: true_positive", "8번째 줄: 모르는 키"},
		{"no_sample", "sample: {seed: 1, percent: 30, min_per_rule: 5}\n", "", "sample"},
		{"null_entry", "  # style low", "  - null\n  # style low", "빈 항목"},
		{"second_document", pending, pending + "---\nversion: 1\n", "문서가 둘 이상"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeLabels([]byte(replaceOnce(t, good, c.old, c.new)), testWeek, rec)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, %q를 담아야 한다", err, c.want)
			} else if strings.Contains(err.Error(), "\n") {
				t.Errorf("오류가 여러 줄이다: %q", err)
			}
		})
	}
	t.Run("no_labels", func(t *testing.T) {
		body := good[:strings.Index(good, "labels:")]
		if _, err := DecodeLabels([]byte(body), testWeek, rec); err == nil || !strings.Contains(err.Error(), "labels") {
			t.Errorf("err = %v", err)
		}
	})
}

// 라이브러리의 해석 오류는 입력의 키와 값을 인용한다. 문구 전체를 비교해 줄 번호와 종류만 남는지 본다.
func TestLabelsParseErrorHidesInput(t *testing.T) {
	rec, good := testRecord(t), fixture(t, "2026-W50.yaml")
	for _, c := range []struct{ name, in, want string }{
		{"key", `"\eSECRETKEY": 1`, "1번째 줄: 모르는 키가 있다"},
		{"value", `version: "\eSECRETVALUE"`, "1번째 줄: 값의 형식이 맞지 않는다"},
		{"entry_value", "version: 1\nlabels: \"\\eSECRET\"\n", "2번째 줄: 값의 형식이 맞지 않는다"},
		{"several", "version: SECRET\n\"\\eSECRET\": 1\n", "1번째 줄: 값의 형식이 맞지 않는다; 2번째 줄: 모르는 키가 있다"},
		{"duplicate_key", "\"\\eSECRET\": 1\n\"\\eSECRET\": 2\n", "2번째 줄: 같은 키가 둘이다"},
		{"tagged_value", "version: !!int SECRET\n", "값의 형식이 맞지 않는다"},
		{"alias", "version: 1\nweek: *SECRET\n", "2번째 줄: 앵커나 별칭이 잘못됐다"},
		{"raw_control", "week: \x1bSECRET\n", "쓸 수 없는 문자가 있다"},
		{"scanner", "week: \"SECRET\n", "2번째 줄: YAML 문법이 맞지 않는다"},
		{"parser", "labels: [SECRET\nweek: x\n", "2번째 줄: YAML 문법이 맞지 않는다"},
		{"merge", "<<: SECRET\n", "1번째 줄: YAML을 해석할 수 없다"},
		{"empty", "# SECRET\n", "문서가 없다"},
		{"second_document", good + "---\nSECRET\n", "문서가 둘 이상이다"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeLabels([]byte(c.in), testWeek, rec)
			if err == nil || err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
	// 라이브러리의 오류 형식이 바뀌어도 원문을 옮기지 않는다.
	if err := loadError(errors.New("\x1bSECRET")); err.Error() != "YAML을 해석할 수 없다" {
		t.Errorf("err = %q", err)
	}
}
