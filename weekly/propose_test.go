package weekly

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/eval"
	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/verify"
)

var thresholds = policy.Propose{MinLabels: 10, MinOutcomes: 20, PrecisionBelow: 0.65, OutdatedBelow: 0.25, OverratedAtLeast: 0.3}

// spec은 지적 n건이다. moved는 머지 뒤 7일 안에 줄이 바뀐 지적 수다.
type spec struct {
	category string
	severity finding.Severity // 빈 값이면 high
	n, moved int
	labels   []record.FindingLabel // 앞에서부터 붙인다
}

func many(l record.FindingLabel, n int) []record.FindingLabel {
	return slices.Repeat([]record.FindingLabel{l}, n)
}

func mix(parts ...[]record.FindingLabel) []record.FindingLabel { return slices.Concat(parts...) }

func decided(v bool) *Decision { return &Decision{Value: &v} }

// twoWeeks는 지적을 W 주의 PR 하나에 모은 두 주의 기록과 라벨이다.
func twoWeeks(specs ...spec) ([]Record, []LabelFile) {
	pr := PR{Repository: "example/repo", PRNumber: 7, MergedAt: testWeek.Start().Add(time.Hour)}
	var labels []Label
	for _, s := range specs {
		if s.severity == "" {
			s.severity = finding.SeverityHigh
		}
		for i := range s.n {
			f := Finding{
				ID: fmt.Sprintf("%016x", len(pr.Findings)+1), Category: s.category, Severity: s.severity,
				Grade: verify.Grades[0], Path: "secret/path.go", Applied: decided(false), Outdated: decided(i < s.moved),
			}
			pr.Findings = append(pr.Findings, f)
			if i < len(s.labels) {
				labels = append(labels, Label{Repository: pr.Repository, PRNumber: pr.PRNumber, FindingID: f.ID, Label: s.labels[i]})
			}
		}
	}
	return []Record{
		{Version: RecordVersion, Week: testWeek.Add(-1).String()},
		{Version: RecordVersion, Week: testWeek.String(), PRs: []PR{pr}},
	}, []LabelFile{{Week: testWeek, Labels: labels}}
}

func propose(rejected []Rejection, specs ...spec) Proposal {
	recs, labels := twoWeeks(specs...)
	return Propose(testWeek, recs, labels, thresholds, rejected)
}

func proposalIDs(p Proposal) []string {
	var out []string
	for _, c := range p.Proposals {
		out = append(out, c.ID)
	}
	return out
}

var (
	lowPrecision = spec{category: "style", n: 20, moved: 10,
		labels: mix(many(record.TruePositive, 3), many(record.FalsePositive, 9))}
	// 근거 확인용. 라벨 둘, 바뀌지 않은 지적 여럿이다.
	lowOutdated = spec{category: "naming", n: 20, moved: 1, labels: many(record.TruePositive, 2)}
)

func TestPropose(t *testing.T) {
	for name, c := range map[string]struct {
		spec         spec
		ids, causes  []string
		insufficient bool
	}{
		"low_precision": {spec: lowPrecision, ids: []string{"disable:style"}, causes: []string{CauseLowPrecision}},
		"low_outdated":  {spec: lowOutdated, ids: []string{"disable:naming"}, causes: []string{CauseLowOutdated}},
		"overrated": {spec: spec{category: "security", n: 20, moved: 10,
			labels: mix(many(record.SeverityOverrated, 4), many(record.TruePositive, 6))},
			ids: []string{"cap:security:medium"}, causes: []string{CauseOverrated}},
		"healthy": {spec: spec{category: "correctness", n: 20, moved: 10, labels: many(record.TruePositive, 10)}},
		"below_min_labels": {spec: spec{category: "style", n: 20, moved: 10, labels: many(record.FalsePositive, 9)},
			insufficient: true},
		"below_min_labels_overrated": {spec: spec{category: "style", n: 20, moved: 10,
			labels: mix(many(record.SeverityOverrated, 9), many(record.FalsePositive, 1))[:9]}, insufficient: true},
		"below_min_outcomes": {spec: spec{category: "style", n: 19, labels: many(record.TruePositive, 10)},
			insufficient: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := propose(nil, c.spec)
			if got := proposalIDs(p); !slices.Equal(got, c.ids) {
				t.Fatalf("제안 = %v, want %v", got, c.ids)
			}
			wantAction, wantReason := ActionOpen, ReasonOK
			if c.ids == nil {
				wantAction, wantReason = ActionNone, ReasonNoCandidates
			} else if !slices.Equal(p.Proposals[0].Causes, c.causes) {
				t.Errorf("causes = %v, want %v", p.Proposals[0].Causes, c.causes)
			}
			if p.Action != wantAction || p.Reason != wantReason {
				t.Errorf("action = %s/%s", p.Action, p.Reason)
			}
			if got := len(p.Insufficient) > 0; got != c.insufficient {
				t.Errorf("insufficient = %+v", p.Insufficient)
			}
		})
	}
}

