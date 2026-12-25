package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/score/scoretest"
)

const (
	diffFixture     = "../../finding/testdata/basic.diff"
	findingsFixture = "../../finding/testdata/findings_ok.json"
	emptyFindings   = `{"findings":[]}`
)

func exec(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func assertNoFile(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("%s가 있으면 안 된다 (err=%v)", filepath.Base(p), err)
	}
}

func TestRunValidateToFile(t *testing.T) {
	out := filepath.Join(t.TempDir(), "result.json")
	code, stdout, stderr := exec(t, "validate", "--diff", diffFixture, "--findings", findingsFixture, "--out", out)
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte("}\n")) || !bytes.Contains(data, []byte("\n  \"accepted\"")) {
		t.Errorf("들여쓰기 2칸과 끝 줄바꿈이어야 한다:\n%s", data)
	}
	var res finding.Result
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	// findings_ok.json: 하나는 통과, 하나는 hunk 밖이라 버려진다. 버린 지적이 있어도 종료 코드는 0.
	if res.Version != 1 || len(res.Accepted) != 1 || len(res.Rejected) != 1 {
		t.Fatalf("%+v", res)
	}
	if got := res.Rejected[0].Reasons; len(got) != 1 || got[0] != finding.ReasonOutsideHunk {
		t.Errorf("reasons = %v", got)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(out), ".reviewbot-*")); len(left) != 0 {
		t.Errorf("임시 파일이 남았다: %v", left)
	}
}

func TestRunValidateToStdout(t *testing.T) {
	code, stdout, _ := exec(t, "validate", "--diff", diffFixture, "--findings", findingsFixture)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var res finding.Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	if len(res.Accepted) != 1 {
		t.Errorf("%+v", res)
	}
}

func TestRunValidateEmptyFindings(t *testing.T) {
	dir := t.TempDir()
	f := writeFile(t, dir, "f.json", emptyFindings)
	code, stdout, _ := exec(t, "validate", "--diff", diffFixture, "--findings", f)
	if code != 0 || !strings.Contains(stdout, `"accepted": []`) || !strings.Contains(stdout, `"rejected": []`) {
		t.Errorf("code=%d\n%s", code, stdout)
	}
}

func TestRunValidateDoesNotEscapeHTMLInResult(t *testing.T) {
	dir := t.TempDir()
	f := writeFile(t, dir, "f.json", `{"findings":[{"path":"app/main.go","start_line":3,"end_line":3,"severity":"low","category":"style","confidence":0.5,"body":"a <b> & c","evidence_lines":[3]}]}`)
	_, stdout, _ := exec(t, "validate", "--diff", diffFixture, "--findings", f)
	if !strings.Contains(stdout, `a &lt;b> & c`) {
		t.Errorf("무력화한 본문이 그대로 나와야 한다:\n%s", stdout)
	}
}

func TestRunInputErrors(t *testing.T) {
	dir := t.TempDir()
	notDiff := writeFile(t, dir, "notdiff.txt", "hello\n")
	truncated := writeFile(t, dir, "trunc.diff", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n")
	good := writeFile(t, dir, "good.json", emptyFindings)
	array := writeFile(t, dir, "array.json", `[]`)
	extra := writeFile(t, dir, "extra.json", `{"findings":[],"note":"x"}`)
	// 한도 경계: 정확히 1MiB는 통과, 1바이트 넘으면 1.
	atLimit := writeFile(t, dir, "atlimit.json", emptyFindings+strings.Repeat(" ", maxFindingsBytes-len(emptyFindings)))
	overFindings := writeFile(t, dir, "over.json", emptyFindings+strings.Repeat(" ", maxFindingsBytes-len(emptyFindings)+1))
	overDiff := writeFile(t, dir, "over.diff", strings.Repeat("x", maxDiffBytes+1))

	tests := []struct {
		name           string
		diff, findings string
		want           int
	}{
		{"지적 파일이 배열", diffFixture, array, 1},
		{"지적 파일 최상위 모르는 필드", diffFixture, extra, 1},
		{"diff 아님", notDiff, good, 1},
		{"잘린 hunk", truncated, good, 1},
		{"지적 파일 1MiB 초과", diffFixture, overFindings, 1},
		{"diff 20MiB 초과", overDiff, good, 1},
		{"지적 파일 1MiB 경계", diffFixture, atLimit, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(dir, "out-"+strings.ReplaceAll(tc.name, " ", "_")+".json")
			code, stdout, stderr := exec(t, "validate", "--diff", tc.diff, "--findings", tc.findings, "--out", out)
			if code != tc.want {
				t.Fatalf("code = %d, want %d (stderr=%q)", code, tc.want, stderr)
			}
			if tc.want == 1 {
				assertNoFile(t, out)
				if stdout != "" || strings.Count(strings.TrimSpace(stderr), "\n") != 0 || stderr == "" {
					t.Errorf("stderr는 한 줄, stdout은 비어야 한다: stdout=%q stderr=%q", stdout, stderr)
				}
			}
		})
	}
}

