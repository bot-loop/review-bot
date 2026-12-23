package policy

import "testing"

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"a.go", "a.go", true},
		{"a.go", "x/a.go", false},
		{"*.go", "a.go", true},
		{"*.go", "x/a.go", false},
		{"**/*.go", "a.go", true},
		{"**/*.go", "x/y/a.go", true},
		{"docs/**", "docs", true},
		{"docs/**", "docs/a/b", true},
		{"docs/**", "docsx/a", false},
		{"docs/**", "x/docs/a", false},
		{"**/testdata/**", "testdata/a", true},
		{"**/testdata/**", "x/testdata/y/z", true},
		{"**/testdata/**", "x/testdata_old/a", false},
		{"a/**/b/**/c", "a/b/c", true},
		{"a/**/b/**/c", "a/x/b/y/b/z/c", true},
		{"a/**/b/**/c", "a/x/c", false},
		{"**/a/b", "a/a/b", true},
		{"**/a/b", "a/b/a", false},
		{"Docs/**", "docs/a", false},
		{"**", "a/b/c", true},
		{"a/?/[bc]", "a/x/c", true},
		{"a/?/[bc]", "a/x/d", false},
	}
	for _, c := range cases {
		segs, err := compileGlob(c.pattern)
		if err != nil {
			t.Fatalf("%s: %v", c.pattern, err)
		}
		if got := matchGlob(segs, c.path); got != c.want {
			t.Errorf("matchGlob(%q, %q) = %t", c.pattern, c.path, got)
		}
	}
}

func TestGlobRejectsBadPattern(t *testing.T) {
	for _, pattern := range []string{"", "a/", "/a", "a//b", "[", "a[", "[]a]", `a\`, `ok/b\`, "ok/["} {
		if _, err := compileGlob(pattern); err == nil {
			t.Errorf("%q: 오류여야 한다", pattern)
		}
	}
}
