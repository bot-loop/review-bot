package weekly

import (
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/verify"
)

// reportFixture는 보고의 모든 칸이 나오는 지어낸 기록과 라벨이다.
func reportFixture(t *testing.T) (Record, []Label) {
	t.Helper()
	rec, err := DecodeRecord([]byte(fixture(t, "report-2026-W50.json")), testWeek)
	if err != nil {
		t.Fatal(err)
	}
	file, err := DecodeLabels([]byte(fixture(t, "report-2026-W50.yaml")), testWeek, rec)
	if err != nil {
		t.Fatal(err)
	}
	return rec, file.Labels
}

func TestReportGolden(t *testing.T) {
	rec, labels := reportFixture(t)
	if got, want := Tally(rec, labels).Markdown(), fixture(t, "report-2026-W50.md"); got != want {
		t.Errorf("보고가 다르다:\n%s", got)
	}
}

func TestReportAppliedAndMissedTogether(t *testing.T) {
	got := Tally(reportFixture(t)).Markdown()
	for _, want := range []string{
		"| 심각도 | 지적 | 반영 | Outdated | 확정된 놓침 |",
		"| high | 2 | 1/2 (50.0%) | 0/1 (0.0%), 제외 1 | 1 |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q가 없다:\n%s", want, got)
		}
	}
}

func TestReportWithoutLabelFile(t *testing.T) {
	rec, _ := reportFixture(t)
	got := Tally(rec, nil).Markdown()
	for _, want := range []string{
		"- 라벨: 라벨 파일 없음\n",
		"| correctness | 4 | 0/0 | 0/0 (표본 없음) |",
		"놓침 후보 3건: 확정 0, 놓침 아님 0, 라벨 전 3.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q가 없다:\n%s", want, got)
		}
	}
}

// labeled는 분류 하나의 지적 하나에 라벨 l을 단 집계다.
func labeled(l record.FindingLabel) RuleSummary {
	rec := numbered("correctness", 1)
	f := &rec.PRs[0].Findings[0]
	f.Severity, f.Grade = finding.SeverityHigh, verify.Unverified
	return Tally(rec, []Label{{Repository: "example/repo", PRNumber: 1, FindingID: f.ID, Label: l}}).Rules[0]
}

func TestPrecision(t *testing.T) {
	for _, c := range []struct {
		label                record.FindingLabel
		precision, overrated Ratio
		duplicate, labeled   int
	}{
		{record.TruePositive, Ratio{1, 1}, Ratio{0, 1}, 0, 1},
		{record.SeverityOverrated, Ratio{1, 1}, Ratio{1, 1}, 0, 1},
		{record.FalsePositive, Ratio{0, 1}, Ratio{}, 0, 1},
		{record.InsufficientEvidence, Ratio{0, 1}, Ratio{}, 0, 1},
		{record.Duplicate, Ratio{}, Ratio{}, 1, 1},
		{record.Missed, Ratio{}, Ratio{}, 0, 1},
		{"", Ratio{}, Ratio{}, 0, 0},
	} {
		got := labeled(c.label)
		if got.Precision != c.precision || got.Overrated != c.overrated || got.DuplicateLabels != c.duplicate ||
			got.Labeled != c.labeled || got.Sampled != 1 {
			t.Errorf("%q: %+v", c.label, got)
		}
	}
}

func TestPrecisionIgnoresCandidates(t *testing.T) {
	rec, labels := reportFixture(t)
	var findingsOnly []Label
	for _, l := range labels {
		if !strings.HasPrefix(l.FindingID, candidatePrefix) {
			findingsOnly = append(findingsOnly, l)
		}
	}
	with, without := Tally(rec, labels), Tally(rec, findingsOnly)
	if len(with.Rules) != 2 || len(without.Rules) != 2 {
		t.Fatalf("규칙 = %+v, %+v", with.Rules, without.Rules)
	}
	for i := range with.Rules {
		if with.Rules[i] != without.Rules[i] {
			t.Errorf("놓침 후보 라벨이 규칙 집계를 바꿨다: %+v, %+v", with.Rules[i], without.Rules[i])
		}
	}
	if with.NotMissed != 1 {
		t.Errorf("놓침 아님 = %d", with.NotMissed)
	}
}

func TestRatioZeroDenominator(t *testing.T) {
	if got := (Ratio{}).String(); got != "0/0 (표본 없음)" {
		t.Errorf("Ratio{} = %q", got)
	}
	if got := (Ratio{Num: 3, Den: 12}).String(); got != "3/12 (25.0%)" {
		t.Errorf("Ratio{3, 12} = %q", got)
	}
}

func TestTallyExcludesUndecided(t *testing.T) {
	yes := true
	rec := numbered("style", 3)
	for i := range rec.PRs[0].Findings {
		f := &rec.PRs[0].Findings[i]
		f.Severity, f.Grade = finding.SeverityLow, verify.Unverified
	}
	rec.PRs[0].Findings[0].Applied = &Decision{Value: &yes}
	rec.PRs[0].Findings[1].Applied = &Decision{Undecidable: score.ReasonBinary}
	got := Tally(rec, nil).Rules[0]
	if want := (Scored{Ratio: Ratio{1, 1}, Excluded: 2}); got.Applied != want {
		t.Errorf("반영 = %+v, want %+v", got.Applied, want)
	}
	if want := (Scored{Excluded: 3}); got.Outdated != want {
		t.Errorf("Outdated = %+v, want %+v", got.Outdated, want)
	}
}

func TestMissedNeedsLabel(t *testing.T) {
	rec, labels := reportFixture(t)
	for i := range labels {
		if labels[i].Label == record.Missed {
			labels[i].Label, labels[i].Severity = "", ""
		}
	}
	got := Tally(rec, labels)
	if got.Missed != 0 || got.Unlabeled != 2 || got.Severities[1].Missed != 0 {
		t.Errorf("확정 %d, 라벨 전 %d, high 놓침 %d", got.Missed, got.Unlabeled, got.Severities[1].Missed)
	}
}

// 신호 없는 후보(same_lines)는 라벨 파일에 더한 것만 센다.
func TestMissedCountsLabeledSameLines(t *testing.T) {
	rec, labels := reportFixture(t)
	labels = append(labels, Label{Repository: "example/repo", PRNumber: 7, FindingID: "miss-" + strings.Repeat("d", 16),
		Label: record.Missed, Severity: finding.SeverityLow})
	got := Tally(rec, labels)
	if got.Missed != 2 || got.SampledCandidates != 4 || got.Severities[3].Missed != 1 {
		t.Errorf("집계 = %+v", got)
	}
}

func TestReportReviewWaitOddAndNone(t *testing.T) {
	s := Summary{Week: testWeek, PRs: 4, ReviewWaits: []time.Duration{time.Hour, 2 * time.Hour, 9 * time.Hour}}
	if got := s.Markdown(); !strings.Contains(got, "PR 4건 가운데 3건에 사람 리뷰가 있음. 중앙값 2.0시간, 최댓값 9.0시간\n") {
		t.Error(got)
	}
	s.ReviewWaits = nil
	if got := s.Markdown(); !strings.Contains(got, "PR 4건 가운데 0건에 사람 리뷰가 있음\n") {
		t.Error(got)
	}
}
