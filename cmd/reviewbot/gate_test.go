package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

const (
	gateRepoID = 10
	gateRunID  = 100 // 지금 실행
)

func artifact(name string, runID int64, headSHA string) map[string]any {
	return map[string]any{"name": name, "workflow_run": map[string]any{
		"id": runID, "repository_id": gateRepoID, "head_repository_id": gateRepoID, "head_sha": headSHA,
	}}
}

func recordOf(runID int64) map[string]any {
	return artifact("reviewbot-record-pr12", runID, "")
}

func resultOf(runID int64, head string) map[string]any {
	return artifact("reviewbot-result-pr12", runID, head)
}

// historyJSON은 gh api --paginate --slurp의 모양이다. 항목마다 페이지를 하나씩 만든다.
func historyJSON(t *testing.T, items []map[string]any) string {
	t.Helper()
	pages := []any{map[string]any{"total_count": 0, "artifacts": []any{}}}
	for _, it := range items {
		pages = append(pages, map[string]any{"total_count": len(items), "artifacts": []any{it}})
	}
	data, err := json.Marshal(pages)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type gateRun struct {
	code    int
	stderr  string
	result  gateResult
	summary string
}

// gate는 repo의 base..head를 rules/의 규칙(상한 5)으로 판정한다.
func gate(t *testing.T, repo fixtureRepo, base, head string, records, results []map[string]any) gateRun {
	t.Helper()
	history := t.TempDir()
	writeFile(t, history, "record.json", historyJSON(t, records))
	writeFile(t, history, "result.json", historyJSON(t, results))
	out := filepath.Join(t.TempDir(), "gate")
	r := gateRun{}
	r.code, _, r.stderr = exec(t, "gate", "--history", history, "--run-id", "100", "--repo-dir", repo.dir, "--pr", "12",
		"--base", base, "--head", head, "--rules", "../../rules", "--out", out)
	if r.code != 0 {
		assertNoFile(t, out)
		return r
	}
	r.result = readJSON[gateResult](t, filepath.Join(out, "gate.json"))
	r.summary = readSource(t, filepath.Join(out, "summary.md"))
	return r
}

func (r gateRun) expect(t *testing.T, run bool, reason, coveredBy string) gateRun {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if r.result.Run != run || r.result.Reason != reason || r.result.CoveredBy != coveredBy || r.result.MaxRuns != 5 {
		t.Fatalf("gate = %+v, want run=%t reason=%s covered_by=%q", r.result, run, reason, coveredBy)
	}
	return r
}

// twoCommits는 리뷰한 커밋 뒤에 코드 커밋이 하나 더 있는 저장소다.
func twoCommits(t *testing.T) (repo fixtureRepo, base, reviewed, head string) {
	t.Helper()
	dir, shas := fixture(t, "two_commits", func(dir string) [3]string {
		r := initRepo(t, dir)
		return [3]string{
			r.commit(map[string]string{"x.go": "one\n"}), r.commit(map[string]string{"x.go": "two\n"}), r.commit(map[string]string{"x.go": "three\n"}),
		}
	})
	return fixtureRepo{t: t, dir: dir}, shas[0], shas[1], shas[2]
}

func records(n int) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = recordOf(int64(i + 1))
	}
	return out
}

func TestGateDecisions(t *testing.T) {
	t.Parallel()
	repo, base, reviewed, head := twoCommits(t)
	r := gate(t, repo, base, head, nil, nil).expect(t, true, gateFirstReview, "")
	if r.result.Runs != 0 || r.summary != "### reviewbot gate\n\n- run: true\n- reason: `first_review`\n- runs: 0\n- max_runs: 5\n" {
		t.Errorf("gate = %+v summary = %q", r.result, r.summary)
	}
	gate(t, repo, base, head, records(1), []map[string]any{resultOf(1, reviewed)}).expect(t, true, gateChanged, "")
	r = gate(t, repo, base, head, records(5), []map[string]any{resultOf(1, head)}).expect(t, false, gateAlreadyReviewed, head)
	if !strings.Contains(r.summary, "- covered_by: `"+head[:12]+"`\n") {
		t.Errorf("summary = %q", r.summary)
	}
}

func TestGateRunLimit(t *testing.T) {
	t.Parallel()
	repo, base, _, head := twoCommits(t)
	if r := gate(t, repo, base, head, records(4), nil).expect(t, true, gateFirstReview, ""); r.result.Runs != 4 {
		t.Errorf("runs = %d", r.result.Runs)
	}
	gate(t, repo, base, head, records(5), nil).expect(t, false, gateRunLimit, "")
	gate(t, repo, base, head, records(6), nil).expect(t, false, gateRunLimit, "")
	// 같은 실행의 artifact가 여럿이어도 한 번으로 센다.
	same := append(records(4), recordOf(4), recordOf(4))
	gate(t, repo, base, head, same, nil).expect(t, true, gateFirstReview, "")
}

