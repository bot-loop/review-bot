package finding

import (
	"regexp"
	"strings"
)

// maskedSecret에는 대괄호와 괄호를 쓰지 않는다. 앞뒤 글자와 붙어 링크 문법이 될 수 있다.
const maskedSecret = "{비밀값 가림}"

// secretRules는 위에서부터 차례로 적용한다.
var secretRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	// PEM 개인 키. 끝 줄이 없으면 글의 끝까지 가린다.
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`), maskedSecret},
	// GitHub 토큰. ghs_ 토큰은 점이 든 새 형식도 있다.
	{regexp.MustCompile(`\bgh[opusr]_[A-Za-z0-9_.-]{20,}`), maskedSecret},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`), maskedSecret},
	// AWS 액세스 키 ID
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`), maskedSecret},
	// Slack 토큰
	{regexp.MustCompile(`\bx(?:ox[a-z]|app)-[A-Za-z0-9-]{10,}`), maskedSecret},
	// sk-로 시작하는 모델 제공자 키
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`), maskedSecret},
	// JWT
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)?`), maskedSecret},
	// URL의 사용자 정보. Sanitize를 거치면 @가 ＠다.
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/:@＠]*:[^\s/@＠]+([@＠])`), "${1}" + maskedSecret + "${2}"},
}

// secretName은 값을 가릴 이름이다.
const secretName = `(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)[A-Za-z0-9_-]*`

// namedSecretRe는 이름 뒤의 값과 Bearer 값이다. 첫 묶음은 남길 이름, 둘째 묶음은 값이다.
var namedSecretRe = regexp.MustCompile(`(?i)(` + secretName + `["'\x60]?\s*[=:]\s*["'\x60]?|\bbearer\s+)([!#-&(-_a-~]{8,})`)

// trailingNameRe는 값으로 잡힌 글의 끝에 있는 이름이다. `token: password: <값>`에서 `password:`가 값으로 잡힌다.
var trailingNameRe = regexp.MustCompile(`(?i)(?:` + secretName + `[=:]?|\bbearer)$`)

// MaskSecrets는 형식으로 알아볼 수 있는 비밀값을 {비밀값 가림}으로 바꾼다. changed는 바뀌었는지다.
// Sanitize 뒤에 부른다. Sanitize가 링크 문법을 지우며 끊어진 토큰을 이어 붙일 수 있다.
func MaskSecrets(s string) (out string, changed bool) {
	out = s
	for _, rule := range secretRules {
		out = rule.re.ReplaceAllString(out, rule.repl)
	}
	out = maskNamedSecrets(out)
	return out, out != s
}

// maskNamedSecrets는 이름 뒤의 값을 가린다. 값의 끝이 또 이름이면 그 이름부터 다시 찾는다.
func maskNamedSecrets(s string) string {
	var b strings.Builder
	written, from := 0, 0 // 결과에 옮긴 자리, 다음에 찾을 자리
	for {
		loc := namedSecretRe.FindStringSubmatchIndex(s[from:])
		if loc == nil {
			break
		}
		start, end := from+loc[4], from+loc[5]
		value := s[start:end]
		if hasLetterAndDigit(value) { // 아니면 `secret: rotation-policy` 같은 평범한 글
			b.WriteString(s[written:start])
			b.WriteString(maskedSecret)
			written = end
		}
		from = end
		if name := trailingNameRe.FindStringIndex(value); name != nil {
			from = start + name[0]
		}
	}
	b.WriteString(s[written:])
	return b.String()
}

func hasLetterAndDigit(s string) bool {
	return strings.ContainsAny(s, "0123456789") &&
		strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
}
