package finding

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var sanitizeCases = []struct {
	name        string
	in          string
	want        string
	wantChanged []string
}{
	{"멘션", "@octocat 확인", "＠octocat 확인", []string{"mention"}},
	{"팀 멘션", "@org/team", "＠org/team", []string{"mention"}},
	{"줄 처음 멘션", "첫 줄\n@octocat", "첫 줄\n＠octocat", []string{"mention"}},
	{"이미지", "![x](https://e.x/a.png)", "[이미지 제거: x]", []string{"image"}},
	{"참조 이미지", "![x][1]", "[이미지 제거: x]", []string{"image"}},
	{"빈 alt 이미지", "![](https://e.x/a.png)", "[이미지 제거: ]", []string{"image"}},
	{"링크", "[여기](https://e.x)", "여기", []string{"link"}},
	{"참조 링크", "[a][1]\n[1]: https://e.x", "a\n", []string{"link"}},
	{"맨 URL", "see https://e.x/p", "see [링크 제거]", []string{"link"}},
	{"대문자 URL", "see HTTPS://E.X/p", "see [링크 제거]", []string{"link"}},
	{"http", "http://e.x", "[링크 제거]", []string{"link"}},
	{"www", "www.e.x", "[링크 제거]", []string{"link"}},
	{"링크 글자가 URL", "[https://e.x](https://e.x)", "[링크 제거]", []string{"link"}},
	{"HTML", "<img src=x>", "&lt;img src=x>", []string{"html"}},
	{"자동 링크", "<https://e.x>", "&lt;[링크 제거]", []string{"link", "html"}},
	{"HTML 주석", "<!-- x -->", "&lt;!-- x -->", []string{"html"}},
	{"코드 블록 안", "```\n@x https://e.x\n```", "```\n＠x [링크 제거]\n```", []string{"mention", "link"}},
	{"닫히지 않은 백틱", "`@x", "`＠x", []string{"mention"}},
	{"닫히지 않은 코드 블록의 URL", "```go\nhttps://e.x", "```go\n[링크 제거]", []string{"link"}},
	{"백틱 안 이미지", "`![x](https://e.x)`", "`[이미지 제거: x]`", []string{"image"}},
	{"문자 참조 @", "&#64;octocat", "&amp;#64;octocat", []string{"html"}},
	{"16진 문자 참조 @", "&#x40;octocat", "&amp;#x40;octocat", []string{"html"}},
	{"대문자 16진 문자 참조", "&#X00040;octocat", "&amp;#X00040;octocat", []string{"html"}},
	{"이름 문자 참조 @", "&commat;octocat", "&amp;commat;octocat", []string{"html"}},
	{"문자 참조로 쓴 URL", "&#104;ttps&colon;//e.x", "&amp;#104;ttps&amp;colon;//e.x", []string{"html"}},
	{"문자 참조로 쓴 <", "&#60;img>", "&amp;#60;img>", []string{"html"}},
	{"그대로 두는 문자 참조", "a &lt; b &amp; c &gt; d", "a &lt; b &amp; c &gt; d", nil},
	{"문자 참조 아닌 &", "a && b; &x", "a && b; &x", nil},
	{"링크가 만든 URL", "ht[](y)tps://e.x", "[링크 제거]", []string{"link"}},
	{"링크가 만든 멘션", "[](y)@x", "＠x", []string{"mention", "link"}},
	{"중첩 링크", "[보기 [1]](//e.x/p)", "[보기 [1]］(//e.x/p)", []string{"link"}},
	{"중첩 링크의 상대 경로", "[a [b]](/evil)", "[a [b]］(/evil)", []string{"link"}},
	{"인용 안 참조 정의", "> [x]: //e.x\n\n[x]", "> [x］: //e.x\n\n[x]", []string{"link"}},
	{"이스케이프한 참조 정의", "[a\\]b]: //e.x\n[a\\]b]", "[a\\]b］: //e.x\n[a\\]b]", []string{"link"}},
	{"참조 정의가 다음 줄에", "[x]:\n//e.x\n[x]", "[x]", []string{"link"}},
	{"짝이 안 맞는 이미지", "![[x](y)a](z)", "[이미지 제거: [x]a］(z)", []string{"image", "link"}},
	{"이미지 뒤 링크", "![x](u)(v)", "이미지 제거: x", []string{"image", "link"}},
	{"URL 치환이 만든 링크 문법", "]http://e.x", "］[링크 제거]", []string{"link"}},
	{"그대로", "nil 검사 빠짐", "nil 검사 빠짐", nil},
	{"빈 문자열", "", "", nil},
	{"전각 골뱅이는 그대로", "＠octocat", "＠octocat", nil},
	{"참조 정의만 있는 줄", "앞\n  [1]: https://e.x \"제목\"\n뒤", "앞\n뒤", []string{"link"}},
}