func TestProposeEvidence(t *testing.T) {
	p := propose(nil, lowPrecision)
	if c := p.Proposals[0]; len(c.Evidence) != 12 || c.Precision != (Count{3, 12}) || c.Outdated != (Count{10, 20}) {
		t.Errorf("낮은 정밀도의 근거는 라벨이 있는 지적이다: %d건, %+v %+v", len(c.Evidence), c.Precision, c.Outdated)
	}
	// 라벨 2건(하나는 바뀐 줄)과 라벨 없는 지적 가운데 바뀌지 않은 18건.
	if c := propose(nil, lowOutdated).Proposals[0]; len(c.Evidence) != 20 {
		t.Errorf("줄 변경률이 원인이면 바뀌지 않은 지적을 더한다: %d건", len(c.Evidence))
	}
	// 라벨도 없고 줄이 바뀐 지적은 근거가 아니다.
	moved := spec{category: "naming", n: 30, moved: 5, labels: many(record.TruePositive, 2)}
	if c := propose(nil, moved).Proposals[0]; len(c.Evidence) != 27 {
		t.Errorf("바뀐 지적이 근거에 들었다: %d건", len(c.Evidence))
	}
	big := spec{category: "style", n: maxEvidence + 3, labels: many(record.FalsePositive, maxEvidence+3)}
	if c := propose(nil, big).Proposals[0]; len(c.Evidence) != maxEvidence || c.Omitted != 3 {
		t.Errorf("근거 %d건, 생략 %d건", len(c.Evidence), c.Omitted)
	}
}

func TestProposeWindowBoundary(t *testing.T) {
	first := testWeek.Add(-1)
	for name, c := range map[string]struct {
		mergedAt time.Time
		included bool
	}{
		"시작 1초 전": {first.Start().Add(-time.Second), false},
		"시작":      {first.Start(), true},
		"끝 1초 전":  {testWeek.End().Add(-time.Second), true},
		"끝":       {testWeek.End(), false},
	} {
		t.Run(name, func(t *testing.T) {
			recs, labels := twoWeeks(lowPrecision)
			recs[1].PRs[0].MergedAt = c.mergedAt
			p := Propose(testWeek, recs, labels, thresholds, nil)
			if got := len(p.Proposals) == 1; got != c.included {
				t.Errorf("포함 = %v, want %v", got, c.included)
			}
		})
	}
}

func TestProposeAddsBothWeeks(t *testing.T) {
	recs, labels := twoWeeks(spec{category: "style", n: 6, labels: many(record.FalsePositive, 6)})
	older, olderLabels := twoWeeks(spec{category: "style", n: 6, labels: many(record.FalsePositive, 6)})
	pr := older[1].PRs[0]
	pr.PRNumber, pr.MergedAt = 6, testWeek.Add(-1).Start()
	recs[0].PRs = []PR{pr}
	for i := range olderLabels[0].Labels {
		olderLabels[0].Labels[i].PRNumber = 6
	}
	p := Propose(testWeek, recs, append(labels, olderLabels...), thresholds, nil)
	if len(p.Proposals) != 1 || p.Proposals[0].Precision != (Count{0, 12}) || p.Proposals[0].Evidence[0].PR != "example/repo#6" {
		t.Errorf("proposal = %+v", p)
	}
}

