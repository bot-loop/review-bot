package weekly

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/eval"
	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
)

// ProposalVersion은 proposal.json의 version 값이다.
const ProposalVersion = 1

// maxEvidence는 개선안 하나에 적는 근거 지적의 수다. 넘는 것은 개수만 적는다.
const maxEvidence = 50

// Action과 Reason의 값이다.
const (
	ActionOpen = "open"
	ActionNone = "none"

	ReasonOK           = "ok"
	ReasonNoRecords    = "no_records"
	ReasonNoCandidates = "no_candidates"
	ReasonAllRejected  = "all_rejected"
)

// 제안 종류와 원인이다.
const (
	KindDisable = "disable"
	KindCap     = "cap"

	CauseLowPrecision = "low_precision"
	CauseLowOutdated  = "low_outdated"
	CauseOverrated    = "overrated"
)

// Count는 proposal.json에 적는 분자와 분모다.
type Count struct {
	Num int `json:"num"`
	Den int `json:"den"`
}

func (c Count) String() string { return Ratio(c).String() }

// below는 분모가 min 이상이고 비율이 limit 미만인지다.
func (c Count) below(limit float64, minDen int) bool {
	return c.Den >= minDen && float64(c.Num)/float64(c.Den) < limit
}

// atLeast는 분모가 min 이상이고 비율이 limit 이상인지다.
func (c Count) atLeast(limit float64, minDen int) bool {
	return c.Den >= minDen && float64(c.Num)/float64(c.Den) >= limit
}

// Evidence는 개선안의 근거 지적 하나다. 경로와 본문은 담지 않는다.
type Evidence struct {
	PR      string              `json:"pr"`
	Finding string              `json:"finding"`
	Label   record.FindingLabel `json:"label"`   // 빈 값이면 라벨 없음
	Changed *bool               `json:"changed"` // 지적 줄이 바뀌었는지. 판정 전이나 불가면 null
}

// Change는 개선안 하나다. 근거를 숫자와 제안보다 앞에 둔다.
type Change struct {
	Evidence  []Evidence `json:"evidence"`
	Omitted   int        `json:"evidence_omitted,omitempty"`
	Precision Count      `json:"precision"`
	Outdated  Count      `json:"outdated"` // 줄 변경률
	Overrated Count      `json:"overrated"`
	Causes    []string   `json:"causes"`
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Rule      string     `json:"rule"`

	limit finding.Severity // cap의 새 상한
}

// Shortfall은 분모가 모자라 판정하지 못한 규칙이다.
type Shortfall struct {
	Rule     string `json:"rule"`
	Labels   int    `json:"labels"`   // 정밀도의 분모
	Outcomes int    `json:"outcomes"` // 줄 변경률의 분모
}

// Proposal은 proposal.json이다. Propose로만 만든다.
type Proposal struct {
	Version      int         `json:"version"`
	Week         string      `json:"week"`
	From         time.Time   `json:"from"`
	To           time.Time   `json:"to"`
	Proposals    []Change    `json:"proposals"`
	Insufficient []Shortfall `json:"insufficient"`
	Suppressed   []string    `json:"suppressed"`
	Eval         string      `json:"eval"` // 첨부한 회귀 결과 파일 이름. 없으면 빈 값
	Action       string      `json:"action"`
	Reason       string      `json:"reason"`

	thresholds policy.Propose
}

// changed는 지적 줄이 머지 전이나 머지 뒤 7일 안에 바뀌었는지다. 한쪽이라도 모르고 바뀐 쪽이 없으면 nil이다.
func changed(f Finding) *bool {
	value := func(d *Decision) *bool {
		if d == nil {
			return nil
		}
		return d.Value
	}
	applied, outdated := value(f.Applied), value(f.Outdated)
	result := (applied != nil && *applied) || (outdated != nil && *outdated)
	if !result && (applied == nil || outdated == nil) {
		return nil
	}
	return &result
}

// ruleStats는 Tally에 없는 규칙별 값이다.
type ruleStats struct {
	changes  Count
	evidence []ruleEvidence
	over     map[finding.Severity]int // severity_overrated 라벨의 심각도
}

