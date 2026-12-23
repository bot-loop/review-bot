package weekly

import (
	"os"
	"strings"
	"testing"
)

var testWeek = Week{Year: 2026, Num: 50}

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func testRecord(t *testing.T) Record {
	t.Helper()
	rec, err := DecodeRecord([]byte(fixture(t, "2026-W50.json")), testWeek)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// replaceOnce는 old가 정확히 한 번 이상 있어야 바꾼다. 없으면 바꾸지 않은 입력으로 통과하는 일이 생긴다.
func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("입력에 %q가 없다", old)
	}
	return strings.Replace(s, old, new, 1)
}

func TestRecordDecodes(t *testing.T) {
	rec := testRecord(t)
	if len(rec.PRs) != 2 || len(rec.PRs[0].Findings) != 2 || len(rec.PRs[0].Followup.Candidates) != 2 {
		t.Fatalf("기록 = %+v", rec)
	}
}

func TestRecordRejects(t *testing.T) {
	good := fixture(t, "2026-W50.json")
	for _, c := range []struct{ name, old, new, want string }{
		{"unknown_field", `"version": 1,`, `"version": 1, "extra": 1,`, "모르는 필드"},
		{"version", `"version": 1,`, `"version": 2,`, "version"},
		{"week", `"week": "2026-W50"`, `"week": "2026-W51"`, "week"},
		{"merged_outside_week", `"2026-12-13T23:59:59Z"`, `"2026-12-14T00:00:00Z"`, "merged_at"},
		{"duplicate_pr", `"pr_number": 8,`, `"pr_number": 7,`, "같은 PR"},
		{"duplicate_finding", `"12345678901234e5"`, `"0123456789012345"`, "같은 지적 id"},
		{"repository", `"example/repo"`, `"example"`, "repository"},
		{"pr_number", `"pr_number": 8,`, `"pr_number": 0,`, "pr_number"},
		{"merge_sha", `"merge_sha": "7777777777777777777777777777777777777777"`, `"merge_sha": "7777"`, "merge_sha"},
		{"review_sha", `"review_sha": "8888888888888888888888888888888888888888"`, `"review_sha": "HEAD"`, "review_sha"},
		{"finding_id", `"id": "0123456789012345"`, `"id": "012345678901234"`, "id는"},
		{"category", `"category": "style"`, `"category": "Style"`, "category"},
		{"severity", `"severity": "high"`, `"severity": "urgent"`, "심각도"},
		{"severity_raw", `"severity_raw": "critical"`, `"severity_raw": ""`, "심각도"},
		{"form", `"form": "question"`, `"form": "shout"`, "form"},
		{"grade", `"grade": "unverified"`, `"grade": "sure"`, "grade"},
		{"path_newline", `"path": "pkg/a.go",`, `"path": "pkg/a.go\nlabels: []",`, "path"},
		{"line_range", `"end_line": 12,`, `"end_line": 9,`, "줄 범위"},
		{"start_line_zero", `"start_line": 10,`, `"start_line": 0,`, "줄 범위"},
		{"followup_sha", `"observed_sha": "4444444444444444444444444444444444444444"`, `"observed_sha": ""`, "커밋 형식"},
		{"candidate_id", `"miss-fedcba9876543210"`, `"fedcba9876543210"`, "candidates[1]"},
		{"duplicate_candidate", `"miss-fedcba9876543210"`, `"miss-0123456789abcdef"`, "candidates[1]"},
		{"candidate_commit", `"commit": "5555555555555555555555555555555555555555"`, `"commit": "555"`, "commit"},
		{"candidate_kind", `"kind": "fix"`, `"kind": "guess"`, "kind"},
		{"candidate_path", `"path": "pkg/a.go", "start_line": 20`, `"path": "a\u0000", "start_line": 20`, "path"},
		{"lost_path", `"lost": [],`, `"lost": [{"lines": {"path": "", "start_line": 1, "end_line": 1}, "commit": "x", "reason": "binary"}],`, "lost[0]"},
		{"trailing", "\n  ]\n}", "\n  ]\n} {}", "뒤에"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeRecord([]byte(replaceOnce(t, good, c.old, c.new)), testWeek)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, %q를 담아야 한다", err, c.want)
			}
		})
	}
}
