package main

import (
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fixtureRepo는 t.TempDir()에 만든 git 저장소다. 작업 폴더는 마지막 커밋(head)에 남는다.
type fixtureRepo struct {
	t   *testing.T
	dir string
}

// newRepo는 빈 저장소를 만든다. git이 없으면 실패한다.
func newRepo(t *testing.T) fixtureRepo {
	t.Helper()
	return initRepo(t, t.TempDir())
}

// initRepo는 dir을 빈 저장소로 만든다. dir이 없으면 만든다.
func initRepo(t *testing.T, dir string) fixtureRepo {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r := fixtureRepo{t: t, dir: dir}
	r.git("init", "-q")
	return r
}

func (r fixtureRepo) git(args ...string) string {
	r.t.Helper()
	base := []string{"-C", r.dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false",
		"-c", "maintenance.auto=false"}
	out, err := osexec.Command("git", append(base, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit은 파일을 쓰고 커밋한다. 값이 "-> 대상"이면 심볼릭 링크를 만든다.
func (r fixtureRepo) commit(files map[string]string) string {
	r.t.Helper()
	for name, content := range files {
		p := filepath.Join(r.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			r.t.Fatal(err)
		}
		if target, ok := strings.CutPrefix(content, "-> "); ok {
			if err := os.Symlink(target, p); err != nil {
				r.t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", "c")
	return r.git("rev-parse", "HEAD")
}

type contextRun struct {
	code   int
	stderr string
	out    string
}

func (r fixtureRepo) context(base, head, scope, testDir string) contextRun {
	r.t.Helper()
	return r.contextTo(filepath.Join(r.t.TempDir(), "context"), base, head, scope, testDir)
}

func (r fixtureRepo) contextTo(out, base, head, scope, testDir string) contextRun {
	r.t.Helper()
	if testDir == "" {
		testDir = filepath.Join(r.t.TempDir(), "none")
	}
	code, _, stderr := exec(r.t, "context", "--repo-dir", r.dir, "--pr", "12", "--base", base, "--head", head,
		"--data-scope", scope, "--test-artifact", testDir, "--out", out)
	return contextRun{code: code, stderr: stderr, out: out}
}

func readJSON[T any](t *testing.T, path string) T {
	t.Helper()
	var v T
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (c contextRun) rules(t *testing.T) map[string]string {
	t.Helper()
	if c.code != 0 {
		t.Fatalf("code=%d stderr=%q", c.code, c.stderr)
	}
	out := map[string]string{}
	for _, r := range readJSON[rulesFile](t, filepath.Join(c.out, "rules.json")).Rules {
		out[r.Path] = r.Content
	}
	return out
}

func TestContextReadsRulesFromBase(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{
		"AGENTS.md": "base root", "pkg/CLAUDE.md": "base pkg", "other/AGENTS.md": "untouched dir",
		"rules/a.yaml": "base yaml", "rules/deep/b.md": "base md", "rules/c.txt": "not a rule",
		"skills/s/SKILL.md": "skill", "pkg/x.go": "package pkg\n",
	})
	head := r.commit(map[string]string{
		"AGENTS.md": "head root", "pkg/CLAUDE.md": "head pkg", "rules/a.yaml": "head yaml",
		"rules/new.md": "added by head", "pkg/x.go": "package pkg // v2\n",
	})

	run := r.context(base, head, "internal", "")
	want := map[string]string{
		"AGENTS.md": "base root", "pkg/CLAUDE.md": "base pkg", "rules/a.yaml": "base yaml", "rules/deep/b.md": "base md",
	}
	if got := run.rules(t); !reflect.DeepEqual(got, want) {
		t.Errorf("rules = %v, want %v", got, want)
	}

	meta := readJSON[contextMeta](t, filepath.Join(run.out, "meta.json"))
	if meta.Version != 1 || meta.PR != 12 || meta.BaseSHA != base || meta.HeadSHA != head ||
		meta.DataScope != "internal" || meta.TestStatus != testMissing || meta.RulesSkipped == nil {
		t.Errorf("meta = %+v", meta)
	}
	var paths []string
	for _, ref := range meta.Rules {
		paths = append(paths, ref.Path)
		if len(ref.SHA256) != 64 {
			t.Errorf("sha256 = %q", ref.SHA256)
		}
	}
	if !reflect.DeepEqual(paths, []string{"AGENTS.md", "pkg/CLAUDE.md", "rules/a.yaml", "rules/deep/b.md"}) {
		t.Errorf("meta 규칙 경로 = %v", paths)
	}
	diff, err := os.ReadFile(filepath.Join(run.out, "review.diff"))
	if err != nil || !strings.Contains(string(diff), "+package pkg // v2") {
		t.Errorf("review.diff err=%v\n%s", err, diff)
	}
}

func TestContextDiffFromMergeBase(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	start := r.commit(map[string]string{"a.go": "a\n"})
	base := r.commit(map[string]string{"base_only.go": "b\n"})
	r.git("checkout", "-q", start)
	head := r.commit(map[string]string{"head_only.go": "h\n"})
	run := r.context(base, head, "internal", "")
	if run.code != 0 {
		t.Fatalf("code=%d stderr=%q", run.code, run.stderr)
	}
	diff, err := os.ReadFile(filepath.Join(run.out, "review.diff"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diff), "head_only.go") || strings.Contains(string(diff), "base_only.go") {
		t.Errorf("merge base부터의 diff여야 한다:\n%s", diff)
	}
}

func TestContextIgnoresHeadGitattributes(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{"x.go": "package x\n"})
	head := r.commit(map[string]string{".gitattributes": "*.go -diff\n", "x.go": "package x // hidden\n"})
	run := r.context(base, head, "internal", "")
	if run.code != 0 {
		t.Fatalf("code=%d stderr=%q", run.code, run.stderr)
	}
	diff, err := os.ReadFile(filepath.Join(run.out, "review.diff"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diff), "+package x // hidden") {
		t.Errorf("head의 .gitattributes가 diff를 숨겼다:\n%s", diff)
	}
}

func TestContextSkipsSymlinkRule(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{"secret.txt": "outside", "CLAUDE.md": "-> secret.txt", "AGENTS.md": "ok"})
	head := r.commit(map[string]string{"x.go": "x\n"})
	run := r.context(base, head, "internal", "")
	if got := run.rules(t); !reflect.DeepEqual(got, map[string]string{"AGENTS.md": "ok"}) {
		t.Errorf("rules = %v", got)
	}
	meta := readJSON[contextMeta](t, filepath.Join(run.out, "meta.json"))
	if !reflect.DeepEqual(meta.RulesSkipped, []string{"CLAUDE.md"}) {
		t.Errorf("rules_skipped = %v", meta.RulesSkipped)
	}
}

func TestContextRefusesCustomerScope(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{"a": "1\n"})
	head := r.commit(map[string]string{"a": "2\n"})
	for scope, want := range map[string]int{"customer": 1, "public": 2, "": 2} {
		run := r.context(base, head, scope, "")
		if run.code != want {
			t.Errorf("%q: code=%d, want %d", scope, run.code, want)
		}
		assertNoFile(t, run.out)
	}
}

func TestContextRuleSizeLimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ extra, code int }{{0, 0}, {1, 1}} {
		r := newRepo(t)
		base := r.commit(map[string]string{
			"AGENTS.md": strings.Repeat("a", 100), "rules/b.md": strings.Repeat("b", maxRulesBytes-100+c.extra),
		})
		head := r.commit(map[string]string{"x": "1\n"})
		run := r.context(base, head, "internal", "")
		if run.code != c.code {
			t.Errorf("한도+%d: code=%d stderr=%q", c.extra, run.code, run.stderr)
		}
		if c.code != 0 {
			assertNoFile(t, run.out)
		}
	}
}

func TestContextInputErrors(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{"AGENTS.md": "\xff\xfe", "a": "1\n"})
	head := r.commit(map[string]string{"a": "2\n"})
	missing := strings.Repeat("0", 40)
	for _, c := range []struct {
		name, base, head string
		code             int
	}{
		{"not_utf8_rule", base, head, 1},
		{"missing_commit", base, missing, 1},
		{"empty_diff", head, head, 1},
		{"ref_name", "HEAD", head, 2},
		{"option_like", base, "--output=/tmp/x", 2},
	} {
		run := r.context(c.base, c.head, "internal", "")
		if run.code != c.code {
			t.Errorf("%s: code=%d, want %d (%q)", c.name, run.code, c.code, run.stderr)
		}
		assertNoFile(t, run.out)
	}
}

func TestContextOutputExists(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{"a": "1\n"})
	head := r.commit(map[string]string{"a": "2\n"})
	out := t.TempDir()
	code, _, _ := exec(t, "context", "--repo-dir", r.dir, "--pr", "1", "--base", base, "--head", head,
		"--data-scope", "internal", "--test-artifact", "none", "--out", out)
	if entries, err := os.ReadDir(out); code != 2 || err != nil || len(entries) != 0 {
		t.Errorf("code=%d entries=%v err=%v", code, entries, err)
	}
}