type ruleEvidence struct {
	Evidence
	repository string
	number     int
}

// Propose는 W-1, W 두 주의 기록과 라벨로 개선안을 만든다.
// recs는 DecodeRecord, labels는 DecodeLabels, rejected는 DecodeRejections가 검사한 값이다.
func Propose(w Week, recs []Record, labels []LabelFile, p policy.Propose, rejected []Rejection) Proposal {
	first := w.Add(-1)
	out := Proposal{
		Version: ProposalVersion, Week: w.String(), From: first.Start(), To: w.End(),
		Proposals: []Change{}, Insufficient: []Shortfall{}, Suppressed: []string{},
		Action: ActionNone, thresholds: p,
	}
	for _, week := range []Week{first, w} {
		if !slices.ContainsFunc(recs, func(r Record) bool { return r.Week == week.String() }) {
			out.Reason = ReasonNoRecords
			return out
		}
	}

	window := Record{Version: RecordVersion, Week: w.String()}
	for _, rec := range recs {
		for _, pr := range rec.PRs {
			if !pr.MergedAt.Before(out.From) && pr.MergedAt.Before(out.To) {
				window.PRs = append(window.PRs, pr)
			}
		}
	}
	slices.SortFunc(window.PRs, func(a, b PR) int {
		return cmp.Or(strings.Compare(a.Repository, b.Repository), cmp.Compare(a.PRNumber, b.PRNumber))
	})
	var all []Label
	byKey := map[[2]string]record.FindingLabel{}
	for _, file := range labels {
		all = append(all, file.Labels...)
		for _, l := range file.Labels {
			byKey[[2]string{prKey(l.Repository, l.PRNumber), l.FindingID}] = l.Label
		}
	}

	stats := map[string]*ruleStats{}
	for _, pr := range window.PRs {
		key := prKey(pr.Repository, pr.PRNumber)
		for _, f := range pr.Findings {
			s := stats[f.Category]
			if s == nil {
				s = &ruleStats{over: map[finding.Severity]int{}}
				stats[f.Category] = s
			}
			moved := changed(f)
			if moved != nil {
				s.changes.Den++
				if *moved {
					s.changes.Num++
				}
			}
			label := byKey[[2]string{key, f.ID}]
			if label == record.SeverityOverrated {
				s.over[f.Severity]++
			}
			s.evidence = append(s.evidence, ruleEvidence{
				Evidence:   Evidence{PR: key, Finding: f.ID, Label: label, Changed: moved},
				repository: pr.Repository, number: pr.PRNumber,
			})
		}
	}

	candidates := 0
	// 정밀도와 등급 과대율은 보고와 같은 집계를 쓴다.
	for _, rule := range Tally(window, all).Rules {
		s := stats[rule.Category]
		c := Change{
			Precision: Count(rule.Precision), Outdated: s.changes, Overrated: Count(rule.Overrated),
			Rule: rule.Category,
		}
		if c.Precision.below(p.PrecisionBelow, p.MinLabels) {
			c.Causes = append(c.Causes, CauseLowPrecision)
		}
		if c.Outdated.below(p.OutdatedBelow, p.MinOutcomes) {
			c.Causes = append(c.Causes, CauseLowOutdated)
		}
		switch {
		case len(c.Causes) > 0:
			c.Kind, c.ID = KindDisable, KindDisable+":"+c.Rule
		case c.Overrated.atLeast(p.OverratedAtLeast, p.MinLabels) && capBelow(s.over) != "":
			c.limit = capBelow(s.over)
			c.Causes = []string{CauseOverrated}
			c.Kind, c.ID = KindCap, KindCap+":"+c.Rule+":"+string(c.limit)
		default:
			if c.Precision.Den < p.MinLabels || c.Outdated.Den < p.MinOutcomes {
				out.Insufficient = append(out.Insufficient,
					Shortfall{Rule: c.Rule, Labels: c.Precision.Den, Outcomes: c.Outdated.Den})
			}
			continue
		}
		candidates++
		if slices.ContainsFunc(rejected, func(r Rejection) bool { return r.ID == c.ID }) {
			out.Suppressed = append(out.Suppressed, c.ID)
			continue
		}
		c.Evidence, c.Omitted = evidenceOf(s, slices.Contains(c.Causes, CauseLowOutdated))
		out.Proposals = append(out.Proposals, c)
	}

	switch {
	case candidates == 0:
		out.Reason = ReasonNoCandidates
	case len(out.Proposals) == 0:
		out.Reason = ReasonAllRejected
	default:
		out.Action, out.Reason = ActionOpen, ReasonOK
	}
	return out
}

