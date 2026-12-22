package weekly

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/verify"
)

// Ratio는 분자와 분모를 함께 적는 비율이다.
type Ratio struct{ Num, Den int }

// String은 분모가 0이면 0%가 아니라 「표본 없음」을 적는다.
func (r Ratio) String() string {
	if r.Den == 0 {
		return "0/0 (표본 없음)"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", r.Num, r.Den, 100*float64(r.Num)/float64(r.Den))
}

// Scored는 채점 비율과, 판정 불가나 채점 전이라 분모에서 뺀 수다.
type Scored struct {
	Ratio
	Excluded int
}

func (s Scored) String() string {
	if s.Excluded == 0 {
		return s.Ratio.String()
	}
	return fmt.Sprintf("%s, 제외 %d", s.Ratio, s.Excluded)
}

func (s *Scored) add(d *Decision) {
	if d == nil || d.Value == nil {
		s.Excluded++
		return
	}
	s.Den++
	if *d.Value {
		s.Num++
	}
}

// Outcomes는 지적 묶음 하나의 수와 채점이다.
type Outcomes struct {
	Findings          int
	Applied, Outdated Scored
}

func (o *Outcomes) add(applied, outdated *Decision) {
	o.Findings++
	o.Applied.add(applied)
	o.Outdated.add(outdated)
}

// RuleSummary는 분류(category) 하나의 집계다.
type RuleSummary struct {
	Outcomes
	Category        string
	Sampled         int   // 라벨 파일에 든 지적
	Labeled         int   // 그 가운데 라벨을 단 것
	Precision       Ratio // (true_positive + severity_overrated) / (앞의 둘 + false_positive + insufficient_evidence)
	Overrated       Ratio // severity_overrated / (true_positive + severity_overrated)
	DuplicateLabels int
}

func (s *RuleSummary) addLabel(l record.FindingLabel) {
	s.Sampled++
	if l != "" {
		s.Labeled++
	}
	switch l {
	case record.TruePositive:
		s.Precision.Num++
		s.Precision.Den++
		s.Overrated.Den++
	case record.SeverityOverrated:
		s.Precision.Num++
		s.Precision.Den++
		s.Overrated.Num++
		s.Overrated.Den++
	case record.FalsePositive, record.InsufficientEvidence:
		s.Precision.Den++
	case record.Duplicate:
		s.DuplicateLabels++
	}
}

// SeveritySummary는 심각도 하나의 반영과 놓침이다.
type SeveritySummary struct {
	Outcomes
	Severity finding.Severity
	Missed   int // 라벨로 확정한 놓침
}

// GradeSummary는 검증 등급 하나의 집계다.
type GradeSummary struct {
	Outcomes
	Grade verify.Grade
}

// Summary는 주간 기록 하나와 그 라벨의 집계다.
type Summary struct {
	Week                        Week
	Repositories, PRs, Findings int
	OpenOutdated                int // 7일 창이 안 끝난 지적
	OpenFollowup                int // 14일 창이 안 끝난 PR

	HasLabels                                  bool
	SampledFindings, SampledCandidates, Labels int

	Rules      []RuleSummary     // 분류 이름 순
	Severities []SeveritySummary // critical, high, medium, low
	Human      Outcomes          // 사람 댓글(비교 기준선)
	Grades     []GradeSummary    // verify.Grades 순

	// 놓침 후보는 revert, fix 후보와 라벨 파일에 든 후보다.
	Missed, NotMissed, Unlabeled int
	Undecided                    map[score.Reason]int // 14일 판정이 불가인 PR

	ReviewWaits []time.Duration // 첫 사람 리뷰까지 시간, 오름차순
}

var severities = []finding.Severity{finding.SeverityCritical, finding.SeverityHigh, finding.SeverityMedium, finding.SeverityLow}

// Tally는 보고와 개선안이 함께 쓰는 집계다. rec는 DecodeRecord, labels는 DecodeLabels가 검사한 값이다.
// labels가 nil이면 라벨 파일이 없는 것이다.
func Tally(rec Record, labels []Label) Summary {
	// DecodeRecord가 week를 확인해 실패하지 않는다.
	week, _ := ParseWeek(rec.Week)
	s := Summary{Week: week, PRs: len(rec.PRs), HasLabels: labels != nil, Undecided: map[score.Reason]int{}}

	byKey := map[[2]string]Label{}
	for _, l := range labels {
		byKey[[2]string{prKey(l.Repository, l.PRNumber), l.FindingID}] = l
		if l.Label != "" {
			s.Labels++
		}
	}
	for _, sev := range severities {
		s.Severities = append(s.Severities, SeveritySummary{Severity: sev})
	}
	for _, g := range verify.Grades {
		s.Grades = append(s.Grades, GradeSummary{Grade: g})
	}
	severity := func(sev finding.Severity) *SeveritySummary {
		return &s.Severities[slices.Index(severities, sev)]
	}

	repositories := map[string]bool{}
	rules := map[string]*RuleSummary{}
	for _, pr := range rec.PRs {
		repositories[pr.Repository] = true
		key := prKey(pr.Repository, pr.PRNumber)
		if pr.FirstHumanReviewAt != nil {
			s.ReviewWaits = append(s.ReviewWaits, pr.FirstHumanReviewAt.Sub(pr.ReadyAt))
		}
		for _, f := range pr.Findings {
			s.Findings++
			if f.Outdated == nil {
				s.OpenOutdated++
			}
			rule := rules[f.Category]
			if rule == nil {
				rule = &RuleSummary{Category: f.Category}
				rules[f.Category] = rule
			}
			rule.add(f.Applied, f.Outdated)
			severity(f.Severity).add(f.Applied, f.Outdated)
			s.Grades[slices.Index(verify.Grades, f.Grade)].add(f.Applied, f.Outdated)
			if l, ok := byKey[[2]string{key, f.ID}]; ok {
				s.SampledFindings++
				rule.addLabel(l.Label)
			}
		}
		for _, h := range pr.Human {
			s.Human.add(h.Applied, h.Outdated)
		}

		if pr.Followup == nil {
			s.OpenFollowup++
			continue
		}
		if pr.Followup.Value == nil {
			s.Undecided[pr.Followup.Undecidable]++
		}
		for _, c := range pr.Followup.Candidates {
			l, sampled := byKey[[2]string{key, c.ID}]
			if sampled {
				s.SampledCandidates++
			} else if c.Kind == score.SameLines {
				continue
			}
			switch l.Label {
			case record.Missed:
				s.Missed++
				severity(l.Severity).Missed++
			case record.FalsePositive:
				s.NotMissed++
			default:
				s.Unlabeled++
			}
		}
	}
	s.Repositories = len(repositories)
	for _, category := range slices.Sorted(maps.Keys(rules)) {
		s.Rules = append(s.Rules, *rules[category])
	}
	slices.Sort(s.ReviewWaits)
	return s
}

// Markdown은 보고 문서다. 만든 시각을 적지 않아 같은 입력이면 바이트가 같다.
func (s Summary) Markdown() string {
	var b bytes.Buffer
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	line("# %s 리뷰 봇 보고", s.Week)
	line("")
	line("- 기간: %s ~ %s(UTC, 머지 시각 기준)",
		s.Week.Start().Format(time.DateOnly), s.Week.End().AddDate(0, 0, -1).Format(time.DateOnly))
	line("- 대상: 저장소 %d곳, PR %d건, 봇 지적 %d건", s.Repositories, s.PRs, s.Findings)
	if s.HasLabels {
		line("- 라벨: 표본 %d건(지적 %d, 놓침 후보 %d) 중 %d건",
			s.SampledFindings+s.SampledCandidates, s.SampledFindings, s.SampledCandidates, s.Labels)
	} else {
		line("- 라벨: 라벨 파일 없음")
	}
	line("- 창 진행 중: Outdated %d건, 놓침 %d건", s.OpenOutdated, s.OpenFollowup)

	line("")
	line("## 규칙별")
	line("")
	line("| 규칙 | 지적 | 라벨 | 정밀도 | 등급 과대 | 중복 | 반영 | Outdated |")
	line("|---|---|---|---|---|---|---|---|")
	for _, r := range s.Rules {
		line("| %s | %d | %d/%d | %s | %s | %d | %s | %s |", r.Category, r.Findings, r.Labeled, r.Sampled,
			r.Precision, r.Overrated, r.DuplicateLabels, r.Applied, r.Outdated)
	}

	line("")
	line("## 심각도별 반영과 놓침")
	line("")
	line("| 심각도 | 지적 | 반영 | Outdated | 확정된 놓침 |")
	line("|---|---|---|---|---|")
	for _, v := range s.Severities {
		line("| %s | %d | %s | %s | %d |", v.Severity, v.Findings, v.Applied, v.Outdated, v.Missed)
	}
	line("| 사람 댓글(비교) | %d | %s | %s | 해당 없음 |", s.Human.Findings, s.Human.Applied, s.Human.Outdated)
	line("")
	undecided, reasons := 0, []string{}
	for _, reason := range slices.Sorted(maps.Keys(s.Undecided)) {
		undecided += s.Undecided[reason]
		reasons = append(reasons, fmt.Sprintf("`%s` %d", reason, s.Undecided[reason]))
	}
	detail := ""
	if len(reasons) > 0 {
		detail = "(" + strings.Join(reasons, ", ") + ")"
	}
	line("놓침 후보 %d건: 확정 %d, 놓침 아님 %d, 라벨 전 %d. 판정할 수 없는 PR %d건%s",
		s.Missed+s.NotMissed+s.Unlabeled, s.Missed, s.NotMissed, s.Unlabeled, undecided, detail)

	line("")
	line("## 검증 등급별")
	line("")
	line("| 등급 | 지적 | 반영 | Outdated |")
	line("|---|---|---|---|")
	for _, g := range s.Grades {
		line("| %s | %d | %s | %s |", g.Grade, g.Findings, g.Applied, g.Outdated)
	}

	line("")
	line("## 첫 사람 리뷰까지 시간")
	line("")
	n := len(s.ReviewWaits)
	wait := ""
	if n > 0 {
		// 짝수면 가운데 두 값의 평균이다. 홀수면 두 자리가 같다.
		median := (s.ReviewWaits[(n-1)/2] + s.ReviewWaits[n/2]) / 2
		wait = fmt.Sprintf(". 중앙값 %.1f시간, 최댓값 %.1f시간", median.Hours(), s.ReviewWaits[n-1].Hours())
	}
	line("- PR %d건 가운데 %d건에 사람 리뷰가 있음%s", s.PRs, n, wait)
	line("- 머지 전 사람 리뷰가 없는 PR: %d건", s.PRs-n)
	return b.String()
}