func TestProposeSkipsRejected(t *testing.T) {
	rejected := []Rejection{{ID: "disable:style"}}
	next := lowPrecision
	next.n, next.labels = 30, many(record.FalsePositive, 25)
	for _, s := range []spec{lowPrecision, next} {
		p := propose(rejected, s)
		if len(p.Proposals) != 0 || !slices.Equal(p.Suppressed, []string{"disable:style"}) ||
			p.Action != ActionNone || p.Reason != ReasonAllRejected {
			t.Errorf("proposal = %+v", p)
		}
	}
	// 다른 안은 그대로 낸다.
	p := propose(rejected, lowPrecision, lowOutdated)
	if got := proposalIDs(p); !slices.Equal(got, []string{"disable:naming"}) || p.Action != ActionOpen {
		t.Errorf("제안 = %v, %s", got, p.Action)
	}
}

func TestProposeCountsAppliedAsChanged(t *testing.T) {
	recs, labels := twoWeeks(spec{category: "naming", n: 20})
	for i := range recs[1].PRs[0].Findings {
		recs[1].PRs[0].Findings[i].Applied = decided(true)
	}
	if p := Propose(testWeek, recs, labels, thresholds, nil); len(p.Proposals) != 0 {
		t.Errorf("머지 전에 반영된 규칙이 후보다: %+v", p.Proposals)
	}
}

func TestProposeLeavesUnknownOutOfOutcomes(t *testing.T) {
	recs, labels := twoWeeks(spec{category: "naming", n: 22})
	findings := recs[1].PRs[0].Findings
	findings[0].Applied, findings[1].Outdated = nil, &Decision{}
	findings[2].Applied, findings[2].Outdated = nil, decided(true)
	p := Propose(testWeek, recs, labels, thresholds, nil)
	if len(p.Proposals) != 1 || p.Proposals[0].Outdated != (Count{1, 20}) {
		t.Errorf("proposal = %+v", p)
	}
}

func TestProposeThresholdBoundary(t *testing.T) {
	// 정밀도 13/20 = 0.65, 줄 변경률 5/20 = 0.25는 미만이 아니다.
	at := spec{category: "style", n: 20, moved: 5,
		labels: mix(many(record.TruePositive, 13), many(record.FalsePositive, 7))}
	if p := propose(nil, at); len(p.Proposals) != 0 {
		t.Errorf("문턱과 같은 값이 후보다: %+v", p.Proposals)
	}
	// 과대율 3/10 = 0.3은 이상에 든다.
	over := spec{category: "style", n: 20, moved: 10,
		labels: mix(many(record.SeverityOverrated, 3), many(record.TruePositive, 7))}
	if got := proposalIDs(propose(nil, over)); !slices.Equal(got, []string{"cap:style:medium"}) {
		t.Errorf("제안 = %v", got)
	}
}

func TestProposeCap(t *testing.T) {
	over := func(severity finding.Severity, n int) spec {
		return spec{category: "style", severity: severity, n: n, moved: n, labels: many(record.SeverityOverrated, n)}
	}
	for name, c := range map[string]struct {
		specs []spec
		ids   []string
	}{
		"critical":   {[]spec{over(finding.SeverityCritical, 20)}, []string{"cap:style:high"}},
		"가장 많은 값":    {[]spec{over(finding.SeverityCritical, 9), over(finding.SeverityMedium, 11)}, []string{"cap:style:low"}},
		"같은 수면 높은 쪽": {[]spec{over(finding.SeverityMedium, 10), over(finding.SeverityHigh, 10)}, []string{"cap:style:medium"}},
		"low는 제안 없음": {[]spec{over(finding.SeverityLow, 20)}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			// twoWeeks는 지적 id를 순서대로 매겨 같은 분류의 spec 둘을 한 규칙으로 센다.
			if got := proposalIDs(propose(nil, c.specs...)); !slices.Equal(got, c.ids) {
				t.Errorf("제안 = %v, want %v", got, c.ids)
			}
		})
	}
}

func TestProposalEvidenceFirst(t *testing.T) {
	p := propose(nil, lowPrecision)
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	ordered(t, string(data), `"evidence":`, `"precision":`, `"causes":`, `"id":"disable:style"`)
	ordered(t, p.Markdown(nil, ""), "### 근거 지적", "`example/repo#7`", "### 수치와 문턱", "25.0%", "### 제안",
		"## 정답 PR 세트 회귀 결과", "## 표본이 모자란 규칙", "## 적용 방법", "## 거절 방법")
}

func ordered(t *testing.T, s string, parts ...string) {
	t.Helper()
	last := -1
	for _, part := range parts {
		i := strings.Index(s, part)
		if i <= last {
			t.Errorf("%q의 자리가 %d, 앞 항목은 %d:\n%s", part, i, last, s)
		}
		last = i
	}
}

