package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/score/scoretest"
)

func TestScoreFollowup(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := scoretest.New(t)
	r.Commit(at, map[string]*string{"a.go": scoretest.Text("one")})
	merge := r.Commit(at.Add(time.Hour), map[string]*string{"a.go": scoretest.Text("one", "two")})
	fix := r.Commit(at.Add(2*time.Hour), map[string]*string{"a.go": scoretest.Text("one", "fixed")})

	dir := t.TempDir()
	file := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pulls := file("pulls.json", fmt.Sprintf(`[[{"number":8,"title":"fix: two","merge_commit_sha":%q}]]`, fix))
	findings := file("result.json", `{"version":1,"accepted":[]}`)
	out := filepath.Join(dir, "out.json")
	common := []string{"score", "followup", "--repo", r.Dir, "--repository", "example/repo", "--pr", "7",
		"--merge-sha", merge, "--ref", "main", "--out", out}
	with := func(extra ...string) []string { return append(append([]string{}, common...), extra...) }

	var stdout, stderr strings.Builder
	args := with("--rules", "../../rules", "--pulls", pulls, "--findings", findings, "--review-sha", merge)
	if code := run(args, nil, &stdout, &stderr); code != exitOK {
		t.Fatalf("code = %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got score.Followup
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Value == nil || !*got.Value || len(got.Candidates) != 1 || got.Candidates[0].Kind != score.Fix ||
		got.Candidates[0].PRNumber != 8 || !strings.Contains(string(data), `"covered_by": []`) {
		t.Errorf("%s", data)
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}

	badRules := t.TempDir()
	if err := os.WriteFile(filepath.Join(badRules, "measure.yaml"), []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		code int
	}{
		"인자 없음":          {[]string{"score", "followup"}, exitUsage},
		"--rules 없음":     {with(), exitUsage},
		"없는 창":           {with("--rules", "../../rules", "--days", "7"), exitUsage},
		"--review-sha만":  {with("--rules", "../../rules", "--review-sha", merge), exitUsage},
		"measure 없음":     {with("--rules", t.TempDir()), exitUsage},
		"measure 형식 오류":  {with("--rules", badRules), exitInput},
		"pulls 없음":       {with("--rules", "../../rules", "--pulls", filepath.Join(dir, "none")), exitUsage},
		"pulls 해석 불가":    {with("--rules", "../../rules", "--pulls", file("bad.json", "{")), exitInput},
		"findings 해석 불가": {with("--rules", "../../rules", "--findings", file("bad2.json", "{"), "--review-sha", merge), exitInput},
		"없는 머지 커밋":       {append(with("--rules", "../../rules"), "--merge-sha", strings.Repeat("0", 40)), exitInput},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			if code := run(c.args, nil, &stdout, &stderr); code != c.code {
				t.Errorf("code = %d, want %d: %s", code, c.code, stderr.String())
			}
			if _, err := os.Stat(out); err == nil {
				t.Error("실패했는데 출력 파일이 있다")
			}
			if name == "인자 없음" && (!strings.Contains(stderr.String(), "--ref") || !strings.Contains(stderr.String(), "--rules")) {
				t.Errorf("사용법에 --ref, --rules가 없다: %s", stderr.String())
			}
		})
	}
}

func TestScoreFollowupDays(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := scoretest.New(t)
	r.Commit(at, map[string]*string{"a.go": scoretest.Text("one")})
	merge := r.Commit(at, map[string]*string{"a.go": scoretest.Text("one", "two", "three")})
	r.CommitMessage(at.AddDate(0, 0, 20), "refactor: two", map[string]*string{"a.go": scoretest.Text("one", "2", "three")})
	r.CommitMessage(at.AddDate(0, 0, 60), "fix: three", map[string]*string{"a.go": scoretest.Text("one", "2", "3")})
	for name, c := range map[string]struct {
		args       []string
		score      string
		value      bool
		candidates int
	}{
		"기본값": {nil, "revert_or_fix_within_14d", false, 0},
		"14":  {[]string{"--days", "14"}, "revert_or_fix_within_14d", false, 0},
		"30":  {[]string{"--days", "30"}, "revert_or_fix_within_30d", false, 1},
		"90":  {[]string{"--days", "90"}, "revert_or_fix_within_90d", true, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			args := append([]string{"score", "followup", "--repo", r.Dir, "--repository", "example/repo", "--pr", "7",
				"--merge-sha", merge, "--ref", "main", "--rules", "../../rules"}, c.args...)
			if code := run(args, nil, &stdout, &stderr); code != exitOK {
				t.Fatalf("code = %d: %s", code, stderr.String())
			}
			var got score.Followup
			if err := json.Unmarshal([]byte(stdout.String()), &got); err != nil {
				t.Fatal(err)
			}
			if got.Name != c.score || got.Value == nil || *got.Value != c.value || len(got.Candidates) != c.candidates {
				t.Errorf("%s", stdout.String())
			}
		})
	}
}
