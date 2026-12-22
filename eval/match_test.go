package eval

import (
	"testing"

	"github.com/bot-loop/review-bot/finding"
)

func want(id string, start, end int) Expected {
	return Expected{ID: id, Path: "a.go", StartLine: start, EndLine: end, Category: "correctness"}
}

func got(id string, start, end int) finding.Finding {
	return finding.Finding{ID: id, Path: "a.go", StartLine: start, EndLine: end, Category: "correctness"}
}

func TestMatch(t *testing.T) {
	otherPath, otherCategory := got("g1", 10, 12), got("g1", 10, 12)
	otherPath.Path, otherCategory.Category = "b.go", "style"
	one := []Expected{want("w1", 10, 12)}
	for name, tc := range map[string]struct {
		want                             []Expected
		got                              []finding.Finding
		detected, duplicates, falsePosit int
		categoryMatch                    bool
	}{
		"overlap_one_line":          {one, []finding.Finding{got("g1", 12, 20)}, 1, 0, 0, true},
		"adjacent_only":             {one, []finding.Finding{got("g1", 13, 20), got("g2", 1, 9)}, 0, 0, 2, false},
		"other_path":                {one, []finding.Finding{otherPath}, 0, 0, 1, false},
		"two_findings_one_expected": {one, []finding.Finding{got("g1", 10, 12), got("g2", 11, 11)}, 1, 1, 0, true},
		"one_finding_two_expected":  {[]Expected{want("w1", 10, 12), want("w2", 14, 16)}, []finding.Finding{got("g1", 10, 16)}, 1, 0, 0, true},
		"other_category":            {one, []finding.Finding{otherCategory}, 1, 0, 0, false},
		"no_expected":               {nil, []finding.Finding{got("g1", 1, 1)}, 0, 0, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := Match(tc.want, tc.got)
			if o.Detected != tc.detected || o.Duplicates != tc.duplicates || o.FalsePositives != tc.falsePosit ||
				len(o.Matches) != o.Detected || len(o.Unmatched) != o.Duplicates+o.FalsePositives {
				t.Fatalf("outcome = %+v", o)
			}
			if o.Detected > 0 && o.Matches[0].CategoryMatch != tc.categoryMatch {
				t.Errorf("category_match = %v", o.Matches[0].CategoryMatch)
			}
		})
	}
}

func TestMatchPrefersBestOverlap(t *testing.T) {
	// 입력 순서대로 짝지으면 w1이 g1(겹침 5/15)을 먼저 가져간다.
	o := Match(
		[]Expected{want("w1", 10, 19), want("w2", 15, 24)},
		[]finding.Finding{got("g1", 15, 24), got("g2", 10, 19)},
	)
	pairs := map[string]string{}
	for _, m := range o.Matches {
		pairs[m.Expected] = m.Finding
	}
	if pairs["w1"] != "g2" || pairs["w2"] != "g1" {
		t.Errorf("pairs = %v", pairs)
	}
	// 겹친 줄 수가 아니라 비율이다. g1은 5줄 가운데 5줄, g2는 20줄 가운데 8줄이 겹친다.
	o = Match([]Expected{want("w1", 1, 8)}, []finding.Finding{got("g1", 1, 20), got("g2", 1, 5)})
	if o.Matches[0].Finding != "g2" {
		t.Errorf("matches = %+v", o.Matches)
	}
	// 비율이 같으면 앞의 지적이다.
	o = Match([]Expected{want("w1", 1, 2)}, []finding.Finding{got("g1", 1, 1), got("g2", 2, 2)})
	if o.Matches[0].Finding != "g1" {
		t.Errorf("matches = %+v", o.Matches)
	}
}

func TestCompare(t *testing.T) {
	runs := func(v ...int) []*int {
		out := make([]*int, len(v))
		for i := range v {
			out[i] = &v[i]
		}
		return out
	}
	for name, tc := range map[string]struct {
		a, b   []*int
		higher bool
		want   Comparison
	}{
		"touching_ranges":     {runs(1, 2), runs(2, 3), true, Overlap},
		"b_better":            {runs(0, 1), runs(2, 2), true, BBetter},
		"a_better":            {runs(3, 2), runs(1, 0), true, ABetter},
		"inside":              {runs(0, 3), runs(1, 2), true, Overlap},
		"same":                {runs(1, 1), runs(1, 1), true, Overlap},
		"fewer_is_better":     {runs(2, 3), runs(0, 1), false, BBetter},
		"more_false_is_worse": {runs(0, 1), runs(2, 3), false, ABetter},
		"failed_a":            {[]*int{nil, runs(1)[0]}, runs(2, 2), true, Undecidable},
		"failed_b":            {runs(0, 0), []*int{runs(2)[0], nil}, true, Undecidable},
		"no_runs":             {nil, runs(1), true, Undecidable},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Compare(tc.a, tc.b, tc.higher); got != tc.want {
				t.Errorf("Compare = %s, want %s", got, tc.want)
			}
		})
	}
}
