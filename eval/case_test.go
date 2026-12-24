package eval

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtures = "testdata/goldset"

func TestLoadFixtures(t *testing.T) {
	cases, err := Load(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || cases[0].Name != "nil-response" || cases[1].Name != "off-by-one" {
		t.Fatalf("cases = %+v", cases)
	}
	for _, c := range cases {
		if c.Origin != "synthetic" || len(c.ApprovedBy) != 0 || len(c.Patch) == 0 || len(c.Expected) != 1 {
			t.Errorf("%s = %+v", c.Name, c)
		}
	}
	want := Expected{ID: "nil-response", Path: "app/client.go", StartLine: 12, EndLine: 13,
		Category: "correctness", Note: "오류를 확인하기 전에 응답을 씀"}
	if got := cases[0].Expected[0]; got != want {
		t.Errorf("expected = %+v", got)
	}
}

func TestShippedGoldset(t *testing.T) {
	if _, err := Load("../goldset"); err != nil {
		t.Fatal(err)
	}
}

// copyCase는 고정 사례 nil-response를 임시 정답 폴더에 복사한다.
func copyCase(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "nil-response")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(fixtures, "nil-response"))); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

func edit(t *testing.T, path, old, replacement string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s에 %q가 없다", path, old)
	}
	write(t, path, strings.Replace(string(data), old, replacement, 1))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAcceptsApprovedAndNoFindings(t *testing.T) {
	root, dir := copyCase(t)
	write(t, filepath.Join(dir, expectedFile), "version: 1\napproved_by: [reviewer-login]\nfindings: []\n")
	write(t, filepath.Join(root, "README.md"), "설명\n")
	cases, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 || len(cases[0].Expected) != 0 || len(cases[0].ApprovedBy) != 1 {
		t.Errorf("cases = %+v", cases)
	}
}

func TestLoadRejects(t *testing.T) {
	replace := func(file, old, replacement string) func(*testing.T, string, string) {
		return func(t *testing.T, _, dir string) { edit(t, filepath.Join(dir, file), old, replacement) }
	}
	second := "  - id: nil-response\n    path: app/client.go\n    start_line: 9\n    end_line: 9\n    category: style\n"
	for name, tc := range map[string]struct {
		mutate func(t *testing.T, root, dir string)
		want   string
	}{
		"stray_file": {func(t *testing.T, root, _ string) { write(t, filepath.Join(root, "notes.md"), "x") }, "사례 폴더만"},
		"bad_name": {func(t *testing.T, root, dir string) {
			if err := os.Rename(dir, filepath.Join(root, "Bad_Name")); err != nil {
				t.Fatal(err)
			}
		}, "사례 폴더만"},
		"extra_file": {func(t *testing.T, _, dir string) { write(t, filepath.Join(dir, "extra"), "x") }, "셋이어야"},
		"missing_file": {func(t *testing.T, _, dir string) {
			if err := os.Remove(filepath.Join(dir, patchFile)); err != nil {
				t.Fatal(err)
			}
		}, "셋이어야"},
		"unknown_case_key":     {replace(caseFile, "version: 1", "version: 1\nextra: 1"), caseFile},
		"unknown_expected_key": {replace(expectedFile, "version: 1", "version: 1\nextra: 1"), expectedFile},
		"case_version":         {replace(caseFile, "version: 1", "version: 2"), "version"},
		"expected_version":     {replace(expectedFile, "version: 1", "version: 2"), "version"},
		"bad_repository":       {replace(caseFile, "example/repo", "example"), "repository"},
		"bad_sha":              {replace(caseFile, "0000000000000000000000000000000000000002", "main"), "head_sha"},
		"bad_origin":           {replace(caseFile, "synthetic", "guess"), "origin"},
		"no_license":           {replace(caseFile, "license: Apache-2.0", "license: \"\""), "license"},
		"bad_patch":            {func(t *testing.T, _, dir string) { write(t, filepath.Join(dir, patchFile), "x\n") }, patchFile},
		"no_approved_by":       {replace(expectedFile, "approved_by: []", ""), "approved_by"},
		"no_findings": {func(t *testing.T, _, dir string) {
			write(t, filepath.Join(dir, expectedFile), "version: 1\napproved_by: []\n")
		}, "findings"},
		"bot_approver":          {replace(expectedFile, "approved_by: []", `approved_by: ["renovate[bot]"]`), "approved_by"},
		"empty_approver":        {replace(expectedFile, "approved_by: []", `approved_by: [""]`), "approved_by"},
		"bad_id":                {replace(expectedFile, "id: nil-response", `id: "a|b"`), "id"},
		"duplicate_id":          {replace(expectedFile, "findings:\n", "findings:\n"+second), "id"},
		"expected_outside_hunk": {replace(expectedFile, "start_line: 12\n    end_line: 13", "start_line: 40\n    end_line: 40"), "outside_hunk"},
		"expected_context_only": {replace(expectedFile, "start_line: 12\n    end_line: 13", "start_line: 5\n    end_line: 6"), "no_added_line"},
		"missing_line":          {replace(expectedFile, "    end_line: 13\n", ""), "missing_field"},
		"missing_category":      {replace(expectedFile, "    category: correctness\n", ""), "missing_field"},
	} {
		t.Run(name, func(t *testing.T) {
			root, dir := copyCase(t)
			tc.mutate(t, root, dir)
			_, err := Load(root)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) || strings.Contains(err.Error(), "\n") {
				t.Errorf("내용 오류는 한 줄이고 *fs.PathError가 아니어야 한다: %v", err)
			}
		})
	}
}