func TestContextTestStatus(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{"a": "1\n"})
	head := r.commit(map[string]string{"a": "2\n"})
	artifact := func(body string) string {
		return artifactDir(t, zipBytes(t, zipEntry{name: testResultName, body: body}))
	}
	result := func(code string) string {
		return artifact(`{"version":1,"exit_code":` + code + `,"log_tail":"log"}`)
	}
	cases := []struct {
		name, dir, status string
		exit              string // test.json의 exit_code
	}{
		{"passed", result("0"), testPassed, "0"},
		{"failed", result("1"), testFailed, "1"},
		{"timeout", result("124"), testFailed, "124"},
		{"max", result("255"), testFailed, "255"},
		{"not_run", result("null"), testNotRun, "null"},
		{"missing", "", testMissing, "null"},
		{"256", result("256"), testInvalid, "null"},
		{"negative", result("-1"), testInvalid, "null"},
		{"string_code", result(`"0"`), testInvalid, "null"},
		{"unknown_field", artifact(`{"version":1,"exit_code":0,"log_tail":"","x":1}`), testInvalid, "null"},
		{"no_exit_code", artifact(`{"version":1,"log_tail":""}`), testInvalid, "null"},
		{"version", artifact(`{"version":2,"exit_code":0,"log_tail":""}`), testInvalid, "null"},
		{"trailing", artifact(`{"version":1,"exit_code":0,"log_tail":""}{}`), testInvalid, "null"},
		{"other_name", artifactDir(t, zipBytes(t, zipEntry{name: "x.json"})), testInvalid, "null"},
		{"too_big", artifact(strings.Repeat(" ", maxTestResultBytes+1)), testInvalid, "null"},
		{"empty_dir", t.TempDir(), testInvalid, "null"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			run := r.context(base, head, "internal", c.dir)
			if run.code != 0 {
				t.Fatalf("code=%d stderr=%q", run.code, run.stderr)
			}
			got := readJSON[testResult](t, filepath.Join(run.out, "test.json"))
			exit := "null"
			if got.ExitCode != nil {
				exit = strconv.Itoa(*got.ExitCode)
			}
			if got.Version != 1 || got.Status != c.status || exit != c.exit {
				t.Errorf("test.json = %+v (exit %s)", got, exit)
			}
			if wantLog := c.status != testInvalid && c.status != testMissing; (got.LogTail == "log") != wantLog {
				t.Errorf("log_tail = %q", got.LogTail)
			}
			if meta := readJSON[contextMeta](t, filepath.Join(run.out, "meta.json")); meta.TestStatus != c.status {
				t.Errorf("meta.test_status = %q", meta.TestStatus)
			}
		})
	}
}

