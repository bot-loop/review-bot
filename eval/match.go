package eval

import (
	"cmp"
	"slices"

	"github.com/bot-loop/review-bot/finding"
)

// Matched는 기대 지적 하나와 짝이 된 봇 지적이다.
type Matched struct {
	Expected      string `json:"expected"`
	Finding       string `json:"finding"`
	StartLine     int    `json:"start_line"`
	EndLine       int    `json:"end_line"`
	CategoryMatch bool   `json:"category_match"`
}

// Unmatched는 짝이 없는 봇 지적이다. 모델이 쓴 본문은 담지 않는다.
type Unmatched struct {
	Finding   string `json:"finding"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Category  string `json:"category"`
}

// Outcome은 대조 한 번의 결과다. FalsePositives에는 사람이 적지 않은 진짜 결함도 들어간다.
type Outcome struct {
	Matches        []Matched
	Unmatched      []Unmatched
	Detected       int
	Duplicates     int
	FalsePositives int
}

// pair는 경로가 같고 줄이 겹치는 (기대 지적, 봇 지적)이다.
type pair struct{ want, got, shared, union int }

// Match는 기대 지적 하나에 봇 지적 하나를 겹침 비율이 큰 순서로 짝짓는다. 분류는 짝을 정하는 데 쓰지 않는다.
func Match(want []Expected, got []finding.Finding) Outcome {
	var pairs []pair
	overlapping := make([]bool, len(got))
	for i, w := range want {
		for j, g := range got {
			shared := min(w.EndLine, g.EndLine) - max(w.StartLine, g.StartLine) + 1
			if w.Path != g.Path || shared < 1 {
				continue
			}
			overlapping[j] = true
			union := (w.EndLine - w.StartLine + 1) + (g.EndLine - g.StartLine + 1) - shared
			pairs = append(pairs, pair{want: i, got: j, shared: shared, union: union})
		}
	}
	// 비율은 곱해서 견준다. 같으면 만든 순서(기대 지적, 봇 지적)가 남는다.
	slices.SortStableFunc(pairs, func(a, b pair) int { return cmp.Compare(b.shared*a.union, a.shared*b.union) })

	out := Outcome{Matches: []Matched{}, Unmatched: []Unmatched{}}
	wantUsed, gotUsed := make([]bool, len(want)), make([]bool, len(got))
	for _, p := range pairs {
		if wantUsed[p.want] || gotUsed[p.got] {
			continue
		}
		wantUsed[p.want], gotUsed[p.got] = true, true
		w, g := want[p.want], got[p.got]
		out.Matches = append(out.Matches, Matched{
			Expected: w.ID, Finding: g.ID, StartLine: g.StartLine, EndLine: g.EndLine, CategoryMatch: w.Category == g.Category,
		})
	}
	out.Detected = len(out.Matches)
	for j, g := range got {
		if gotUsed[j] {
			continue
		}
		out.Unmatched = append(out.Unmatched, Unmatched{
			Finding: g.ID, Path: g.Path, StartLine: g.StartLine, EndLine: g.EndLine, Category: g.Category,
		})
		if overlapping[j] {
			out.Duplicates++
		} else {
			out.FalsePositives++
		}
	}
	return out
}

// Comparison은 사례 하나에서 두 설정의 회차 범위를 견준 값이다.
type Comparison string

// Comparison 값.
const (
	Undecidable Comparison = "undecidable"
	BBetter     Comparison = "b_better"
	ABetter     Comparison = "a_better"
	Overlap     Comparison = "overlap"
)

// comparisons는 보고에 적는 순서다.
var comparisons = []Comparison{BBetter, ABetter, Overlap, Undecidable}

// Compare는 한쪽의 가장 나쁜 회차가 다른 쪽의 가장 좋은 회차보다 나을 때만 그쪽이 낫다고 한다.
// nil은 실패한 회차다.
func Compare(a, b []*int, higherIsBetter bool) Comparison {
	aLow, aHigh, aOK := bounds(a)
	bLow, bHigh, bOK := bounds(b)
	if !aOK || !bOK {
		return Undecidable
	}
	above, below := bLow > aHigh, aLow > bHigh // B 전부가 A보다 크다, 작다
	if !higherIsBetter {
		above, below = below, above
	}
	switch {
	case above:
		return BBetter
	case below:
		return ABetter
	}
	return Overlap
}

// bounds는 회차가 없거나 실패한 회차가 있으면 ok가 false다.
func bounds(runs []*int) (low, high int, ok bool) {
	for i, v := range runs {
		if v == nil {
			return 0, 0, false
		}
		if i == 0 {
			low, high = *v, *v
		}
		low, high = min(low, *v), max(high, *v)
	}
	return low, high, len(runs) > 0
}
