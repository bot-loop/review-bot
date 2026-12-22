package finding

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

func parse(t *testing.T, s string) Diff {
	t.Helper()
	d, err := ParseDiff(strings.NewReader(s))
	if err != nil {
		t.Fatalf("ParseDiff: %v", err)
	}
	return d
}

func addedLines(f *FileDiff) []int {
	var out []int
	for n := range f.Added {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

const fileHead = "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n"

func TestParseDiffBasic(t *testing.T) {
	d := loadBasicDiff(t)
	var paths []string
	for p := range d {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	want := []string{"app/main.go", "app/new.go", "assets/logo.png", "docs/manual.txt"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	main := d["app/main.go"]
	if !reflect.DeepEqual(main.Hunks, []Hunk{{1, 8}, {25, 31}}) {
		t.Errorf("main hunks = %v", main.Hunks)
	}
	if got := addedLines(main); !reflect.DeepEqual(got, []int{3, 5, 28}) {
		t.Errorf("main added = %v", got)
	}
	if got := d["app/new.go"].Hunks; !reflect.DeepEqual(got, []Hunk{{1, 3}}) {
		t.Errorf("new hunks = %v", got)
	}
	if got := d["docs/manual.txt"]; !reflect.DeepEqual(got.Hunks, []Hunk{{3, 9}}) || !reflect.DeepEqual(addedLines(got), []int{6}) {
		t.Errorf("manual = %+v", got)
	}
	if got := d["assets/logo.png"]; got == nil || len(got.Hunks) != 0 {
		t.Errorf("binary = %+v", got)
	}
	if d["app/main.go"].Path != "app/main.go" {
		t.Errorf("Path = %q", d["app/main.go"].Path)
	}
}

func TestParseDiffLineNumbers(t *testing.T) {
	in := fileHead + "@@ -10,6 +20,6 @@ func f()\n" +
		" c1\n" + // 20
		"-d1\n" +
		"+a1\n" + // 21
		"+a2\n" + // 22
		" c2\n" + // 23
		"-d2\n" +
		"-d3\n" +
		"+a3\n" + // 24
		" c3\n" // 25
	d := parse(t, in)
	f := d["x.go"]
	if got := addedLines(f); !reflect.DeepEqual(got, []int{21, 22, 24}) {
		t.Errorf("added = %v", got)
	}
	if !reflect.DeepEqual(f.Hunks, []Hunk{{20, 25}}) {
		t.Errorf("hunks = %v", f.Hunks)
	}
}

func TestParseDiffHunkVariants(t *testing.T) {
	t.Run("길이 생략", func(t *testing.T) {
		d := parse(t, fileHead+"@@ -5 +5 @@\n-a\n+b\n")
		if got := d["x.go"]; !reflect.DeepEqual(got.Hunks, []Hunk{{5, 5}}) || !got.Added[5] {
			t.Errorf("%+v", got)
		}
	})
	t.Run("길이 0 hunk는 넣지 않는다", func(t *testing.T) {
		d := parse(t, fileHead+"@@ -3,2 +2,0 @@\n-a\n-b\n")
		got := d["x.go"]
		if got == nil || len(got.Hunks) != 0 || len(got.Added) != 0 {
			t.Errorf("%+v", got)
		}
	})
	t.Run("No newline 줄", func(t *testing.T) {
		d := parse(t, fileHead+"@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n")
		got := d["x.go"]
		if !reflect.DeepEqual(got.Hunks, []Hunk{{1, 2}}) || !reflect.DeepEqual(addedLines(got), []int{2}) {
			t.Errorf("%+v", got)
		}
	})
	t.Run("CRLF", func(t *testing.T) {
		d := parse(t, strings.ReplaceAll(fileHead+"@@ -1 +1 @@\n-a\n+b\n", "\n", "\r\n"))
		if got := d["x.go"]; got == nil || !got.Added[1] {
			t.Errorf("%+v", got)
		}
	})
	t.Run("같은 파일 hunk 여러 개", func(t *testing.T) {
		d := parse(t, fileHead+"@@ -1 +1 @@\n-a\n+b\n@@ -9 +9 @@\n-a\n+b\n")
		if got := d["x.go"].Hunks; !reflect.DeepEqual(got, []Hunk{{1, 1}, {9, 9}}) {
			t.Errorf("%v", got)
		}
	})
}

func TestParseDiffMultipleFilesAndPreamble(t *testing.T) {
	in := "From abc Mon Sep 17 00:00:00 2001\nSubject: x\n\n" + fileHead + "@@ -1 +1 @@\n-a\n+b\n" +
		"diff --git a/y.go b/y.go\n--- a/y.go\n+++ b/y.go\n@@ -2 +2 @@\n-a\n+b\n"
	d := parse(t, in)
	if len(d) != 2 || !d["x.go"].Added[1] || !d["y.go"].Added[2] {
		t.Errorf("%+v", d)
	}
}

func TestParseDiffQuotedPathIsSkipped(t *testing.T) {
	in := "diff --git \"a/\\355\\225\\234.go\" \"b/\\355\\225\\234.go\"\n--- \"a/\\355\\225\\234.go\"\n+++ \"b/\\355\\225\\234.go\"\n@@ -1 +1 @@\n-a\n+b\n" +
		fileHead + "@@ -1 +1 @@\n-a\n+b\n"
	d := parse(t, in)
	if len(d) != 1 || d["x.go"] == nil {
		t.Errorf("따옴표 경로는 건너뛰고 나머지는 읽어야 한다: %+v", d)
	}
}

func TestParseDiffQuotedRenameIsSkipped(t *testing.T) {
	in := "diff --git a/x.go \"b/\\355.go\"\nsimilarity index 90%\nrename from x.go\nrename to \"\\355.go\"\n--- a/x.go\n+++ \"b/\\355.go\"\n@@ -1 +1 @@\n-a\n+b\n"
	if d := parse(t, in); len(d) != 0 {
		t.Errorf("%+v", d)
	}
}

func TestParseDiffHunkBodyLooksLikeHeaders(t *testing.T) {
	// 추가·삭제된 줄의 내용이 diff 헤더처럼 생겨도 본문으로만 읽는다(헤더 길이로 센다).
	in := fileHead + "@@ -1,2 +1,4 @@\n" +
		"+diff --git a/evil.go b/evil.go\n" +
		"+++ b/evil.go\n" +
		"+@@ -1 +1 @@\n" +
		"--- a/evil.go\n" +
		" tail\n" +
		"+x\n"
	d := parse(t, strings.Replace(in, "@@ -1,2 +1,4 @@", "@@ -1,2 +1,5 @@", 1))
	if len(d) != 1 || d["evil.go"] != nil {
		t.Fatalf("본문 줄이 파일로 읽혔다: %+v", d)
	}
	if got := addedLines(d["x.go"]); !reflect.DeepEqual(got, []int{1, 2, 3, 5}) {
		t.Errorf("added = %v", got)
	}
}

func TestParseDiffErrors(t *testing.T) {
	cases := map[string]string{
		"빈 입력":           "",
		"diff --git 없음":  "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n",
		"엉뚱한 텍스트":        "hello\nworld\n",
		"잘린 hunk":        fileHead + "@@ -1,3 +1,3 @@\n a\n-b\n",
		"잘린 hunk(본문 없음)": fileHead + "@@ -1,3 +1,3 @@\n",
		"헤더보다 긴 본문":      fileHead + "@@ -1 +1 @@\n-a\n+b\n+c\n",
		"헤더보다 긴 삭제":      fileHead + "@@ -1 +1 @@\n-a\n-b\n+c\n",
		"헤더 형식":          fileHead + "@@ -1 @@\n-a\n",
		"합친 diff 헤더":     fileHead + "@@@ -1 -1 +1 @@@\n-a\n",
		"본문에 이상한 줄":      fileHead + "@@ -1 +1 @@\n-a\n?b\n",
		"본문의 빈 줄":        fileHead + "@@ -1,2 +1,2 @@\n a\n\n",
		"접두사 없는 경로":      "diff --git x.go x.go\n--- x.go\n+++ x.go\n@@ -1 +1 @@\n-a\n+b\n",
		"숫자 너무 큼":        fileHead + "@@ -1 +99999999999 @@\n-a\n+b\n",
	}
	for name, in := range cases {
		if _, err := ParseDiff(strings.NewReader(in)); err == nil {
			t.Errorf("%s: 오류여야 한다", name)
		}
	}
}

func TestParseDiffEmptyDiffWithFileHeaderIsOK(t *testing.T) {
	// 모드만 바뀐 파일: hunk 없이 등록된다.
	d := parse(t, "diff --git a/run.sh b/run.sh\nold mode 100644\nnew mode 100755\n")
	if got := d["run.sh"]; got == nil || len(got.Hunks) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestParseDiffDeletedFileHeaderOnly(t *testing.T) {
	// 내용 없는 파일 삭제는 +++ 줄이 없어도 deleted file mode로 건너뛴다.
	d := parse(t, "diff --git a/e.txt b/e.txt\ndeleted file mode 100644\nindex e69de29..0000000\n")
	if len(d) != 0 {
		t.Errorf("%+v", d)
	}
}

func TestParseDiffDeletedWithoutModeLine(t *testing.T) {
	// deleted file mode 줄이 없어도 +++ /dev/null이면 삭제 파일이다.
	d := parse(t, "diff --git a/x.go b/x.go\n--- a/x.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n")
	if len(d) != 0 {
		t.Errorf("%+v", d)
	}
}

func TestParseDiffPureRename(t *testing.T) {
	// 내용이 안 바뀐 이름 바꿈은 hunk가 없다. 새 경로로 등록돼야 한다.
	d := parse(t, "diff --git a/old.go b/new.go\nsimilarity index 100%\nrename from old.go\nrename to new.go\n")
	if got := d["new.go"]; got == nil || len(got.Hunks) != 0 {
		t.Errorf("%+v", d)
	}
	if d["old.go"] != nil {
		t.Errorf("옛 경로가 등록됐다: %+v", d)
	}
}