func TestRunInputErrorKeepsOldOutFileUntouched(t *testing.T) {
	dir := t.TempDir()
	out := writeFile(t, dir, "out.json", "old")
	bad := writeFile(t, dir, "bad.json", `[]`)
	if code, _, _ := exec(t, "validate", "--diff", diffFixture, "--findings", bad, "--out", out); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if b, _ := os.ReadFile(out); string(b) != "old" {
		t.Errorf("입력 오류인데 출력 파일이 바뀌었다: %q", b)
	}
}

func TestRunUsageErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	good := writeFile(t, dir, "good.json", emptyFindings)
	tests := []struct {
		name string
		args []string
	}{
		{"하위 명령 없음", nil},
		{"모르는 하위 명령", []string{"publish"}},
		{"--diff 없음", []string{"validate", "--findings", good}},
		{"--findings 없음", []string{"validate", "--diff", diffFixture}},
		{"모르는 플래그", []string{"validate", "--diff", diffFixture, "--findings", good, "--nope"}},
		{"남는 인자", []string{"validate", "--diff", diffFixture, "--findings", good, "extra"}},
		{"없는 diff 파일", []string{"validate", "--diff", missing, "--findings", good}},
		{"없는 지적 파일", []string{"validate", "--diff", diffFixture, "--findings", missing}},
		{"출력 폴더 없음", []string{"validate", "--diff", diffFixture, "--findings", good, "--out", filepath.Join(missing, "out.json")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := exec(t, tc.args...)
			if code != 2 {
				t.Fatalf("code = %d, want 2", code)
			}
			if stdout != "" || stderr == "" {
				t.Errorf("stdout=%q stderr=%q", stdout, stderr)
			}
		})
	}
}

func recordArgs(out string, extra ...string) []string {
	args := []string{
		"record", "--bot-version", "0123abc", "--trigger", "human", "--status", "success", "--data-scope", "internal",
		"--repository", "example/repo", "--pr", "7", "--review-sha", "deadbeef", "--prompt-version", "p1", "--rule-version", "r1",
		"--out", out,
	}
	return append(args, extra...)
}

func TestRunRecordWritesSpanLine(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out", "spans.jsonl")
	code, stdout, stderr := exec(t, recordArgs(out)...)
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	run, err := record.DecodeRun(strings.NewReader(`{"attrs":` + string(data) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Attrs.Validate(nil); err != nil {
		t.Fatalf("Validate 실패: %v", err)
	}
	if run.Attrs[record.TaskKey] != "example/repo#7" {
		t.Errorf("task_key = %v", run.Attrs[record.TaskKey])
	}
}

func TestRunRecordDefaultOut(t *testing.T) {
	t.Chdir(t.TempDir())
	args := recordArgs("unused")
	args = args[:len(args)-2] // --out 없이
	if code, _, stderr := exec(t, args...); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if _, err := os.Stat("out/spans.jsonl"); err != nil {
		t.Fatal(err)
	}
}

func TestRunRecordProviders(t *testing.T) {
	out := filepath.Join(t.TempDir(), "spans.jsonl")
	customer := recordArgs(out, "--data-scope", "customer", "--provider", "local")
	if code, _, stderr := exec(t, customer...); code != 1 || !strings.Contains(stderr, "외부 모델 제공자로 보낸 기록") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	assertNoFile(t, out)
	if code, _, stderr := exec(t, append(customer, "--internal-providers", "other,local")...); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestRunRecordFailures(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "spans.jsonl")
	file := writeFile(t, dir, "file", "")
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"검사 실패", recordArgs(out, "--status", "ok"), 1},
		{"인자 없음", []string{"record", "--out", out}, 1},
		{"모르는 플래그", recordArgs(out, "--nope"), 2},
		{"PR 번호가 숫자 아님", recordArgs(out, "--pr", "x"), 2},
		{"남는 인자", recordArgs(out, "extra"), 2},
		{"빈 출력 경로", recordArgs(""), 2},
		{"출력 폴더 자리에 파일", recordArgs(filepath.Join(file, "spans.jsonl")), 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := exec(t, tc.args...)
			if code != tc.want {
				t.Fatalf("code = %d, want %d (stderr=%q)", code, tc.want, stderr)
			}
			if stdout != "" || stderr == "" {
				t.Errorf("stdout=%q stderr=%q", stdout, stderr)
			}
			assertNoFile(t, out)
		})
	}
}

