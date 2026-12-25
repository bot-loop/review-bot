package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeSecret은 가짜 비밀값과 제어 문자가 든 입력이다. 파일 이름으로도 쓸 수 있다.
const fakeSecret = "sk-fake-1\x1b[31m\n"

func assertPlaced(t *testing.T, code, want int, stderr, place string) {
	t.Helper()
	first, rest, _ := strings.Cut(stderr, "\n")
	if code != want || !strings.Contains(first, place) || strings.Contains(stderr, "sk-fake") || strings.Contains(stderr, "\x1b") {
		t.Errorf("code = %d, stderr = %q, want %d와 %q", code, stderr, want, place)
	}
	if rest != "" && !strings.Contains(rest, "사용법: ") {
		t.Errorf("stderr가 한 줄이 아니다: %q", stderr)
	}
}

func TestLabelsFileNameError(t *testing.T) {
	labels, records := labelDirs(t)
	// 이름 순으로 2026-W50.yaml, README.md 다음이다.
	writeTestFile(t, filepath.Join(labels, fakeSecret+".yaml"), "version: 1\n")
	code, _, stderr := runCLI("labels", "--labels", labels, "--records", records)
	assertPlaced(t, code, exitInput, stderr, "이름 순 3번째 항목: ")
}

// flag 패키지의 문구는 받은 값을 인용한다.
func TestFlagErrorsOmitValues(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"값 형식":     {[]string{"score", "merged", "--repository", "o/r", "--pr", fakeSecret}, "4번째 인자를 해석할 수 없다(--pr)"},
		"= 값 형식":   {[]string{"score", "merged", "--pr=" + fakeSecret}, "1번째 인자를 해석할 수 없다(--pr)"},
		"모르는 플래그":  {[]string{"validate", "--diff", "d", "--" + fakeSecret}, "3번째 인자를 해석할 수 없다"},
		"틀린 플래그 꼴": {[]string{"validate", "--diff", "d", "---" + fakeSecret}, "3번째 인자를 해석할 수 없다"},
		"값 없음":     {[]string{"validate", "--diff"}, "1번째 인자를 해석할 수 없다(--diff)"},
		"참거짓":      {[]string{"eval", "--include-drafts=" + fakeSecret}, "1번째 인자를 해석할 수 없다(--include-drafts)"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runCLI(c.args...)
			assertPlaced(t, code, exitUsage, stderr, "명령줄의 "+c.want)
		})
	}
	code, _, stderr := runCLI("validate", "--help")
	if code != exitUsage || strings.Contains(stderr, "해석할 수 없다") || !strings.Contains(stderr, "지적 JSON 파일") {
		t.Errorf("--help: code = %d, stderr = %q", code, stderr)
	}
}

