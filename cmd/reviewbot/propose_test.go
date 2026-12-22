package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/weekly"
)

var proposeWeek = weekly.Week{Year: 2026, Num: 50}

type proposeDirs struct{ records, labels, rejected, eval, out string }

// newProposeDirs는 W50에 머지 전후로 한 번도 바뀌지 않은 style 지적 20건이 있는 두 주다.
func newProposeDirs(t *testing.T) proposeDirs {
	t.Helper()
	root := t.TempDir()
	d := proposeDirs{
		records: filepath.Join(root, "records"), labels: filepath.Join(root, "labels"),
		rejected: filepath.Join(root, "rejected.yaml"), eval: filepath.Join(root, "eval"), out: filepath.Join(root, "out"),
	}
	for _, dir := range []string{d.records, d.labels, d.eval} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, d.rejected, "version: 1\nrejected: []\n")
	findings := make([]string, 20)
	for i := range findings {
		findings[i] = fmt.Sprintf(`{"id":"%016x","review_sha":"%040x","reviewed_at":"2026-12-07T00:00:00Z",`+
			`"rule_version":"r","category":"style","severity":"low","severity_raw":"low","confidence":0.9,`+
			`"form":"statement","grade":"confirmed_by_source","path":"a.go","start_line":1,"end_line":1,`+
			`"applied_before_merge":{"value":false},"outdated_7d":{"value":false}}`, i+1, 1)
	}
	record := func(week, prs string) {
		writeTestFile(t, filepath.Join(d.records, week+".json"), `{"version":1,"week":"`+week+`","prs":[`+prs+`]}`)
	}
	record("2026-W49", "")
	record("2026-W50", fmt.Sprintf(`{"repository":"example/repo","pr_number":7,"merge_sha":"%040x",`+
		`"merged_at":"2026-12-08T00:00:00Z","ready_at":"2026-12-07T00:00:00Z","first_human_review_at":null,`+
		`"findings":[%s],"human":[],"followup":null}`, 2, strings.Join(findings, ",")))
	return d
}

func (d proposeDirs) run(now time.Time) (int, string) {
	var stderr strings.Builder
	code := runPropose([]string{"--week", "2026-W50", "--records", d.records, "--labels", d.labels,
		"--rejected", d.rejected, "--eval", d.eval, "--rules", "../../rules", "--out", d.out}, now, &stderr)
	return code, stderr.String()
}

func ready() time.Time { return proposeWeek.End().Add(7 * 24 * time.Hour) }

