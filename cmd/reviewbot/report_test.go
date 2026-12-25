package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/weekly"
)

var reportWeek = weekly.Week{Year: 2026, Num: 50}

// reportDirs는 weekly/testdata의 보고용 기록과 라벨을 records, labels 폴더에 옮긴다.
func reportDirs(t *testing.T) (labels, records, out string) {
	t.Helper()
	root := t.TempDir()
	labels, records = filepath.Join(root, "labels"), filepath.Join(root, "records")
	for dir, ext := range map[string]string{labels: ".yaml", records: ".json"} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, "2026-W50"+ext), readSource(t, filepath.Join(testLabelsDir, "report-2026-W50"+ext)))
	}
	return labels, records, filepath.Join(root, "2026-W50.md")
}

func report(now time.Time, labels, records, out string) (int, string) {
	var stderr strings.Builder
	code := runReport([]string{"--week", "2026-W50", "--records", records, "--labels", labels, "--out", out}, now, &stderr)
	return code, stderr.String()
}

func TestReportWritesDocument(t *testing.T) {
	labels, records, out := reportDirs(t)
	if code, stderr := report(reportWeek.End(), labels, records, out); code != exitOK {
		t.Fatalf("code = %d: %s", code, stderr)
	}
	if got, want := readSource(t, out), readSource(t, filepath.Join(testLabelsDir, "report-2026-W50.md")); got != want {
		t.Errorf("보고가 다르다:\n%s", got)
	}
	if err := os.Remove(filepath.Join(labels, "2026-W50.yaml")); err != nil {
		t.Fatal(err)
	}
	if code, stderr := report(reportWeek.End(), labels, records, out); code != exitOK {
		t.Fatalf("code = %d: %s", code, stderr)
	}
	if got := readSource(t, out); !strings.Contains(got, "- 라벨: 라벨 파일 없음\n") {
		t.Error(got)
	}
}

func TestReportRejectsOpenWeek(t *testing.T) {
	labels, records, out := reportDirs(t)
	code, stderr := report(reportWeek.End().Add(-time.Second), labels, records, out)
	checkFailure(t, code, exitInput, "", stderr, "끝나지 않았다")
	assertNoFile(t, out)
}

func TestReportFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(labels, records string) (string, string)
		code  int
		want  string
	}{
		"기록 없음": {func(l, _ string) (string, string) { return l, l }, exitUsage, "2026-W50.json"},
		"기록 형식": {func(l, r string) (string, string) {
			writeTestFile(t, filepath.Join(r, "2026-W50.json"), "{")
			return l, r
		}, exitInput, "2026-W50.json"},
		"라벨 형식": {func(l, r string) (string, string) {
			writeTestFile(t, filepath.Join(l, "2026-W50.yaml"), "version: 2\n")
			return l, r
		}, exitInput, "2026-W50.yaml"},
		"라벨 폴더 없음": {func(l, r string) (string, string) { return filepath.Join(l, "none"), r }, exitUsage, "--labels: "},
	} {
		t.Run(name, func(t *testing.T) {
			labels, records, out := reportDirs(t)
			labels, records = tc.setup(labels, records)
			code, stderr := report(reportWeek.End(), labels, records, out)
			checkFailure(t, code, tc.code, "", stderr, tc.want)
			assertNoFile(t, out)
		})
	}
	if code, _, stderr := runCLI("report"); code != exitUsage || !strings.Contains(stderr, "reviewbot report --week") {
		t.Errorf("code = %d: %s", code, stderr)
	}
}