// scoreFixture는 지적 줄이 머지 전에 바뀌고 머지 뒤에 한 번 더 바뀐 저장소다.
func scoreFixture(t *testing.T) (common []string, dir string) {
	t.Helper()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := scoretest.New(t)
	review := r.Commit(at, map[string]*string{"a.go": scoretest.Text("one", "two")})
	merge := r.Commit(at.Add(time.Hour), map[string]*string{"a.go": scoretest.Text("one", "fixed")})
	r.Commit(at.Add(2*time.Hour), map[string]*string{"a.go": scoretest.Text("one", "fixed again")})
	dir = t.TempDir()
	findings := writeFile(t, dir, "result.json",
		`{"version":1,"accepted":[{"id":"f1","path":"a.go","start_line":2,"end_line":2}],"rejected":[]}`)
	comments := writeFile(t, dir, "comments.json",
		`[{"id":9,"user":{"type":"User"},"path":"a.go","side":"RIGHT","original_commit_id":"`+review+`","original_line":1}]`)
	return []string{
		"--repo", r.Dir, "--repository", "example/repo", "--pr", "7", "--merge-sha", merge,
		"--findings", findings, "--review-sha", review, "--comments", comments,
	}, dir
}

func TestRunScore(t *testing.T) {
	t.Parallel()
	common, dir := scoreFixture(t)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{score.AppliedBeforeMerge, []string{"score", "merged"}},
		{score.Outdated7d, []string{"score", "outdated", "--ref", "main"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := append(tc.args, common...)
			code, stdout, stderr := exec(t, args...)
			if code != 0 || stderr != "" {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			var rep score.Report
			if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
				t.Fatal(err)
			}
			if rep.Name != tc.name || rep.PRNumber != 7 || len(rep.Scores) != 2 {
				t.Fatalf("%s", stdout)
			}
			bot, human := rep.Scores[0], rep.Scores[1]
			if bot.Author != score.Bot || bot.Value == nil || !*bot.Value ||
				human.Author != score.Human || human.Value == nil || *human.Value {
				t.Errorf("%s", stdout)
			}
			out := filepath.Join(dir, tc.name+".json")
			if code, quiet, _ := exec(t, append(args, "--out", out)...); code != 0 || quiet != "" {
				t.Fatalf("code=%d stdout=%q", code, quiet)
			}
			if data, err := os.ReadFile(out); err != nil || string(data) != stdout {
				t.Errorf("파일 내용이 stdout과 다르다 (err=%v)", err)
			}
		})
	}
}