// result는 성공한 실행의 proposal.json이다.
func (d proposeDirs) result(t *testing.T) weekly.Proposal {
	t.Helper()
	if code, stderr := d.run(ready()); code != exitOK {
		t.Fatalf("code = %d: %s", code, stderr)
	}
	var p weekly.Proposal
	if err := json.Unmarshal([]byte(readSource(t, filepath.Join(d.out, "proposal.json"))), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

const evalResult = `{"version":1,"runs":1,"configs":[
 {"key":"A","name":"NAME","provider":"p","model":"m","prompt_version":"pa","rule_version":"ra"},
 {"key":"B","name":"next","provider":"p","model":"m","prompt_version":"pb","rule_version":"rb"}],"cases":[],"skipped":[]}`

func TestProposeWritesFiles(t *testing.T) {
	d := newProposeDirs(t)
	writeTestFile(t, filepath.Join(d.eval, "2026-11-01.json"), strings.Replace(evalResult, "NAME", "older", 1))
	writeTestFile(t, filepath.Join(d.eval, "2026-12-10.json"), strings.Replace(evalResult, "NAME", "newer", 1))
	writeTestFile(t, filepath.Join(d.eval, "notes.json"), "{")
	p := d.result(t)
	if p.Action != "open" || p.Eval != "2026-12-10.json" || len(p.Proposals) != 1 || p.Proposals[0].ID != "disable:style" {
		t.Errorf("proposal = %+v", p)
	}
	body := readSource(t, filepath.Join(d.out, "proposal.md"))
	if !strings.Contains(body, "| A | `newer` | `pa` | `ra` |") || strings.Contains(body, "older") {
		t.Errorf("가장 뒤의 회귀 결과가 아니다:\n%s", body)
	}
	if got := readSource(t, filepath.Join(d.out, "summary.md")); !strings.Contains(got, "`disable:style`") {
		t.Error(got)
	}
}

func TestProposeTooEarly(t *testing.T) {
	d := newProposeDirs(t)
	code, stderr := d.run(ready().Add(-time.Second))
	checkFailure(t, code, exitInput, "", stderr, "Outdated 창이 끝나지 않았다")
	assertNoFile(t, d.out)
}

func TestProposeNoRecords(t *testing.T) {
	for _, week := range []string{"2026-W49", "2026-W50"} {
		d := newProposeDirs(t)
		if err := os.Remove(filepath.Join(d.records, week+".json")); err != nil {
			t.Fatal(err)
		}
		if p := d.result(t); p.Action != "none" || p.Reason != "no_records" {
			t.Errorf("%s 없음: %+v", week, p)
		}
		assertNoFile(t, filepath.Join(d.out, "proposal.md"))
		readSource(t, filepath.Join(d.out, "summary.md"))
	}
}

func TestProposeNeedsRejectedFile(t *testing.T) {
	d := newProposeDirs(t)
	if err := os.Remove(d.rejected); err != nil {
		t.Fatal(err)
	}
	code, stderr := d.run(ready())
	checkFailure(t, code, exitUsage, "", stderr, "rejected.yaml")
	assertNoFile(t, d.out)
}

func TestProposeFailures(t *testing.T) {
	evalFile := func(body string) func(*testing.T, proposeDirs) {
		return func(t *testing.T, d proposeDirs) {
			writeTestFile(t, filepath.Join(d.eval, "2026-12-10.json"), body)
		}
	}
	remove := func(pick func(proposeDirs) string) func(*testing.T, proposeDirs) {
		return func(t *testing.T, d proposeDirs) {
			if err := os.RemoveAll(pick(d)); err != nil {
				t.Fatal(err)
			}
		}
	}
	good := strings.Replace(evalResult, "NAME", "base", 1)
	for name, c := range map[string]struct {
		setup func(*testing.T, proposeDirs)
		code  int
		want  string
	}{
		"기록 형식": {func(t *testing.T, d proposeDirs) {
			writeTestFile(t, filepath.Join(d.records, "2026-W49.json"), "{")
		}, exitInput, "2026-W49.json"},
		"라벨 형식": {func(t *testing.T, d proposeDirs) {
			writeTestFile(t, filepath.Join(d.labels, "2026-W50.yaml"), "version: 2\n")
		}, exitInput, "2026-W50.yaml"},
		"거절 형식": {func(t *testing.T, d proposeDirs) {
			writeTestFile(t, d.rejected, "version: 1\n")
		}, exitInput, "rejected.yaml"},
		"평가 형식":     {evalFile("{"), exitInput, "2026-12-10.json"},
		"평가 모르는 필드": {evalFile(strings.Replace(good, `"runs":1`, `"extra":1`, 1)), exitInput, "모르는 필드"},
		"평가 뒤 내용":   {evalFile(good + "{}"), exitInput, "뒤에 내용"},
		"평가 판":      {evalFile(strings.Replace(good, `"version":1`, `"version":2`, 1)), exitInput, "version"},
		"평가 설정 키":   {evalFile(strings.Replace(good, `"key":"B"`, `"key":"C"`, 1)), exitInput, "configs.key"},
		"평가 회차 설정": {evalFile(strings.Replace(good, `"cases":[]`, `"cases":[{"case":"c","runs":[{"config":"@x"}]}]`, 1)),
			exitInput, "runs.config"},
		"평가 이름":     {evalFile(strings.Replace(evalResult, "NAME", "a` @someone", 1)), exitInput, "제어 문자"},
		"평가 사례 이름":  {evalFile(strings.Replace(good, `"cases":[]`, `"cases":[{"case":"a|b"}]`, 1)), exitInput, "제어 문자"},
		"기록 폴더 없음":  {remove(func(d proposeDirs) string { return d.records }), exitUsage, "records"},
		"라벨 폴더 없음":  {remove(func(d proposeDirs) string { return d.labels }), exitUsage, "labels"},
		"평가 폴더 없음":  {remove(func(d proposeDirs) string { return d.eval }), exitUsage, "eval"},
		"출력 폴더가 있음": {func(t *testing.T, d proposeDirs) { writeTestFile(t, d.out, "x") }, exitUsage, "이미 있다"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newProposeDirs(t)
			c.setup(t, d)
			code, stderr := d.run(ready())
			checkFailure(t, code, c.code, "", stderr, c.want)
			if _, err := os.Stat(filepath.Join(d.out, "proposal.json")); err == nil {
				t.Error("실패했는데 출력이 있다")
			}
		})
	}
}

func TestProposeUsage(t *testing.T) {
	code, stdout, stderr := runCLI("propose", "--week", "2026-W50")
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "reviewbot propose --week") {
		t.Errorf("code = %d, stderr = %q", code, stderr)
	}
}