// 파일 오류는 경로 대신 플래그 이름을 적는다. 폴더 안의 정해진 파일 이름은 남긴다.
func TestFileErrorsNameArgument(t *testing.T) {
	labels, records := labelDirs(t)
	rules := "../../rules"
	secretDir := filepath.Join(t.TempDir(), fakeSecret)
	if err := os.Mkdir(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(secretDir, "sk-fake-1")
	big := filepath.Join(secretDir, "big")
	if err := os.WriteFile(big, make([]byte, maxFindingsBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	diff := filepath.Join(secretDir, "d")
	writeTestFile(t, diff, "diff --git a/x b/x\n")
	findings := filepath.Join(secretDir, "f")
	writeTestFile(t, findings, `{"findings":[]}`)
	record := recordArgs(filepath.Join(diff, "sk-fake-1", "spans.jsonl"))
	sample := func(week, records, rules, out string) []string {
		return []string{"sample", "--week", week, "--records", records, "--rules", rules, "--out", out}
	}

	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"파일 없음": {[]string{"validate", "--diff", missing, "--findings", findings}, exitUsage, "--diff: "},
		"파일 크기": {[]string{"validate", "--diff", diff, "--findings", big}, exitInput, "--findings: 입력이 크기 한도("},
		"쓸 수 없는 파일": {[]string{"validate", "--diff", diff, "--findings", findings, "--out", filepath.Join(missing, "o")},
			exitUsage, "--out: "},
		"이름을 바꿀 수 없는 파일": {[]string{"validate", "--diff", diff, "--findings", findings, "--out", secretDir}, exitUsage, "--out: "},
		"폴더 안 파일":        {sample("2026-W51", secretDir, rules, missing), exitUsage, "--records의 2026-W51.json: "},
		"규칙 폴더":          {sample("2026-W50", records, secretDir, missing), exitUsage, "--rules의 measure.yaml: "},
		"주":              {sample(fakeSecret, records, rules, missing), exitUsage, "--week: 주는"},
		"출력이 있음":         {sample("2026-W50", records, rules, findings), exitInput, "--out: 라벨 파일이 이미 있다"},
		"라벨 폴더":          {[]string{"labels", "--labels", missing, "--records", records}, exitUsage, "--labels: "},
		"기록 폴더":          {[]string{"labels", "--labels", labels, "--records", missing}, exitUsage, "--records: "},
		"span 파일":        {record, exitUsage, "--out: "},
		"span 값": {recordArgs(missing, "--trigger", fakeSecret), exitInput,
			"실행 기록 검사 실패: bot.trigger 값이 허용 목록 밖"},
		"수집 주": {[]string{"collect", "--week", fakeSecret, "--repository", "o/r", "--repo", ".", "--ref", "main", "--in", missing,
			"--rules", rules, "--out", missing}, exitUsage, "--week: 주는"},
		"제안 주": {[]string{"propose", "--week", fakeSecret, "--records", records, "--labels", labels, "--rejected", missing,
			"--eval", missing, "--rules", rules, "--out", missing}, exitUsage, "--week: 주는"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runCLI(c.args...)
			assertPlaced(t, code, c.code, stderr, c.want)
		})
	}
}

// 두 플래그가 같은 경로면 어느 쪽인지 알 수 없어 둘 다 적는다.
func TestFileErrorNamesBothArguments(t *testing.T) {
	dir := t.TempDir()
	code, _, stderr := runCLI("sample", "--week", "2026-W50", "--records", dir, "--rules", dir, "--out", filepath.Join(dir, "o"))
	assertPlaced(t, code, exitUsage, stderr, "--records,--rules의 measure.yaml: ")
}

func TestOutputExistsOmitsPath(t *testing.T) {
	out := filepath.Join(t.TempDir(), fakeSecret)
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeDirAtomic(out, nil); err == nil || err.Error() != "--out: 출력 폴더가 이미 있다" {
		t.Errorf("err = %q", err)
	}
	c := newEvalCase(t)
	code, _, stderr := runCLI(append([]string{"eval"}, c.args(out)...)...)
	assertPlaced(t, code, exitUsage, stderr, "--out: 출력 폴더가 이미 있다")
	code, _, stderr = runCLI(append([]string{"eval"}, c.args(filepath.Join(out, "none", "o"))...)...)
	assertPlaced(t, code, exitUsage, stderr, "--out: ")

	common := []string{"--context", out, "--repo-dir", ".", "--provider", "p", "--model", "m", "--rules", out, "--prompt", out,
		"--out", out, "--run-out", out}
	for _, cmd := range [][]string{{"quiz", "generate"}, {"doccheck", "--guideline", out}} {
		code, _, stderr := runCLI(slices.Concat(cmd, common)...)
		assertPlaced(t, code, exitUsage, stderr, "--out: 출력 폴더가 이미 있다")
	}
}

// 플래그가 가리키는 폴더가 겹치면 경로에 가까운 쪽을 적는다.
func TestFileErrorNamesNearestArgument(t *testing.T) {
	dir := t.TempDir()
	code, _, stderr := runCLI("labels", "--labels", dir, "--records", filepath.Join(dir, "sk-fake-1"))
	assertPlaced(t, code, exitUsage, stderr, "--records: ")
}

func TestRepeatedFlagErrorsNameOrder(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "sk-fake-1")
	c := newDesignCase(t)
	c.guidelines = []string{securityGuidelines, missing}
	got := c.check(t)
	assertPlaced(t, got.code, exitUsage, got.stderr, "지침 파일 2: ")

	ec := newEvalCase(t)
	args := ec.args(filepath.Join(t.TempDir(), "eval"), "--include-drafts")
	args[slices.Index(args, filepath.Join(ec.dir, "configs", "b.yaml"))] = missing
	run := runEvalArgs(t, ec, args)
	assertPlaced(t, run.code, exitUsage, run.stderr, "--config 2번째: 설정 파일: ")

	writeFile(t, filepath.Join(ec.dir, "prompts"), "finder.md", strings.Repeat("a", maxPromptBytes+1))
	run = ec.eval(t, "--include-drafts")
	assertPlaced(t, run.code, exitInput, run.stderr, "--config 1번째: prompt: 입력이 크기 한도(")
}

// 설정 파일의 이름은 명령줄에서, 프롬프트와 규칙의 경로는 설정에서 온다.
func TestEvalConfigErrorsOmitPaths(t *testing.T) {
	for name, c := range map[string]struct {
		old, new string
		code     int
		want     string
	}{
		"프롬프트": {"finder.md", "sk-fake-1.md", exitUsage, "--config 2번째: prompt: "},
		"규칙":   {"../rules", "../sk-fake-1", exitUsage, "--config 2번째: rules: "},
		"내용":   {"version: 1", "version: 2", exitInput, "--config 2번째: version(1)"},
		"해석":   {"version: 1", "sk-fake-1: 1", exitInput, "--config 2번째: 설정을 해석할 수 없다"},
		"이름":   {"name: candidate", "name: \"sk-fake-1|\"", exitInput, "--config 2번째: name에는"},
	} {
		t.Run(name, func(t *testing.T) {
			ec := newEvalCase(t)
			dir := filepath.Join(ec.dir, "configs")
			body := readSource(t, filepath.Join(dir, "b.yaml"))
			if !strings.Contains(body, c.old) {
				t.Fatalf("%q가 없다", c.old)
			}
			path := writeFile(t, dir, "sk-fake-1.yaml", strings.Replace(body, c.old, c.new, 1))
			args := ec.args(filepath.Join(t.TempDir(), "eval"), "--include-drafts")
			args[slices.Index(args, filepath.Join(dir, "b.yaml"))] = path
			got := runEvalArgs(t, ec, args)
			assertPlaced(t, got.code, c.code, got.stderr, c.want)
		})
	}
}

// 16진수 비밀값은 커밋 id의 형식을 통과한다.
func TestMissingCommitNamesArgument(t *testing.T) {
	repo, base, _, head := twoCommits(t)
	missing := strings.Repeat("c", 40)
	for _, c := range []struct{ base, head, want string }{
		{missing, head, "저장소에 커밋이 없다: --base\n"},
		{base, missing, "저장소에 커밋이 없다: --head\n"},
	} {
		if r := gate(t, repo, c.base, c.head, nil, nil); r.code != exitInput || r.stderr != c.want {
			t.Errorf("gate: code = %d, stderr = %q, want %q", r.code, r.stderr, c.want)
		}
		if r := repo.context(c.base, c.head, "internal", t.TempDir()); r.code != exitInput || r.stderr != c.want {
			t.Errorf("context: code = %d, stderr = %q, want %q", r.code, r.stderr, c.want)
		}
	}
}
