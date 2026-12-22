package weekly

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/score"
)

// numbered는 PR 하나에 id가 1부터 n까지인 지적을 담는다.
func numbered(category string, n int) Record {
	pr := PR{Repository: "example/repo", PRNumber: 1}
	for i := 1; i <= n; i++ {
		pr.Findings = append(pr.Findings, Finding{ID: fmt.Sprintf("%016x", i), Category: category})
	}
	return Record{Week: testWeek.String(), PRs: []PR{pr}}
}

func ids(labels []Label) []string {
	out := []string{}
	for _, l := range labels {
		out = append(out, l.FindingID)
	}
	return out
}

func TestDrawReproducible(t *testing.T) {
	s := policy.Sample{Seed: 1, Percent: 30, MinPerRule: 1}
	rec := numbered("correctness", 20)
	// sha256("1\nexample/repo#1\n<id>")가 작은 6건. 구현과 따로 계산한 값이다.
	want := []string{
		"0000000000000003", "0000000000000004", "000000000000000a",
		"000000000000000b", "000000000000000e", "000000000000000f",
	}
	if got := ids(Draw(rec, s)); !slices.Equal(got, want) {
		t.Errorf("Draw = %v, want %v", got, want)
	}
	slices.Reverse(rec.PRs[0].Findings)
	if got := ids(Draw(rec, s)); !slices.Equal(got, want) {
		t.Errorf("입력 순서를 뒤집으면 %v", got)
	}
	s.Seed = 2
	want = []string{
		"0000000000000002", "0000000000000004", "0000000000000005",
		"0000000000000007", "000000000000000b", "000000000000000f",
	}
	if got := ids(Draw(rec, s)); !slices.Equal(got, want) {
		t.Errorf("시드 2: %v, want %v", got, want)
	}
}

func TestDrawMinimumPerRule(t *testing.T) {
	rec := numbered("correctness", 40)
	for i := range 3 {
		rec.PRs[0].Findings = append(rec.PRs[0].Findings, Finding{ID: fmt.Sprintf("a%015d", i), Category: "security"})
	}
	got := map[byte]int{}
	for _, id := range ids(Draw(rec, policy.Sample{Seed: 1, Percent: 10, MinPerRule: 5})) {
		got[id[0]]++
	}
	// 40건의 10%는 4건이지만 5건을 뽑고, 3건뿐인 분류는 전부 뽑는다.
	if got['0'] != 5 || got['a'] != 3 {
		t.Errorf("분류별 표본 = %v", got)
	}
}

func TestDrawSize(t *testing.T) {
	s := policy.Sample{Seed: 1, Percent: 30, MinPerRule: 1}
	for total, want := range map[int]int{0: 0, 1: 1, 10: 3, 11: 4} {
		if got := len(Draw(numbered("style", total), s)); got != want {
			t.Errorf("%d건의 30%% = %d건, want %d", total, got, want)
		}
	}
}

func TestDrawIncludesCandidates(t *testing.T) {
	rec := Record{PRs: []PR{{Repository: "example/repo", PRNumber: 1, Followup: &score.Followup{Candidates: []score.Candidate{
		{ID: "miss-3", Kind: score.Revert},
		{ID: "miss-2", Kind: score.SameLines},
		{ID: "miss-1", Kind: score.Fix},
	}}}}}
	got := ids(Draw(rec, policy.Sample{Seed: 1, Percent: 1, MinPerRule: 1}))
	if want := []string{"miss-1", "miss-3"}; !slices.Equal(got, want) {
		t.Errorf("Draw = %v, want %v", got, want)
	}
}

func TestDrawOrder(t *testing.T) {
	one := []Finding{{ID: "b", Category: "x"}, {ID: "a", Category: "y"}}
	rec := Record{PRs: []PR{
		{Repository: "example/b", PRNumber: 1, Findings: one},
		{Repository: "example/a", PRNumber: 10, Findings: one},
		{Repository: "example/a", PRNumber: 2, Findings: one},
	}}
	var got []string
	for _, l := range Draw(rec, policy.Sample{Percent: 100, MinPerRule: 1}) {
		got = append(got, prKey(l.Repository, l.PRNumber)+" "+l.FindingID)
	}
	want := []string{
		"example/a#2 a", "example/a#2 b", "example/a#10 a", "example/a#10 b", "example/b#1 a", "example/b#1 b",
	}
	if !slices.Equal(got, want) {
		t.Errorf("순서 = %v", got)
	}
}

func template(t *testing.T) (Record, policy.Sample, []Label, string) {
	t.Helper()
	rec, s := testRecord(t), policy.Sample{Seed: 1, Percent: 100, MinPerRule: 1}
	labels := Draw(rec, s)
	return rec, s, labels, string(EncodeTemplate(rec, s, labels))
}

func TestTemplateHidesOutcome(t *testing.T) {
	_, _, _, out := template(t)
	var comments []string
	for _, line := range strings.Split(out, "\n") {
		if c, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			comments = append(comments, c)
		}
	}
	want := []string{
		`correctness high "pkg/a.go":10-12`,
		`style low "pkg/b.go":3-3`,
		"놓침 후보 fix 555555555555",
		`style low "pkg/b.go":3-3`,
	}
	if !slices.Equal(comments, want) {
		t.Errorf("주석 = %q, want %q", comments, want)
	}
	for _, hidden := range []string{"0.93", "0.41", "confirmed_by", "unverified", "true", "false", "range_removed", "critical"} {
		if strings.Contains(out, hidden) {
			t.Errorf("라벨 파일에 %q가 있다:\n%s", hidden, out)
		}
	}
}

func TestTemplateRoundTrip(t *testing.T) {
	rec, s, labels, out := template(t)
	file, err := DecodeLabels([]byte(out), testWeek, rec)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// testdata의 id는 숫자(0123456789012345, 12345678901234e5)로 읽힐 수 있는 글자다.
	if !slices.Equal(file.Labels, labels) || file.Sample != s || len(labels) != 4 {
		t.Errorf("labels = %+v, want %+v", file.Labels, labels)
	}
	empty := Record{Week: testWeek.String()}
	file, err = DecodeLabels(EncodeTemplate(empty, s, Draw(empty, s)), testWeek, empty)
	if err != nil || len(file.Labels) != 0 {
		t.Errorf("빈 표본: %v, %+v", err, file.Labels)
	}
}
