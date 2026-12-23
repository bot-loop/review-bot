package finding

import (
	"strings"
	"testing"
)

// 비밀값 모양의 글은 조각을 이어 붙여 만든다. 저장소의 비밀값 검사에 걸리지 않게 한다.
var (
	fakeBody   = strings.Repeat("a1B2", 9)
	fakeGitHub = "gh" + "p_" + fakeBody
	pemBegin   = "-----BEGIN " + "RSA PRIVATE KEY-----"
	pemEnd     = "-----END " + "RSA PRIVATE KEY-----"
)

func TestMaskSecrets(t *testing.T) {
	const mask = "{비밀값 가림}"
	for name, tc := range map[string]struct{ in, want string }{
		"pem":                  {"앞 " + pemBegin + "\nMIIB\nabcd\n" + pemEnd + " 뒤", "앞 " + mask + " 뒤"},
		"pem_plain":            {"-----BEGIN " + "PRIVATE KEY-----\nMIIB\n-----END " + "PRIVATE KEY-----", mask},
		"pem_without_end":      {"앞 " + pemBegin + "\nMIIB\nabcd", "앞 " + mask},
		"github":               {"값은 " + fakeGitHub + " 임", "값은 " + mask + " 임"},
		"github_server_dotted": {"gh" + "s_12345_" + fakeBody + "." + fakeBody, mask},
		"github_fine_grained":  {"github" + "_pat_" + fakeBody, mask},
		"aws":                  {"AK" + "IA" + strings.Repeat("Q7", 8) + ", AS" + "IA" + strings.Repeat("Q7", 8), mask + ", " + mask},
		"slack":                {"xox" + "b-1234567890-abc 와 xa" + "pp-1-A0123456789", mask + " 와 " + mask},
		"sk":                   {"s" + "k-proj-" + fakeBody, mask},
		"jwt":                  {"ey" + "JhbGciOiJI.ey" + "JzdWIiOiIx.c2lnbmF0dXJl", mask},
		"url":                  {"postgres://app:hunter@db:5432/x", "postgres://" + mask + "@db:5432/x"},
		"url_sanitized":        {"postgres://app:hunter＠db:5432/x", "postgres://" + mask + "＠db:5432/x"},
		"name_password":        {"DB_PASSWORD=hunter2hunter2", "DB_PASSWORD=" + mask},
		"name_quoted":          {`{"api_key": "abcd1234efgh"}`, `{"api_key": "` + mask + `"}`},
		"name_backtick":        {"`access-key`: `abcd1234efgh`", "`access-key`: `" + mask + "`"},
		"bearer":               {"Authorization: Bearer abcd1234efgh", "Authorization: Bearer " + mask},
	} {
		t.Run(name, func(t *testing.T) {
			got, changed := MaskSecrets(tc.in)
			if got != tc.want || !changed {
				t.Errorf("MaskSecrets = %q changed=%v, want %q", got, changed, tc.want)
			}
			if again, changed := MaskSecrets(got); again != got || changed {
				t.Errorf("다시 돌리면 바뀐다: %q", again)
			}
		})
	}
}

func TestMaskSecretsKeepsPlainText(t *testing.T) {
	for _, in := range []string{
		"",
		"서명 키를 두는 곳만 있고 교체하는 방법이 없습니다.",
		"token: 만료 시간을 적지 않음",
		"secret: rotation-policy",
		"access_key: 20261201",
		"password: a1",
		"sk-로 시작하는 키와 ghp_ 토큰",
		"https://db.example:5432/a@b",
	} {
		if got, changed := MaskSecrets(in); got != in || changed {
			t.Errorf("MaskSecrets(%q) = %q changed=%v", in, got, changed)
		}
	}
}

// 가린 자리가 앞뒤 글자와 붙어 링크 문법이 되면 Sanitize를 다시 돌렸을 때 바뀐다.
func TestMaskSecretsKeepsSanitized(t *testing.T) {
	for _, in := range []string{
		fakeGitHub + "(x)",
		"[a]" + fakeGitHub,
		"[" + fakeGitHub + "] (x)",
		"!" + fakeGitHub + "(x)",
		fakeGitHub + ": x",
		"password=abcd1234efgh" + `"(x)`,
		"postgres://app:hunter@db(x)",
		pemBegin + pemEnd + "(x)",
	} {
		clean, _ := Sanitize(in)
		masked, changed := MaskSecrets(clean)
		if !changed {
			t.Errorf("%q: 가리지 않았다", in)
		}
		assertSafe(t, in, masked)
	}
}