// capBelow는 과대로 판정된 지적에서 가장 많은 심각도(같은 수면 높은 쪽)의 한 단계 아래다.
// 그 심각도가 가장 낮으면 빈 값이다.
func capBelow(over map[finding.Severity]int) finding.Severity {
	most := 0
	for i, sev := range severities {
		if over[sev] > over[severities[most]] {
			most = i
		}
	}
	if most+1 >= len(severities) {
		return ""
	}
	return severities[most+1]
}

// evidenceOf는 라벨이 있는 지적과, unchanged면 줄이 바뀌지 않은 지적을 근거로 고른다.
func evidenceOf(s *ruleStats, unchanged bool) (list []Evidence, omitted int) {
	list = []Evidence{}
	for _, e := range s.evidence {
		if e.Label == "" && (!unchanged || e.Changed == nil || *e.Changed) {
			continue
		}
		if len(list) == maxEvidence {
			omitted++
			continue
		}
		list = append(list, e.Evidence)
	}
	return list, omitted
}

func percent(v float64) string { return strconv.FormatFloat(v*100, 'f', -1, 64) + "%" }

func changedText(v *bool) string {
	switch {
	case v == nil:
		return "판정 전이나 불가"
	case *v:
		return "바뀜"
	}
	return "바뀌지 않음"
}

// Markdown은 개선 PR의 본문이다. ev가 nil이면 기록된 회귀 결과가 없는 것이다.
// 다른 저장소의 PR에 참조가 달리거나 멘션이 울리지 않게 입력에서 온 글자는 코드 표시 안에 둔다.
func (p Proposal) Markdown(ev *eval.Result, evalName string) string {
	var b bytes.Buffer
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	t := p.thresholds

	line("# %s 리뷰 규칙 개선안", p.Week)
	line("")
	line("- 창: %s ~ %s(UTC, 머지 시각 기준)", p.From.Format(time.DateOnly), p.To.AddDate(0, 0, -1).Format(time.DateOnly))
	line("- 제안 %d건", len(p.Proposals))
	for _, c := range p.Proposals {
		line("")
		line("## `%s`", c.ID)
		line("")
		line("### 근거 지적")
		line("")
		line("| PR | 지적 | 라벨 | 줄 |")
		line("|---|---|---|---|")
		for _, e := range c.Evidence {
			label := string(e.Label)
			if label == "" {
				label = "없음"
			}
			line("| `%s` | `%s` | %s | %s |", e.PR, e.Finding, label, changedText(e.Changed))
		}
		if c.Omitted > 0 {
			line("")
			line("나머지 %d건은 적지 않음", c.Omitted)
		}
		line("")
		line("### 수치와 문턱")
		line("")
		line("| 값 | 결과 | 문턱 | 최소 분모 |")
		line("|---|---|---|---|")
		line("| 정밀도 | %s | %s 미만이면 비활성화 | %d |", c.Precision, percent(t.PrecisionBelow), t.MinLabels)
		line("| 줄 변경률 | %s | %s 미만이면 비활성화 | %d |", c.Outdated, percent(t.OutdatedBelow), t.MinOutcomes)
		line("| 등급 과대율 | %s | %s 이상이면 상한 | %d |", c.Overrated, percent(t.OverratedAtLeast), t.MinLabels)
		line("")
		line("### 제안")
		line("")
		causes := "`" + strings.Join(c.Causes, "`, `") + "`"
		if c.Kind == KindCap {
			line("분류 `%s`의 심각도 상한을 `%s`로 둠. 원인: %s", c.Rule, c.limit, causes)
		} else {
			line("분류 `%s`를 비활성화함. 원인: %s", c.Rule, causes)
		}
	}

	line("")
	line("## 정답 PR 세트 회귀 결과")
	line("")
	writeEval(line, ev, evalName)

	line("")
	line("## 표본이 모자란 규칙")
	line("")
	if len(p.Insufficient) == 0 {
		line("없음")
	}
	for _, s := range p.Insufficient {
		line("- `%s`: 라벨 %d건, 줄 변경 판정 %d건", s.Rule, s.Labels, s.Outcomes)
	}
	line("")
	line("## 거절 기록으로 뺀 안")
	line("")
	if len(p.Suppressed) == 0 {
		line("없음")
	}
	for _, id := range p.Suppressed {
		line("- `%s`", id)
	}

	line("")
	line("## 적용 방법")
	line("")
	line("- 이 PR은 `rules/`를 바꾸지 않음. 머지하면 제안 문서만 남음")
	line("- `rules/severity.yaml`은 경로별 상한만 담음. 분류별 상한과 비활성화를 담을 키가 없어, 채택하면 규칙 스키마를 바꾸는 이슈를 열어 따로 구현함")
	line("- 프롬프트에서 그 분류를 빼는 방법도 있음. 두 방법 모두 바꾼 설정으로 `reviewbot eval`을 돌린 뒤 머지함")
	line("")
	line("## 거절 방법")
	line("")
	line("- PR을 닫는 것만으로는 기록되지 않음")
	line("- 이 PR의 브랜치에서 `docs/proposals/rejected.yaml`에 `id`, `by`, `date`, `reason`을 더해 머지하거나 별도 PR로 올림")
	line("- 같은 `id`의 안은 다시 올리지 않음. 다시 받으려면 그 항목을 지움")
	return b.String()
}

