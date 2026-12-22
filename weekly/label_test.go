package weekly

import (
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
		{"unknown_key", "version: 1", "version: 1\nextra: 1", "extra"},
		{"unknown_entry_key", "label: true_positive", "labl: true_positive", "labl"},
		{"no_sample", "sample: {seed: 1, percent: 30, min_per_rule: 5}\n", "", "sample"},
		{"null_entry", "  # style low", "  - null\n  # style low", "빈 항목"},
		{"second_document", pending, pending + "---\nversion: 1\n", "document"},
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
