package finding

import (
	"strings"
	"testing"
)

// 오류는 CI 로그에 남는다. 위치와 종류만 정확히 적는지 본다.
func TestErrorsOmitInput(t *testing.T) {
	const secret = "sk-fake-1\x1b[31m"
	_, err := ParseDiff(strings.NewReader("diff --git a/x b/x\n--- a/x\n+++ " + secret + "\n"))
	if want := "diff 형식 오류: 3번째 줄 +++ 경로를 지원하지 않는다"; err == nil || err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
	_, err = DecodeFile(strings.NewReader(`{"sk-fake-1":[]}`))
	if want := "지적 파일 해석 실패: 16번째 바이트 앞: 모르는 필드나 읽을 수 없는 값이 있다"; err == nil || err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}
