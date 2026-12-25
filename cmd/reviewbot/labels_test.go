package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testLabelsDir = "../../weekly/testdata"

// labelDirs는 testdata의 기록과 라벨을 records, labels 폴더에 옮긴다.
func labelDirs(t *testing.T) (labels, records string) {
	t.Helper()
	root := t.TempDir()
	labels, records = filepath.Join(root, "labels"), filepath.Join(root, "records")
	for dir, name := range map[string]string{labels: "2026-W50.yaml", records: "2026-W50.json"} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, name), readSource(t, filepath.Join(testLabelsDir, name)))
		writeTestFile(t, filepath.Join(dir, "README.md"), "설명\n")
	}
	return labels, records
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runCLI(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, nil, &out, &errOut)
	return code, out.String(), errOut.String()
}

func checkFailure(t *testing.T, code, want int, stdout, stderr, message string) {
	t.Helper()
	if code != want || stdout != "" || !strings.Contains(stderr, message) || strings.Count(stderr, "\n") != 1 {
		t.Errorf("code = %d, stdout = %q, stderr = %q, want %d와 %q 한 줄", code, stdout, stderr, want, message)
	}
}

func TestLabelsCounts(t *testing.T) {
	labels, records := labelDirs(t)
	code, stdout, stderr := runCLI("labels", "--labels", labels, "--records", records, "--changed-by", "")
	if code != exitOK || stdout != "라벨 파일 1개, 라벨 2건, 라벨 전 1건\n" || stderr != "" {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

// 저장소에 든 라벨과 기록이 검사를 통과해야 한다.
func TestLabelsRepositoryFolders(t *testing.T) {
	code, stdout, stderr := runCLI("labels", "--labels", "../../labels", "--records", "../../records")
	if code != exitOK {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

func TestLabelsRejectsContent(t *testing.T) {
	labels, records := labelDirs(t)
	path := filepath.Join(labels, "2026-W50.yaml")
	writeTestFile(t, path, strings.Replace(readSource(t, path), "true_positive", "maybe", 1))
	code, stdout, stderr := runCLI("labels", "--labels", labels, "--records", records)
	checkFailure(t, code, exitInput, stdout, stderr, "2026-W50.yaml labels[0]:")
}

func TestLabelsRecordErrors(t *testing.T) {
	labels, records := labelDirs(t)
	path := filepath.Join(records, "2026-W50.json")
	writeTestFile(t, path, "{}")
	code, stdout, stderr := runCLI("labels", "--labels", labels, "--records", records)
	checkFailure(t, code, exitInput, stdout, stderr, "version")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runCLI("labels", "--labels", labels, "--records", records)
	checkFailure(t, code, exitInput, stdout, stderr, "2026-W50.json")
}

func TestLabelsChangedBy(t *testing.T) {
	labels, records := labelDirs(t)
	for changedBy, want := range map[string]int{
		"User": exitOK, "": exitOK, "Bot": exitInput, "unknown": exitInput, "Organization": exitInput,
	} {
		code, stdout, stderr := runCLI("labels", "--labels", labels, "--records", records, "--changed-by", changedBy)
		if code != want {
			t.Errorf("--changed-by %q: code = %d, stdout = %q, stderr = %q", changedBy, code, stdout, stderr)
		}
	}
}

func TestLabelsRejectsFileName(t *testing.T) {
	for _, name := range []string{"2026-W52.yml", "2027-W53.yaml", "2026-w51.yaml", "notes.md", "a\nb.yaml"} {
		labels, records := labelDirs(t)
		writeTestFile(t, filepath.Join(labels, name), "version: 1\n")
		code, stdout, stderr := runCLI("labels", "--labels", labels, "--records", records)
		checkFailure(t, code, exitInput, stdout, stderr, "<주>.yaml")
	}
}

func TestLabelsMissingDirectory(t *testing.T) {
	labels, records := labelDirs(t)
	missing := filepath.Join(t.TempDir(), "none")
	code, stdout, stderr := runCLI("labels", "--labels", missing, "--records", records)
	checkFailure(t, code, exitUsage, stdout, stderr, "--labels: ")

	// 라벨 파일이 없어도 기록 폴더가 없으면 통과하지 않는다.
	if err := os.Remove(filepath.Join(labels, "2026-W50.yaml")); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runCLI("labels", "--labels", labels, "--records", missing)
	checkFailure(t, code, exitUsage, stdout, stderr, "--records: ")

	if code, _, _ := runCLI("labels", "--labels", labels); code != exitUsage {
		t.Errorf("--records 없음: code = %d", code)
	}
}

func sampleArgs(records, out string) []string {
	return []string{"sample", "--week", "2026-W50", "--records", records, "--rules", "../../rules", "--out", out}
}

func TestSampleWritesValidFile(t *testing.T) {
	labels, records := labelDirs(t)
	out := filepath.Join(labels, "2026-W50.yaml")
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runCLI(sampleArgs(records, out)...); code != exitOK || stdout != "" || stderr != "" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	code, stdout, stderr := runCLI("labels", "--labels", labels, "--records", records)
	if code != exitOK || stdout != "라벨 파일 1개, 라벨 0건, 라벨 전 4건\n" {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

func TestSampleKeepsExistingFile(t *testing.T) {
	labels, records := labelDirs(t)
	out := filepath.Join(labels, "2026-W50.yaml")
	before := readSource(t, out)
	code, stdout, stderr := runCLI(sampleArgs(records, out)...)
	checkFailure(t, code, exitInput, stdout, stderr, "이미 있다")
	if readSource(t, out) != before {
		t.Error("기존 라벨 파일이 바뀌었다")
	}
}

func TestSampleFailures(t *testing.T) {
	_, records := labelDirs(t)
	out := filepath.Join(t.TempDir(), "2026-W50.yaml")
	with := func(flag, value string) []string {
		args := sampleArgs(records, out)
		for i := range args {
			if args[i] == flag {
				args[i+1] = value
			}
		}
		return args
	}
	badRules := t.TempDir()
	writeTestFile(t, filepath.Join(badRules, "measure.yaml"), "version: 1\n")
	for name, c := range map[string]struct {
		args    []string
		code    int
		message string
	}{
		"기록 없음":   {with("--week", "2026-W49"), exitUsage, "2026-W49.json"},
		"없는 주":    {with("--week", "2027-W53"), exitUsage, "없는 주"},
		"규칙 없음":   {with("--rules", t.TempDir()), exitUsage, "measure.yaml"},
		"규칙 값 오류": {with("--rules", badRules), exitInput, "measure.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runCLI(c.args...)
			checkFailure(t, code, c.code, stdout, stderr, c.message)
			if _, err := os.Lstat(out); !os.IsNotExist(err) {
				t.Errorf("출력 파일이 생겼다: %v", err)
			}
		})
	}
	if code, _, _ := runCLI("sample", "--week", "2026-W50"); code != exitUsage {
		t.Errorf("플래그 누락: code = %d", code)
	}
}