func TestRunScoreErrors(t *testing.T) {
	t.Parallel()
	common, dir := scoreFixture(t)
	bad := writeFile(t, dir, "bad.json", `{}`)
	missing := filepath.Join(dir, "missing")
	out := filepath.Join(dir, "out.json")
	merged := func(extra ...string) []string {
		return append(append([]string{"score", "merged", "--out", out}, common...), extra...)
	}
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"방식 없음", []string{"score"}, 2},
		{"모르는 방식", append([]string{"score", "later"}, common...), 2},
		{"대상 없음", []string{"score", "merged"}, 2},
		{"--ref 없는 outdated", append([]string{"score", "outdated"}, common...), 2},
		{"merged에 --ref", merged("--ref", "main"), 2},
		{"--pr 0", merged("--pr", "0"), 2},
		{"--review-sha 없이 --findings", merged("--review-sha", ""), 2},
		{"입력 둘 다 없음", merged("--findings", "", "--review-sha", "", "--comments", ""), 2},
		{"남는 인자", merged("extra"), 2},
		{"없는 지적 파일", merged("--findings", missing), 2},
		{"없는 댓글 파일", merged("--comments", missing), 2},
		{"지적 결과 형식 아님", merged("--findings", bad), 1},
		{"댓글 형식 아님", merged("--comments", bad), 1},
		{"없는 머지 커밋", merged("--merge-sha", strings.Repeat("0", 40)), 1},
		{"출력 폴더 없음", merged("--out", filepath.Join(missing, "out.json")), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := exec(t, tc.args...)
			if code != tc.want {
				t.Fatalf("code = %d, want %d (stderr=%q)", code, tc.want, stderr)
			}
			if stdout != "" || stderr == "" {
				t.Errorf("stdout=%q stderr=%q", stdout, stderr)
			}
			assertNoFile(t, out)
		})
	}
}

func TestRunContextPlanWired(t *testing.T) {
	for _, sub := range []string{"context", "plan", "verify", "gate"} {
		code, _, stderr := exec(t, sub)
		if code != 2 || !strings.Contains(stderr, "reviewbot "+sub+" ") {
			t.Errorf("%s: code=%d stderr=%q", sub, code, stderr)
		}
	}
}

const finderRunFile = `{"version":1,"stage":"finder","status":"failure","reason":"unknown_provider","provider":"p","request_model":"m",` +
	`"response_model":"","prompt_version":"p1","rule_version":"r1","started_at":"2000-01-01T00:00:00Z",` +
	`"ended_at":"2000-01-01T00:00:01Z","calls":0,"input_tokens":0,"output_tokens":0,"cost_usd":null}`

func modelRunArgs(runs, out string, extra ...string) []string {
	return append([]string{
		"record", "--bot-version", "0123abc", "--trigger", "human", "--data-scope", "internal",
		"--repository", "example/repo", "--pr", "7", "--review-sha", "deadbeef", "--model-runs", runs, "--out", out,
	}, extra...)
}

func TestRecordModelRunsCommand(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "finder.json", finderRunFile)
	out := filepath.Join(dir, "runs.jsonl")
	if code, _, stderr := exec(t, modelRunArgs(dir, out)...); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	run, err := record.DecodeRun(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if run.Attrs[record.ExecutionStatus] != "failure" || run.Attrs[record.LatencyMs] != int64(1000) || len(run.Steps) != 0 {
		t.Errorf("run = %+v", run)
	}
}

func TestRecordModelRunsErrors(t *testing.T) {
	cases := []struct {
		name, finder, verifier string
		extra                  []string
		want                   int
	}{
		{"status_twice", finderRunFile, "", []string{"--status", "success"}, 2},
		{"prompt_twice", finderRunFile, "", []string{"--prompt-version", "p"}, 2},
		{"rule_twice", finderRunFile, "", []string{"--rule-version", "r"}, 2},
		{"provider_twice", finderRunFile, "", []string{"--provider", "p"}, 2},
		{"no_finder", "", finderRunFile, nil, 2},
		{"unknown_field", strings.Replace(finderRunFile, "{", `{"extra":1,`, 1), "", nil, 1},
		{"version_2", strings.Replace(finderRunFile, `"version":1`, `"version":2`, 1), "", nil, 1},
		{"bad_verifier", finderRunFile, "x", nil, 1},
		{"invalid", strings.Replace(finderRunFile, `"failure"`, `"ok"`, 1), "", nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range map[string]string{"finder.json": c.finder, "verifier.json": c.verifier} {
				if body != "" {
					writeFile(t, dir, name, body)
				}
			}
			out := filepath.Join(dir, "runs.jsonl")
			if code, _, stderr := exec(t, modelRunArgs(dir, out, c.extra...)...); code != c.want {
				t.Errorf("code=%d want %d stderr=%q", code, c.want, stderr)
			}
			assertNoFile(t, out)
		})
	}
}

func TestRunDoccheckIsWired(t *testing.T) {
	code, stdout, stderr := exec(t, "doccheck")
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "reviewbot doccheck --context") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
