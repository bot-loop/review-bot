package finding

import (
	"regexp"
	"strings"
)

// Sanitize가 changed에 담는 값.
const (
	SanitizedMention = "mention"
	SanitizedImage   = "image"
	SanitizedLink    = "link"
	SanitizedHTML    = "html"
)

var (
	imageInlineRe = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	imageRefRe    = regexp.MustCompile(`!\[([^\]]*)\]\[[^\]]*\]`)
	linkInlineRe  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	linkRefRe     = regexp.MustCompile(`\[([^\]]*)\]\[[^\]]*\]`)
	refDefRe      = regexp.MustCompile(`(?m)^[ \t]*\[[^\]]+\]:\s*\S+.*(?:\n|$)`)
	bareURLRe     = regexp.MustCompile(`(?i)(?:https?://|www\.)\S*`)
	// 위 규칙이 못 잡는 중첩·이스케이프·인용 안의 링크 문법(`[a [b]](/x)`, `> [x]: //e.x`)은
	// `]` 바로 뒤의 `(`·`[`·`:`를 끊어 막는다. 링크·이미지·참조 정의는 모두 이 셋 중 하나가 필요하다.
	linkSyntaxRe = regexp.MustCompile(`\]([(\[:])`)
	// 문자 참조. &#64;·&commat;처럼 @나 URL 글자로 풀리는 것을 글자 그대로 보이게 한다.
	entityRe = regexp.MustCompile(`&(#[0-9]+|#[xX][0-9a-fA-F]+|[A-Za-z][A-Za-z0-9]*);`)
)

// maxSanitizePasses는 더 바뀌지 않을 때까지 되풀이하는 최대 횟수다.
// 한 번의 결과가 새 링크 문법을 만들 수 있어(`![x](u)(v)`) 되풀이하지만, 안전은 한 번만 돌려도 성립한다.
const maxSanitizePasses = 8

// Sanitize는 모델이 쓴 글에서 멘션·이미지·링크·HTML을 글자로만 남긴다.
// 코드 블록 안팎을 가리지 않는다(닫히지 않은 백틱으로 피하는 길을 없애려는 것).
// changed는 실제로 바꾼 종류를 mention, image, link, html 순으로 돌려준다.
func Sanitize(s string) (out string, changed []string) {
	var fl flags
	for i := 0; i < maxSanitizePasses; i++ {
		next := fl.pass(s)
		if next == s {
			break
		}
		s = next
	}
	return s, fl.names()
}

type flags struct{ mention, image, link, html bool }

func (fl *flags) names() []string {
	var out []string
	for _, c := range []struct {
		on   bool
		name string
	}{{fl.mention, SanitizedMention}, {fl.image, SanitizedImage}, {fl.link, SanitizedLink}, {fl.html, SanitizedHTML}} {
		if c.on {
			out = append(out, c.name)
		}
	}
	return out
}

// pass는 규칙을 한 번씩 적용한다. 앞 규칙이 지운 글자가 뒤 규칙에 걸리는 글자를 만들 수 있어,
// 글자를 지우는 규칙(이미지·링크)을 먼저, 글자만 바꾸는 규칙(문자 참조·멘션)을 마지막에 둔다.
func (fl *flags) pass(s string) string {
	s = fl.step(&fl.html, s, func(s string) string { return strings.ReplaceAll(s, "<", "&lt;") })
	s = fl.step(&fl.image, s, func(s string) string {
		s = imageInlineRe.ReplaceAllString(s, "[이미지 제거: $1]")
		return imageRefRe.ReplaceAllString(s, "[이미지 제거: $1]")
	})
	s = fl.step(&fl.link, s, func(s string) string {
		s = refDefRe.ReplaceAllString(s, "")
		s = linkInlineRe.ReplaceAllString(s, "$1")
		s = linkRefRe.ReplaceAllString(s, "$1")
		s = linkSyntaxRe.ReplaceAllString(s, "］$1")
		return bareURLRe.ReplaceAllString(s, "[링크 제거]")
	})
	s = fl.step(&fl.html, s, func(s string) string {
		return entityRe.ReplaceAllStringFunc(s, func(m string) string {
			switch strings.ToLower(m) {
			case "&lt;", "&gt;", "&amp;":
				return m
			}
			return "&amp;" + m[1:]
		})
	})
	return fl.step(&fl.mention, s, func(s string) string { return strings.ReplaceAll(s, "@", "＠") })
}

// step은 f를 적용하고 문자열이 바뀌었으면 *on을 켠다.
func (fl *flags) step(on *bool, s string, f func(string) string) string {
	out := f(s)
	if out != s {
		*on = true
	}
	return out
}