func TestGateIgnoresOwnRun(t *testing.T) {
	t.Parallel()
	repo, base, _, head := twoCommits(t)
	// 같은 실행을 사람이 다시 돌리면 자기 기록과 결과에 막히지 않는다.
	r := gate(t, repo, base, head, append(records(4), recordOf(gateRunID)), []map[string]any{resultOf(gateRunID, head)})
	if r.expect(t, true, gateFirstReview, "").result.Runs != 4 {
		t.Errorf("runs = %d", r.result.Runs)
	}
}

func TestGateFiltersHistory(t *testing.T) {
	t.Parallel()
	repo, base, _, head := twoCommits(t)
	edit := func(a map[string]any, key string, v any) map[string]any {
		a["workflow_run"].(map[string]any)[key] = v
		return a
	}
	ignoredRecords := []map[string]any{
		artifact("reviewbot-record-pr1", 6, ""),
		artifact("reviewbot-record-pr120", 7, ""),
		edit(recordOf(8), "head_repository_id", 11),
		{"name": "reviewbot-record-pr12", "workflow_run": nil},
	}
	ignoredResults := []map[string]any{
		artifact("reviewbot-result-pr1", 6, head),
		edit(resultOf(8, head), "head_repository_id", 11),
		{"name": "reviewbot-result-pr12"},
	}
	r := gate(t, repo, base, head, append(records(4), ignoredRecords...), ignoredResults)
	if r.expect(t, true, gateFirstReview, "").result.Runs != 4 {
		t.Errorf("runs = %d", r.result.Runs)
	}
}

func TestGateErrors(t *testing.T) {
	t.Parallel()
	repo, base, _, head := twoCommits(t)
	missing := strings.Repeat("c", 40)
	for name, c := range map[string]struct{ base, head string }{"head": {base, missing}, "base": {missing, head}} {
		if r := gate(t, repo, c.base, c.head, nil, nil); r.code != 1 || !strings.Contains(r.stderr, "커밋이 없다") {
			t.Errorf("%s: code=%d stderr=%q", name, r.code, r.stderr)
		}
	}

	good := historyJSON(t, nil)
	cases := []struct {
		name, record, result, rules string
		code                        int
	}{
		{"no_record", "", good, "../../rules", 2},
		{"no_result", good, "", "../../rules", 2},
		{"bad_json", "[{", good, "../../rules", 1},
		{"not_pages", `{"artifacts":[]}`, good, "../../rules", 1},
		{"error_page", good, `[{"message":"Not Found"}]`, "../../rules", 1},
		{"no_rules", good, good, t.TempDir(), 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			history := t.TempDir()
			for file, body := range map[string]string{"record.json": c.record, "result.json": c.result} {
				if body != "" {
					writeFile(t, history, file, body)
				}
			}
			out := filepath.Join(t.TempDir(), "gate")
			code, _, stderr := exec(t, "gate", "--history", history, "--run-id", "100", "--repo-dir", repo.dir, "--pr", "12",
				"--base", base, "--head", head, "--rules", c.rules, "--out", out)
			if code != c.code || stderr == "" {
				t.Errorf("code=%d stderr=%q", code, stderr)
			}
			assertNoFile(t, out)
		})
	}

	bad := t.TempDir()
	writeFile(t, bad, "severity.yaml", testSeverityRules)
	writeFile(t, bad, "review.yaml", strings.Replace(testReviewRules, "max_runs_per_pr: 5", "max_runs_per_pr: 0", 1))
	code, _, stderr := exec(t, "gate", "--history", "h", "--run-id", "100", "--repo-dir", repo.dir, "--pr", "12",
		"--base", base, "--head", head, "--rules", bad, "--out", filepath.Join(t.TempDir(), "gate"))
	if code != 1 || !strings.Contains(stderr, "max_runs_per_pr") {
		t.Errorf("bad rules: code=%d stderr=%q", code, stderr)
	}
}

func TestGateUsageErrors(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("a", 40)
	full := []string{"--history", "h", "--run-id", "1", "--repo-dir", "r", "--pr", "1",
		"--base", sha, "--head", sha, "--rules", "r", "--out", "o"}
	// 필수 플래그를 하나씩 뺀다.
	for i := 0; i < len(full); i += 2 {
		args := append(append([]string{"gate"}, full[:i]...), full[i+2:]...)
		if code, _, stderr := exec(t, args...); code != 2 || !strings.Contains(stderr, "reviewbot gate ") {
			t.Errorf("%s 없음: code=%d stderr=%q", full[i], code, stderr)
		}
	}
}