// 근거 지적은 기록을 읽은 순서와 관계없이 저장소, PR 번호 순서다.
func TestProposeEvidenceOrder(t *testing.T) {
	recs, _ := twoWeeks()
	recs[1].PRs = nil
	var labels []Label
	add := func(week int, repository string, number int) {
		f := Finding{ID: fmt.Sprintf("%016x", len(labels)+1), Category: "style", Severity: finding.SeverityHigh, Grade: verify.Grades[0]}
		merged := testWeek.Add(week - 1).Start().Add(time.Hour)
		recs[week].PRs = append(recs[week].PRs,
			PR{Repository: repository, PRNumber: number, MergedAt: merged, Findings: []Finding{f}})
		labels = append(labels, Label{Repository: repository, PRNumber: number, FindingID: f.ID, Label: record.FalsePositive})
	}
	add(0, "example/zoo", 1)
	add(0, "example/repo", 10)
	for n := 20; n < 27; n++ {
		add(1, "example/repo", n)
	}
	add(1, "example/repo", 2)

	p := Propose(testWeek, recs, []LabelFile{{Week: testWeek, Labels: labels}}, thresholds, nil)
	if len(p.Proposals) != 1 {
		t.Fatalf("proposal = %+v", p)
	}
	var got []string
	for _, e := range p.Proposals[0].Evidence {
		got = append(got, e.PR)
	}
	want := []string{"example/repo#2", "example/repo#10"}
	for n := 20; n < 27; n++ {
		want = append(want, fmt.Sprintf("example/repo#%d", n))
	}
	want = append(want, "example/zoo#1")
	if !slices.Equal(got, want) {
		t.Errorf("근거 순서 = %v, want %v", got, want)
	}
}

func TestProposalOmitsPaths(t *testing.T) {
	p := propose(nil, lowPrecision)
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	ev := &eval.Result{Cases: []eval.CaseResult{{Case: "case-a", Runs: []eval.RunResult{
		{Config: "A", Unmatched: []eval.Unmatched{{Path: "secret/path.go"}}},
	}}}}
	for _, out := range []string{string(data), p.Markdown(ev, "2026-12-10.json"), p.Summary()} {
		if strings.Contains(out, "secret/path") {
			t.Errorf("경로가 나온다:\n%s", out)
		}
	}
}

func TestProposalIncludesEval(t *testing.T) {
	two, zero := 2, 0
	ev := &eval.Result{
		Configs: []eval.Config{
			{Key: "A", Name: "base", PromptVersion: "p-old", RuleVersion: "r-old"},
			{Key: "B", Name: "next", PromptVersion: "p-new", RuleVersion: "r-new"},
		},
		Cases: []eval.CaseResult{{Case: "case-a", Expected: 3, Runs: []eval.RunResult{
			{Config: "A", Run: 1, Status: eval.StatusSuccess, Detected: &two, FalsePositives: &zero},
			{Config: "B", Run: 1, Status: "failure"},
		}}},
	}
	got := propose(nil, lowPrecision).Markdown(ev, "2026-12-10.json")
	for _, want := range []string{
		"`docs/eval/2026-12-10.json`", "| A | `base` | `p-old` | `r-old` |", "| B | `next` | `p-new` | `r-new` |",
		"| `case-a` | A | 1 | 2/3 | 0 |", "| `case-a` | B | 1 | 실패 | - |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q가 없다:\n%s", want, got)
		}
	}
}

func TestProposalSaysNoEval(t *testing.T) {
	got := propose(nil, lowPrecision).Markdown(nil, "")
	if want := "기록된 회귀 결과 없음. 머지 전에 `reviewbot eval` 실행 필요"; !strings.Contains(got, want) {
		t.Errorf("%q가 없다:\n%s", want, got)
	}
}

func TestProposalNeedsBothRecords(t *testing.T) {
	recs, labels := twoWeeks(lowPrecision)
	for i := range recs {
		p := Propose(testWeek, recs[i:i+1], labels, thresholds, nil)
		if p.Action != ActionNone || p.Reason != ReasonNoRecords || len(p.Proposals) != 0 {
			t.Errorf("proposal = %+v", p)
		}
	}
}