// 정답 사례는 PR로 들어온다. 문구 전체를 비교해 키와 값이 나오지 않는지 본다.
func TestLoadParseErrorHidesInput(t *testing.T) {
	for _, file := range []string{caseFile, expectedFile} {
		for _, c := range []struct{ name, in, want string }{
			{"key", `"\eSECRETKEY": 1`, "1번째 줄: 모르는 키가 있다"},
			{"value", `version: "\eSECRETVALUE"`, "1번째 줄: 값의 형식이 맞지 않는다"},
		} {
			t.Run(file+"_"+c.name, func(t *testing.T) {
				root, dir := copyCase(t)
				write(t, filepath.Join(dir, file), c.in)
				want := "사례 " + filepath.Base(dir) + ": " + file + ": " + c.want
				if _, err := Load(root); err == nil || err.Error() != want {
					t.Errorf("err = %q, want %q", err, want)
				}
			})
		}
	}
}

// 폴더 이름과 해석을 지난 값도 PR 작성자가 쓴 것이다. 문구 전체를 비교해 값이 나오지 않는지 본다.
func TestLoadValueErrorHidesInput(t *testing.T) {
	const secret = "ghp_FAKESECRETVALUE\x1b"
	const badEntry = "이름 순 2번째 항목: 정답 폴더에는 README.md와 사례 폴더만 둔다. 사례 이름은 소문자·숫자·-로 64자까지다"
	t.Run("folder", func(t *testing.T) {
		root, _ := copyCase(t)
		// README.md가 이름 순으로 앞에 온다.
		write(t, filepath.Join(root, "README.md"), "설명\n")
		if err := os.Mkdir(filepath.Join(root, secret), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root); err == nil || err.Error() != badEntry {
			t.Errorf("err = %q, want %q", err, badEntry)
		}
	})
	t.Run("file", func(t *testing.T) {
		root, _ := copyCase(t)
		write(t, filepath.Join(root, "README.md"), "설명\n")
		write(t, filepath.Join(root, secret), "x")
		if _, err := Load(root); err == nil || err.Error() != badEntry {
			t.Errorf("err = %q, want %q", err, badEntry)
		}
	})
	for _, c := range []struct{ name, file, old, want string }{
		{"repository", caseFile, "example/repo", "case.yaml: repository는 owner/name이어야 한다"},
		{"sha", caseFile, "0000000000000000000000000000000000000002", "case.yaml: base_sha와 head_sha는 커밋 해시여야 한다"},
		{"origin", caseFile, "synthetic", "case.yaml: origin은 synthetic이나 history여야 한다"},
		{"approver", expectedFile, "[]", "expected.yaml: approved_by는 사람의 GitHub 계정 이름이어야 한다"},
		{"id", expectedFile, "id: nil-response", "expected.yaml: findings[0]: id는 겹치지 않는 소문자·숫자·- 이름이어야 한다"},
		{"path", expectedFile, "app/client.go", "expected.yaml: findings[0]: 봇 지적이 될 수 없는 자리다 [bad_path]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, dir := copyCase(t)
			value := `"ghp_FAKESECRETVALUE\e"`
			switch c.name {
			case "approver":
				value = "[" + value + "]"
			case "id":
				value = "id: " + value
			}
			edit(t, filepath.Join(dir, c.file), c.old, value)
			if _, err := Load(root); err == nil || err.Error() != "사례 nil-response: "+c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
}

func TestLoadMissingDir(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "none"))
	if pathErr := (*fs.PathError)(nil); !errors.As(err, &pathErr) {
		t.Errorf("err = %v", err)
	}
}
