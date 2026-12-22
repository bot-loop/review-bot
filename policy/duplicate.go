package policy

import (
	"strings"
	"unicode"

	"github.com/bot-loop/review-bot/verify"
)

// ReasonDuplicate는 중복이라 뺀 지적의 이유다. 값은 bot-record의 record.Duplicate와 같다.
const ReasonDuplicate = "duplicate"

// ReasonRefutedByTest는 테스트로 반증돼 뺀 지적의 이유다.
const ReasonRefutedByTest = string(verify.RefutedByTest)

// Withheld는 규칙으로 표시에서 뺀 지적이다.
type Withheld struct {
	Item
	Reason      string  `json:"withheld"`
	DuplicateOf string  `json:"duplicate_of,omitempty"` // comment:<댓글 id> 또는 finding:<지적 id>
	Similarity  float64 `json:"similarity,omitempty"`
}

// Target은 비교 대상이다. Ref는 comment:<id> 또는 finding:<id>.
type Target struct {
	Ref        string
	Path       string
	Start, End int
	Body       string
}

// Similarity는 두 본문의 토큰 집합의 Jaccard(교집합 / 합집합)다. 토큰이 하나도 없으면 0이다.
func Similarity(a, b string) float64 {
	x, y := tokens(a), tokens(b)
	common := 0
	for t := range x {
		if _, ok := y[t]; ok {
			common++
		}
	}
	union := len(x) + len(y) - common
	if union == 0 {
		return 0
	}
	return float64(common) / float64(union)
}

// tokens는 소문자로 바꾼 본문을 글자·숫자·'_'가 아닌 문자에서 나눈 집합이다.
func tokens(s string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, t := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) {
		out[t] = struct{}{}
	}
	return out
}

// DuplicateOf는 경로가 같고 줄이 겹치며 본문 유사도가 문턱 이상인 대상 가운데
// 유사도가 가장 높은 것을 고른다. 같으면 앞의 것이다.
func (r Rules) DuplicateOf(it Item, targets []Target) (ref string, similarity float64, dup bool) {
	for _, t := range targets {
		if t.Path != it.Path || it.StartLine > t.End || t.Start > it.EndLine {
			continue
		}
		if s := Similarity(it.Body, t.Body); s >= r.similarityAtLeast && s > similarity {
			ref, similarity, dup = t.Ref, s, true
		}
	}
	return ref, similarity, dup
}