func TestChangedFiles(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	base := r.commit(map[string]string{
		"docs/design/old.md": strings.Repeat("같은 줄\n", 9), "same.md": "x\n",
		// 새 파일과 내용이 같으면 이름 바꿈으로 잡혀 지운 파일이 되지 않는다.
		"docs/design/gone.md": "지운 문서\n",
	})
	r.git("rm", "-q", "docs/design/gone.md")
	r.git("mv", "docs/design/old.md", "docs/design/new.md")
	head := r.commit(map[string]string{"docs/design/결제.md": "x\n", "docs/design/a b.md": "x\n"})
	got, err := gitRepo(r.dir).changedFiles(base, head)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		path string
		want bool
	}{
		"korean": {"docs/design/결제.md", true}, "space": {"docs/design/a b.md", true}, "renamed": {"docs/design/new.md", true},
		"deleted": {"docs/design/gone.md", false}, "old_name": {"docs/design/old.md", false}, "unchanged": {"same.md", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if slices.Contains(got, tc.path) != tc.want {
				t.Errorf("%q의 포함 여부가 %v가 아니다: %q", tc.path, tc.want, got)
			}
		})
	}
	if _, err := gitRepo(r.dir).changedFiles(base, strings.Repeat("0", 40)); err == nil {
		t.Error("없는 커밋인데 오류가 없다")
	}
}
