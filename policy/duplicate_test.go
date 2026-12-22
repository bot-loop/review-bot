package policy

import (
	"math"
	"testing"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/finding"
)

func item(path string, start, end int, body string) Item {
	return Item{Finding: finding.Finding{Path: path, StartLine: start, EndLine: end, Body: body}}
}

func TestSimilarity(t *testing.T) {
	cases := []struct {
		name, a, b string
		want       float64
	}{
		{"same", "nil check", "nil check", 1},
		{"case_and_punctuation", "Resp.Body, (닫음)", "resp body 닫음", 1},
		{"repeats_count_once", "a a a b", "a b b", 1},
		{"underscore_joins", "max_len", "max len", 0},
		{"digits", "줄 12", "줄 13", 1.0 / 3},
		{"no_tokens", "!?", "...", 0},
		{"one_empty", "", "a", 0},
		{"korean_one_word", "오류를 확인하지 않고 resp.Body를 닫습니다", "오류를 확인하지 않고 resp.Body를 읽습니다", 5.0 / 7},
		{"korean_particles", "nil 검사가 없어 응답이 비면 패닉이 납니다", "nil 검사 없이 응답을 쓰면 패닉이 발생합니다", 2.0 / 12},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Similarity(c.a, c.b); math.Abs(got-c.want) > 1e-9 {
				t.Errorf("Similarity(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
			}
		})
	}
}

func TestDuplicateBoundary(t *testing.T) {
	r := load(t, noSeverityRules, goodReview)
	cases := []struct {
		name, body, target string
		dup                bool
		similarity         float64
	}{
		{"three_of_five", "a b c d", "a b c e", true, 0.6},
		{"four_of_seven", "a b c d e", "a b c d f g", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ref, s, dup := r.DuplicateOf(item("x", 1, 1, c.body), []Target{{Ref: "comment:1", Path: "x", Start: 1, End: 1, Body: c.target}})
			if dup != c.dup || s != c.similarity || (ref == "comment:1") != c.dup {
				t.Errorf("DuplicateOf = %q, %v, %t", ref, s, dup)
			}
		})
	}
}

func TestDuplicateNeedsOverlap(t *testing.T) {
	r := load(t, noSeverityRules, goodReview)
	cases := []struct {
		name       string
		start, end int
		dup        bool
	}{
		{"last_line", 1, 5, true},
		{"first_line", 8, 12, true},
		{"inside", 6, 7, true},
		{"touches_before", 1, 4, false},
		{"touches_after", 9, 12, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, dup := r.DuplicateOf(item("x", c.start, c.end, "본문"), []Target{{Path: "x", Start: 5, End: 8, Body: "본문"}})
			if dup != c.dup {
				t.Errorf("dup = %t", dup)
			}
		})
	}
}

func TestDuplicateNeedsSamePath(t *testing.T) {
	r := load(t, noSeverityRules, goodReview)
	if ref, _, dup := r.DuplicateOf(item("a.go", 1, 1, "본문"), []Target{{Ref: "comment:1", Path: "b.go", Start: 1, End: 1, Body: "본문"}}); dup {
		t.Errorf("ref = %q", ref)
	}
}

func TestDuplicatePicksMostSimilar(t *testing.T) {
	r := load(t, noSeverityRules, goodReview)
	target := func(ref, body string) Target { return Target{Ref: ref, Path: "x", Start: 1, End: 1, Body: body} }
	it := item("x", 1, 1, "a b c d")
	ref, s, _ := r.DuplicateOf(it, []Target{target("comment:1", "a b c"), target("comment:2", "a b c d"), target("comment:3", "a b c d")})
	if ref != "comment:2" || s != 1 {
		t.Errorf("ref = %q, similarity = %v", ref, s)
	}
}

func TestDuplicateReasonMatchesRecord(t *testing.T) {
	if ReasonDuplicate != string(record.Duplicate) {
		t.Errorf("ReasonDuplicate = %q, record.Duplicate = %q", ReasonDuplicate, record.Duplicate)
	}
}