func writeEval(line func(string, ...any), ev *eval.Result, name string) {
	if ev == nil {
		line("기록된 회귀 결과 없음. 머지 전에 `reviewbot eval` 실행 필요")
		return
	}
	line("`docs/eval/%s`의 결과. 이 제안을 적용한 설정으로 돌린 것이 아님", name)
	line("")
	line("| 설정 | 이름 | 프롬프트 버전 | 규칙 버전 |")
	line("|---|---|---|---|")
	for _, c := range ev.Configs {
		line("| %s | `%s` | `%s` | `%s` |", c.Key, c.Name, c.PromptVersion, c.RuleVersion)
	}
	line("")
	line("| 사례 | 설정 | 회차 | 탐지 | 오탐 |")
	line("|---|---|---|---|---|")
	for _, c := range ev.Cases {
		for _, r := range c.Runs {
			detected, falsePositives := "실패", "-"
			if r.Status == eval.StatusSuccess && r.Detected != nil && r.FalsePositives != nil {
				detected = fmt.Sprintf("%d/%d", *r.Detected, c.Expected)
				if c.Expected == 0 {
					detected += " (표본 없음)"
				}
				falsePositives = strconv.Itoa(*r.FalsePositives)
			}
			line("| `%s` | %s | %d | %s | %s |", c.Case, r.Config, r.Run, detected, falsePositives)
		}
	}
}

// Summary는 실행 요약에 붙이는 글이다. 숫자와 코드만 적는다.
func (p Proposal) Summary() string {
	var b bytes.Buffer
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	line("## %s 개선안 계산", p.Week)
	line("")
	line("- 결과: `%s` (`%s`)", p.Action, p.Reason)
	line("- 제안 %d건, 거절 기록으로 뺀 안 %d건, 표본이 모자란 규칙 %d건", len(p.Proposals), len(p.Suppressed), len(p.Insufficient))
	for _, c := range p.Proposals {
		line("- `%s`: 정밀도 %s, 줄 변경률 %s, 등급 과대율 %s", c.ID, c.Precision, c.Outdated, c.Overrated)
	}
	for _, id := range p.Suppressed {
		line("- 뺀 안 `%s`", id)
	}
	for _, s := range p.Insufficient {
		line("- 표본 부족 `%s`: 라벨 %d건, 줄 변경 판정 %d건", s.Rule, s.Labels, s.Outcomes)
	}
	return b.String()
}
