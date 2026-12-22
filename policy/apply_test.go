package policy

import (
	"testing"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/verify"
)

const boundRules = `version: 1
rules:
  - paths: ["capped/**"]
    max: medium
  - paths: ["floored/**"]
    min: medium
  - paths: ["both/**", "also/**"]
    max: high
    min: medium
`

func TestSeverityBounds(t *testing.T) {
	r := load(t, boundRules, goodReview)
	cases := []struct {
		name, path string
		raw, want  finding.Severity
	}{
		{"max_above", "capped/a", finding.SeverityHigh, finding.SeverityMedium},
		{"max_equal", "capped/a", finding.SeverityMedium, finding.SeverityMedium},
		{"max_below", "capped/a", finding.SeverityLow, finding.SeverityLow},
		{"min_below", "floored/a", finding.SeverityLow, finding.SeverityMedium},
		{"min_equal", "floored/a", finding.SeverityMedium, finding.SeverityMedium},
		{"min_above", "floored/a", finding.SeverityHigh, finding.SeverityHigh},
		{"both_above", "both/a", finding.SeverityCritical, finding.SeverityHigh},
		{"both_below", "also/a", finding.SeverityLow, finding.SeverityMedium},
		{"no_rule", "other/a", finding.SeverityCritical, finding.SeverityCritical},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := r.Severity(c.path, c.raw); got != c.want {
				t.Errorf("Severity(%s, %s) = %s, want %s", c.path, c.raw, got, c.want)
			}
		})
	}
}

func TestSeverityFirstMatchWins(t *testing.T) {
	r := load(t, `version: 1
rules:
  - paths: ["a/**"]
    max: high
  - paths: ["**"]
    max: low
`, goodReview)
	// 첫 규칙이 값을 바꾸지 않아도 다음 규칙을 보지 않는다.
	for raw, want := range map[finding.Severity]finding.Severity{
		finding.SeverityCritical: finding.SeverityHigh,
		finding.SeverityMedium:   finding.SeverityMedium,
	} {
		if got := r.Severity("a/x", raw); got != want {
			t.Errorf("%s: %s, want %s", raw, got, want)
		}
	}
}

func TestFormBoundary(t *testing.T) {
	r := load(t, noSeverityRules, goodReview)
	for confidence, want := range map[float64]Form{0: Question, 0.6999: Question, 0.7: Statement, 1: Statement} {
		if got := r.Form(confidence); got != want {
			t.Errorf("Form(%v) = %s, want %s", confidence, got, want)
		}
	}
}

func TestFormApply(t *testing.T) {
	r := load(t, boundRules, goodReview)
	// Severity가 이미 바뀌어 있어도 원값에서 다시 계산한다.
	it := r.Apply(finding.Finding{Path: "capped/a", Severity: finding.SeverityLow, SeverityRaw: finding.SeverityCritical, Confidence: 0.1})
	if it.Severity != finding.SeverityMedium || it.SeverityRaw != finding.SeverityCritical || it.Form != Question {
		t.Errorf("item = %+v", it)
	}
}

func TestGradedUnverifiedIsQuestion(t *testing.T) {
	for _, c := range []struct {
		grade      verify.Grade
		form, want Form
	}{
		{verify.Unverified, Statement, Question},
		{verify.ConfirmedByTest, Question, Question},
		{verify.ConfirmedBySource, Question, Question},
		{verify.ConfirmedBySource, Statement, Statement},
	} {
		if got := (Item{Form: c.form}).Graded(c.grade, ""); got.Form != c.want || got.Grade != c.grade {
			t.Errorf("%s %s: %+v", c.grade, c.form, got)
		}
	}
}
