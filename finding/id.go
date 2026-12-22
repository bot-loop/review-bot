package finding

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// ID는 지적 id를 만든다. path·줄 범위·정규화한 본문의 sha256 앞 16자(16진)다.
// 정규화는 소문자로 바꾸고 공백 연속을 공백 하나로 합치는 것이다(바이트 기준, 유니코드 정규화 없음).
// sanitizedBody는 Sanitize를 거친 본문이어야 한다.
func ID(path string, start, end int, sanitizedBody string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(sanitizedBody)), " ")
	sum := sha256.Sum256([]byte(path + "\n" + strconv.Itoa(start) + "\n" + strconv.Itoa(end) + "\n" + norm))
	return hex.EncodeToString(sum[:])[:16]
}
