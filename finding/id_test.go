package finding

import "testing"

func TestID(t *testing.T) {
	base := ID("a.go", 3, 5, "본문 하나")
	if len(base) != 16 {
		t.Fatalf("id = %q", base)
	}
	same := map[string]string{
		"같은 입력":    ID("a.go", 3, 5, "본문 하나"),
		"공백만 다름":   ID("a.go", 3, 5, "  본문   하나\n"),
		"대소문자만 다름": ID("a.go", 3, 5, "본문 하나"),
	}
	for name, got := range same {
		if got != base {
			t.Errorf("%s: %s != %s", name, got, base)
		}
	}
	if ID("a.go", 1, 1, "Hello  World") != ID("a.go", 1, 1, "hello world") {
		t.Error("대소문자·공백만 다르면 같은 id여야 한다")
	}
	diff := map[string]string{
		"시작 줄":  ID("a.go", 4, 5, "본문 하나"),
		"끝 줄":   ID("a.go", 3, 6, "본문 하나"),
		"경로":    ID("b.go", 3, 5, "본문 하나"),
		"본문":    ID("a.go", 3, 5, "본문 둘"),
		"문장 부호": ID("a.go", 3, 5, "본문 하나."),
	}
	for name, got := range diff {
		if got == base {
			t.Errorf("%s가 달라도 id가 같다", name)
		}
	}
	// 필드 경계가 섞이지 않는다: 줄 번호 숫자가 본문·경로로 넘어가도 달라야 한다.
	if ID("a.go", 1, 23, "x") == ID("a.go", 12, 3, "x") {
		t.Error("줄 번호 경계가 섞였다")
	}
}