func TestSanitize(t *testing.T) {
	for _, tc := range sanitizeCases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := Sanitize(tc.in)
			if got != tc.want {
				t.Errorf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !reflect.DeepEqual(changed, tc.wantChanged) {
				t.Errorf("changed = %v, want %v", changed, tc.wantChanged)
			}
		})
	}
}

var (
	unsafeRe = regexp.MustCompile(`(?i)<|@|https?://|www\.|\][(\[:]|&#[0-9]+;|&#x[0-9a-f]+;|&[a-z][a-z0-9]*;`)
	okEntity = regexp.MustCompile(`(?i)&(lt|gt|amp);`)
)

// assertSafe는 Sanitize 결과에 알림·원격 로딩·HTML을 일으킬 글자가 남지 않았는지 본다.
func assertSafe(t *testing.T, in, out string) {
	t.Helper()
	probe := okEntity.ReplaceAllString(out, "\x01")
	if loc := unsafeRe.FindStringIndex(probe); loc != nil {
		t.Errorf("Sanitize(%q) = %q: 위험한 조각 %q가 남았다", in, out, probe[loc[0]:loc[1]])
	}
	again, _ := Sanitize(out)
	if again != out {
		t.Errorf("멱등 아님: Sanitize(%q) = %q, 다시 돌리면 %q", in, out, again)
	}
}

func TestSanitizeIdempotentAndSafe(t *testing.T) {
	for _, tc := range sanitizeCases {
		t.Run(tc.name, func(t *testing.T) {
			out, _ := Sanitize(tc.in)
			assertSafe(t, tc.in, out)
		})
	}
}

// 닫히지 않은 백틱·중첩·분할·문자 참조로 규칙을 피하려는 입력.
var hostileInputs = []string{
	"`@octocat",
	"``` \n@octocat\nhttps://e.x\n![i](https://e.x/i.png)",
	"`` ` @octocat",
	"@\u200boctocat",
	"@@octocat",
	"＠octocat @octocat",
	"&#64;octocat &#x40;octocat &#X40; &commat;octocat &#00064;octocat",
	"&amp;#64;octocat",
	"&#x3C;img src=x onerror=1&#x3E;",
	"<details><summary>x</summary>@octocat</details>",
	"<a href=\"https://e.x\">x</a>",
	"<!--\n@octocat\n-->",
	"[x](https://e.x \"title\")",
	"[x]( https://e.x )",
	"[x](<https://e.x>)",
	"[x][ref]\n\n[ref]: <https://e.x>",
	"[ref]:https://e.x",
	"h\u200bttps://e.x",
	"https://e.x https://e.y www.e.z HTTP://E.X",
	"ht[](a)tps://e.x",
	"![[x](y)a](z)",
	"![![x](y)](z)",
	"![x](y",
	"[x](y",
	"[x]\n(y)",
	"![x]\n(y)",
	strings.Repeat("![[", 30) + "x" + strings.Repeat("](y)](z)", 30),
	strings.Repeat("![", 200) + "x" + strings.Repeat("](u)", 200),
	strings.Repeat("[", 500) + strings.Repeat("](u)", 500),
	"![a][b]![c][d]",
	"\x00@\x00octocat",
}

func TestSanitizeHostileInputs(t *testing.T) {
	for _, in := range hostileInputs {
		out, _ := Sanitize(in)
		assertSafe(t, in, out)
	}
}

func TestSanitizeDeepNestingStaysSafe(t *testing.T) {
	// 되풀이 한도보다 깊게 중첩해도 링크·이미지 문법이 남지 않는다.
	for _, n := range []int{1, 2, 3, 9, 50, 500} {
		in := strings.Repeat("![", n) + "x" + strings.Repeat("](u)", n)
		out, changed := Sanitize(in)
		if loc := unsafeRe.FindStringIndex(out); loc != nil {
			t.Errorf("n=%d: 위험한 조각이 남았다: %q", n, out[loc[0]:min(len(out), loc[1]+20)])
		}
		if len(changed) == 0 {
			t.Errorf("n=%d: changed가 비었다", n)
		}
	}
}

func FuzzSanitize(f *testing.F) {
	for _, tc := range sanitizeCases {
		f.Add(tc.in)
	}
	for _, in := range hostileInputs {
		f.Add(in)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out, _ := Sanitize(in)
		assertSafe(t, in, out)
	})
}
