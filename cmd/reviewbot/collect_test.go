package main

import (
	"encoding/json"
	"fmt"
	"os"
	stdexec "os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/score/scoretest"
	"github.com/bot-loop/review-bot/weekly"
)

// 2026-W02(1월 5일~11일)의 목요일에 머지한 PR이다.
var (
	collectMergedAt = time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	collectNow      = collectMergedAt.AddDate(0, 0, 30)
	collectWeek     = weekly.Week{Year: 2026, Num: 2}
)

const collectFindingID = "00000000000000aa"

type collectCase struct {
	t                  *testing.T
	repo               *scoretest.Repo
	review, merge, fix string
	in, out            string
}

// newCollectCase는 리뷰한 커밋의 둘째 줄을 고쳐 머지하고, 하루 뒤 그 줄을 다시 고친 저장소와
// fetch-week.sh의 출력 폴더를 만든다.
func newCollectCase(t *testing.T) *collectCase {
	t.Helper()
	dir, shas := fixture(t, "collect", func(dir string) [3]string {
		r := scoretest.New(t)
		at := collectMergedAt
		// 머지 커밋의 부모까지만 받은 clone도 얕은 clone이 되게 앞선 커밋을 하나 둔다.
		r.Commit(at.AddDate(0, 0, -4), map[string]*string{"base.go": scoretest.Text("base")})
		r.Commit(at.AddDate(0, 0, -3), map[string]*string{"a.go": scoretest.Text("one")})
		r.Git(at, "checkout", "--quiet", "-b", "pr")
		review := r.Commit(at.AddDate(0, 0, -2), map[string]*string{"a.go": scoretest.Text("one", "bad")})
		r.Git(at, "checkout", "--quiet", "main")
		merge := r.CommitMessage(at, "add two (#7)", map[string]*string{"a.go": scoretest.Text("one", "two")})
		fix := r.CommitMessage(at.AddDate(0, 0, 1), "fix: two", map[string]*string{"a.go": scoretest.Text("one", "fixed")})
		if err := os.CopyFS(dir, os.DirFS(r.Dir)); err != nil {
			t.Fatal(err)
		}
		return [3]string{review, merge, fix}
	})

	root := t.TempDir()
	c := &collectCase{t: t, repo: scoretest.Open(t, dir), review: shas[0], merge: shas[1], fix: shas[2],
		in: filepath.Join(root, "week"), out: filepath.Join(root, "2026-W02.json")}
	c.write("pulls.json", c.pulls(c.merge))
	c.write("pr-7/events.json", `[[{"event":"ready_for_review","created_at":"2026-01-06T00:00:00Z"}]]`)
	c.write("pr-7/reviews.json", `[[{"state":"COMMENTED","submitted_at":"2026-01-06T05:00:00Z","user":{"login":"reviewer","type":"User"}}]]`)
	c.write("pr-7/comments.json", fmt.Sprintf(
		`[{"id":5,"path":"a.go","original_commit_id":%q,"original_line":2,"side":"RIGHT","user":{"type":"User"}}]`, c.review))
	c.artifact("1767700000-1", c.result(collectFindingID))
	return c
}

// pulls는 PR 7, 다른 주에 머지한 PR 6, 머지하지 않은 PR 5를 담고 PR 7을 두 번 담는다.
func (c *collectCase) pulls(merge string) string {
	seven := fmt.Sprintf(`{"number":7,"title":"add two","created_at":"2026-01-05T00:00:00Z",`+
		`"merged_at":"2026-01-08T12:00:00Z","merge_commit_sha":%q,"user":{"login":"author"}}`, merge)
	return fmt.Sprintf(`[[%s,{"number":6,"merged_at":"2026-01-02T00:00:00Z"},{"number":5,"merged_at":null}],[%s]]`, seven, seven)
}

func (c *collectCase) write(name, body string) {
	c.t.Helper()
	p := filepath.Join(c.in, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		c.t.Fatal(err)
	}
	writeTestFile(c.t, p, body)
}

func (c *collectCase) result(id string) string {
	return fmt.Sprintf(`{"version":1,"review_sha":%q,"rule_version":"rules-1","accepted":[{"id":%q,"path":"a.go",`+
		`"start_line":2,"end_line":2,"severity":"high","severity_raw":"critical","category":"correctness",`+
		`"confidence":0.9,"body":"틀림","evidence_lines":[2],"counterexample":"","form":"statement",`+
		`"grade":"confirmed_by_source"}],"withheld":[],"rejected":[]}`, c.review, id)
}

func (c *collectCase) artifact(dir, result string) {
	c.t.Helper()
	c.write("pr-7/results/"+dir+"/artifact.zip", string(zipBytes(c.t, zipEntry{name: "result.json", body: result})))
}

func (c *collectCase) removeResults() {
	c.t.Helper()
	p := filepath.Join(c.in, "pr-7", "results")
	if err := os.RemoveAll(p); err != nil {
		c.t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		c.t.Fatal(err)
	}
}

func (c *collectCase) run(now time.Time, extra ...string) (int, string) {
	c.t.Helper()
	args := append([]string{"--week", "2026-W02", "--repository", "example/repo", "--repo", c.repo.Dir,
		"--ref", "main", "--in", c.in, "--rules", "../../rules", "--out", c.out}, extra...)
	var stderr strings.Builder
	code := runCollect(args, now, &stderr)
	return code, stderr.String()
}

func (c *collectCase) record(now time.Time) weekly.Record {
	c.t.Helper()
	if code, stderr := c.run(now); code != exitOK {
		c.t.Fatalf("code = %d: %s", code, stderr)
	}
	rec, err := weekly.DecodeRecord([]byte(readSource(c.t, c.out)), collectWeek)
	if err != nil {
		c.t.Fatal(err)
	}
	return rec
}

func isTrue(d *weekly.Decision) bool { return d != nil && d.Value != nil && *d.Value }

func TestCollectWritesRecord(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	rec := c.record(collectNow)
	if len(rec.PRs) != 1 || rec.PRs[0].PRNumber != 7 || len(rec.PRs[0].Findings) != 1 || len(rec.PRs[0].Human) != 1 {
		t.Fatalf("기록 = %+v", rec)
	}
	pr := rec.PRs[0]
	f := pr.Findings[0]
	if f.ReviewSHA != c.review || !f.ReviewedAt.Equal(time.Unix(1767700000, 0)) || f.RuleVersion != "rules-1" ||
		!isTrue(f.Applied) || !isTrue(f.Outdated) {
		t.Errorf("지적 = %+v", f)
	}
	if h := pr.Human[0]; h.ID != "comment-5" || !isTrue(h.Applied) || !isTrue(h.Outdated) {
		t.Errorf("사람 댓글 = %+v", h)
	}
	if fu := pr.Followup; fu == nil || len(fu.Candidates) != 1 || fu.Candidates[0].Kind != score.Fix ||
		!slices.Equal(fu.Candidates[0].CoveredBy, []string{collectFindingID}) || len(fu.Candidates[0].CoveredUnknown) != 0 {
		t.Errorf("followup = %+v", pr.Followup)
	}
	ready := time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC)
	if pr.MergeSHA != c.merge || !pr.ReadyAt.Equal(ready) ||
		pr.FirstHumanReviewAt == nil || !pr.FirstHumanReviewAt.Equal(ready.Add(5*time.Hour)) {
		t.Errorf("PR = %+v", pr)
	}
}

func TestCollectKeepsOldFindings(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	c.record(collectNow)
	c.removeResults() // artifact 만료
	rec := c.record(collectNow)
	if got := rec.PRs[0].Findings; len(got) != 1 || got[0].ID != collectFindingID || !isTrue(got[0].Applied) {
		t.Errorf("지적 = %+v", got)
	}
}

func TestCollectKeepsOtherRepositories(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	rec := c.record(collectNow)
	other := rec.PRs[0]
	other.Repository, other.Followup = "other/repo", nil
	rec.PRs = []weekly.PR{other}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, c.out, string(data))
	got := c.record(collectNow)
	if len(got.PRs) != 2 || got.PRs[0].Repository != "example/repo" || got.PRs[1].Repository != "other/repo" ||
		got.PRs[1].Followup != nil {
		t.Errorf("기록 = %+v", got.PRs)
	}
}

func TestCollectKeepsEarliestReview(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	reviewedAt := func(dirs ...string) int64 {
		t.Helper()
		c.removeResults()
		for _, d := range dirs {
			c.artifact(d, c.result(collectFindingID))
		}
		got := c.record(collectNow).PRs[0].Findings
		if len(got) != 1 {
			t.Fatalf("지적 = %+v", got)
		}
		return got[0].ReviewedAt.Unix()
	}
	if got := reviewedAt("1767800000-2"); got != 1767800000 {
		t.Errorf("첫 실행 = %d", got)
	}
	if got := reviewedAt("1767700000-1", "1767900000-3"); got != 1767700000 {
		t.Errorf("기존 기록보다 이른 리뷰 = %d", got)
	}
	if got := reviewedAt("1767900000-3"); got != 1767700000 {
		t.Errorf("기존 기록보다 늦은 리뷰 = %d", got)
	}
}

func TestCollectOpenWindows(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	pr := c.record(collectMergedAt.AddDate(0, 0, 6)).PRs[0]
	if f := pr.Findings[0]; !isTrue(f.Applied) || f.Outdated != nil || pr.Followup != nil || pr.Human[0].Outdated != nil {
		t.Errorf("6일 뒤 = %+v", pr)
	}
	pr = c.record(collectMergedAt.AddDate(0, 0, 8)).PRs[0]
	if f := pr.Findings[0]; !isTrue(f.Outdated) || pr.Followup != nil {
		t.Errorf("8일 뒤 = %+v", pr)
	}
	if pr = c.record(collectNow).PRs[0]; pr.Followup == nil {
		t.Errorf("30일 뒤 = %+v", pr)
	}
}

// 창이 안 끝난 것이 아닌 채점 오류는 null로 바꾸지 않고 실패한다.
func TestCollectFailsOnMissingCommit(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		setup func(c *collectCase) []string
		days  int // 머지 뒤 지난 날
		want  string
	}{
		"applied: 머지 커밋이 없음": {func(c *collectCase) []string {
			c.write("pulls.json", c.pulls(strings.Repeat("0", 40)))
			return nil
		}, 30, "저장소에 없다"},
		// 14일 창이 열려 있어 followup은 브랜치를 읽지 않는다. outdated 오류만 남는다.
		"outdated: 브랜치가 없음": {func(*collectCase) []string { return []string{"--ref", "none"} }, 8, "rev-list"},
		"followup: first-parent 밖": {func(c *collectCase) []string {
			// side의 첫째 부모 이력에는 머지 커밋이 없고, 머지 커밋으로 들어오기만 한다.
			at := collectMergedAt.AddDate(0, 0, 2)
			c.repo.Git(at, "checkout", "--quiet", "-b", "side", c.merge+"^1")
			c.repo.Commit(at, map[string]*string{"b.go": scoretest.Text("b")})
			c.repo.Git(at, "merge", "--quiet", "--no-ff", "-m", "merge main", c.merge)
			return []string{"--ref", "side"}
		}, 30, "first-parent"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCollectCase(t)
			code, stderr := c.run(collectMergedAt.AddDate(0, 0, tc.days), tc.setup(c)...)
			checkFailure(t, code, exitInput, "", stderr, tc.want)
			assertNoFile(t, c.out)
		})
	}
}

func TestCollectFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		setup func(c *collectCase)
		extra []string
		code  int
		want  string
	}{
		"pulls 없음":       {func(c *collectCase) { removeAll(c, "pulls.json") }, nil, exitUsage, "pulls.json"},
		"pulls 해석 불가":    {func(c *collectCase) { c.write("pulls.json", "{") }, nil, exitInput, "PR 목록"},
		"작성자 없음":         {func(c *collectCase) { c.write("pulls.json", `[[{"number":7,"merged_at":"2026-01-08T12:00:00Z"}]]`) }, nil, exitInput, "user"},
		"PR 폴더 없음":       {func(c *collectCase) { removeAll(c, "pr-7") }, nil, exitUsage, "reviews.json"},
		"events 없음":      {func(c *collectCase) { removeAll(c, "pr-7/events.json") }, nil, exitUsage, "events.json"},
		"reviews 해석 불가":  {func(c *collectCase) { c.write("pr-7/reviews.json", "{") }, nil, exitInput, "reviews.json"},
		"comments 없음":    {func(c *collectCase) { removeAll(c, "pr-7/comments.json") }, nil, exitUsage, "comments.json"},
		"comments 해석 불가": {func(c *collectCase) { c.write("pr-7/comments.json", "{") }, nil, exitInput, "리뷰 댓글"},
		"results 없음":     {func(c *collectCase) { removeAll(c, "pr-7/results") }, nil, exitUsage, "results"},
		"폴더 이름":          {func(c *collectCase) { c.artifact("latest", c.result(collectFindingID)) }, nil, exitInput, "<시각>-<id>"},
		"zip이 아님":        {func(c *collectCase) { c.write("pr-7/results/1767700000-1/artifact.zip", "no") }, nil, exitInput, "zip"},
		"result 형식": {func(c *collectCase) { c.artifact("1767700000-1", `{"version":2,"accepted":[]}`) },
			nil, exitInput, "result.json"},
		"result 값":   {func(c *collectCase) { c.artifact("1767700000-1", c.result("short")) }, nil, exitInput, "검사를 통과하지"},
		"저장소 이름":     {func(*collectCase) {}, []string{"--repository", "example"}, exitInput, "repository"},
		"measure 없음": {func(*collectCase) {}, []string{"--rules", "testdata"}, exitUsage, "measure.yaml"},
		"주 형식":       {func(*collectCase) {}, []string{"--week", "2026-2"}, exitUsage, "2026-W52"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCollectCase(t)
			tc.setup(c)
			code, stderr := c.run(collectNow, tc.extra...)
			checkFailure(t, code, tc.code, "", stderr, tc.want)
			assertNoFile(t, c.out)
		})
	}
}

func removeAll(c *collectCase, name string) {
	c.t.Helper()
	if err := os.RemoveAll(filepath.Join(c.in, name)); err != nil {
		c.t.Fatal(err)
	}
}

func TestCollectKeepsRecordOnFailure(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	c.record(collectNow)
	before := readSource(t, c.out)
	c.write("pr-7/results/1767700000-1/artifact.zip", "no")
	if code, stderr := c.run(collectNow); code != exitInput || readSource(t, c.out) != before {
		t.Errorf("code = %d: %s", code, stderr)
	}
	writeTestFile(t, c.out, "{")
	code, stderr := c.run(collectNow)
	checkFailure(t, code, exitInput, "", stderr, "2026-W02.json")
	if readSource(t, c.out) != "{" {
		t.Error("읽지 못한 기존 기록을 덮어썼다")
	}
}

func TestCollectRejectsOpenWeek(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	code, stderr := c.run(collectWeek.End().Add(-time.Second))
	checkFailure(t, code, exitInput, "", stderr, "끝나지 않았다")
	assertNoFile(t, c.out)
}

func TestCollectUsage(t *testing.T) {
	t.Parallel()
	code, _, stderr := runCLI("collect")
	if code != exitUsage || !strings.Contains(stderr, "reviewbot collect --week") {
		t.Errorf("code = %d: %s", code, stderr)
	}
}

func TestFirstHumanReview(t *testing.T) {
	t.Parallel()
	ready := time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC)
	merged := ready.Add(48 * time.Hour)
	at := func(d time.Duration) string { return ready.Add(d).Format(time.RFC3339) }
	review := func(login, kind, state string, d time.Duration) string {
		return fmt.Sprintf(`{"state":%q,"submitted_at":%q,"user":{"login":%q,"type":%q}}`, state, at(d), login, kind)
	}
	person := func(d time.Duration) string { return review("reviewer", "User", "APPROVED", d) }
	for name, tc := range map[string]struct {
		reviews string
		want    string // 비면 없음
	}{
		"사람":          {person(time.Hour), at(time.Hour)},
		"가장 이른 것":     {person(3*time.Hour) + "," + person(2*time.Hour) + "," + person(4*time.Hour), at(2 * time.Hour)},
		"봇":           {review("bot", "Bot", "COMMENTED", time.Hour), ""},
		"작성자":         {review("author", "User", "COMMENTED", time.Hour), ""},
		"PENDING":     {review("reviewer", "User", "PENDING", time.Hour), ""},
		"제출 전":        {`{"state":"COMMENTED","user":{"login":"reviewer","type":"User"}}`, ""},
		"계정 없음":       {fmt.Sprintf(`{"state":"COMMENTED","submitted_at":%q,"user":null}`, at(time.Hour)), ""},
		"머지 시각":       {person(48 * time.Hour), at(48 * time.Hour)},
		"머지 뒤":        {person(48*time.Hour + time.Second), ""},
		"ready보다 이르면": {person(-time.Hour), at(0)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var reviews []prReview
			if err := json.Unmarshal([]byte("["+tc.reviews+"]"), &reviews); err != nil {
				t.Fatal(err)
			}
			got := ""
			if first := firstHumanReview(reviews, "author", ready, merged); first != nil {
				got = first.Format(time.RFC3339)
			}
			if got != tc.want {
				t.Errorf("= %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadyAtUsesLastReadyEvent(t *testing.T) {
	t.Parallel()
	created := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	event := func(name string, h int) issueEvent {
		return issueEvent{Event: name, CreatedAt: created.Add(time.Duration(h) * time.Hour)}
	}
	events := []issueEvent{event("ready_for_review", 5), event("labeled", 9), event("ready_for_review", 3)}
	if got := readyAt(created, events); !got.Equal(created.Add(5 * time.Hour)) {
		t.Errorf("readyAt = %s", got)
	}
	if got := readyAt(created, events[1:2]); !got.Equal(created) {
		t.Errorf("이벤트가 없으면 = %s", got)
	}
}

// shallow는 --repo를 리뷰한 커밋이 없는 얕은 clone으로 바꾼다.
func (c *collectCase) shallow() {
	c.t.Helper()
	clone := filepath.Join(c.t.TempDir(), "clone")
	c.repo.Git(collectNow, "clone", "--quiet", "--depth", "3", "--single-branch", "--branch", "main",
		"file://"+c.repo.Dir, clone)
	c.repo.Dir = clone
	if got := c.repo.Git(collectNow, "rev-parse", "--is-shallow-repository"); got != "true" {
		c.t.Fatalf("얕은 clone이 아니다: %s", got)
	}
}

// 리뷰한 커밋이 없는 얕은 clone에서 다시 실행해도 앞선 실행의 채점 값은 남는다.
func TestCollectKeepsScoresOnShallowClone(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	first := c.record(collectNow).PRs[0]
	c.shallow()
	pr := c.record(collectNow).PRs[0]
	if f := pr.Findings[0]; !isTrue(f.Applied) || !isTrue(f.Outdated) {
		t.Errorf("지적 = applied %+v, outdated %+v", f.Applied, f.Outdated)
	}
	if h := pr.Human[0]; !isTrue(h.Applied) || !isTrue(h.Outdated) {
		t.Errorf("사람 댓글 = applied %+v, outdated %+v", h.Applied, h.Outdated)
	}
	if !reflect.DeepEqual(pr, first) {
		a, _ := json.Marshal(first)
		b, _ := json.Marshal(pr)
		t.Errorf("다시 만든 기록이 다르다:\n%s\n%s", a, b)
	}
}

// 커밋이 있으면 기존 값이 아니라 다시 잰 값을 적는다.
func TestCollectRescoresWhenCommitPresent(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	c.record(collectNow)
	writeTestFile(t, c.out, strings.ReplaceAll(readSource(t, c.out), `"value": true`, `"value": false`))
	if strings.Contains(readSource(t, c.out), `"value": true`) {
		t.Fatal("기록의 값을 바꾸지 못했다")
	}
	pr := c.record(collectNow).PRs[0]
	if f := pr.Findings[0]; !isTrue(f.Applied) || !isTrue(f.Outdated) || !isTrue(pr.Human[0].Applied) || !isTrue(pr.Human[0].Outdated) {
		t.Errorf("PR = %+v", pr)
	}
}

// 자리를 찾은 지적은 이번 값이 맞다. 찾지 못한 지적만 같은 후보의 앞선 값에서 가져온다.
func TestKeepCoveredOnlyUnlocated(t *testing.T) {
	t.Parallel()
	old := weekly.PR{
		Findings: []weekly.Finding{{ID: "aa"}, {ID: "bb"}, {ID: "cc"}, {ID: "ee"}},
		Followup: &score.Followup{Candidates: []score.Candidate{
			{ID: "miss-1", CoveredBy: []string{"aa", "bb"}, CoveredUnknown: []string{"ee"}},
			{ID: "miss-3", CoveredBy: []string{"bb"}},
		}},
	}
	missing := []string{"bb", "cc", "ee", "ff"}
	cur := &score.Followup{Candidates: []score.Candidate{
		{ID: "miss-1", CoveredBy: []string{"dd"}, CoveredUnknown: missing},
		{ID: "miss-2", CoveredBy: []string{}, CoveredUnknown: missing},
		{ID: "miss-3", CoveredBy: []string{}, CoveredUnknown: missing},
	}}
	keepCovered(old, cur)
	if got := cur.Candidates[0].CoveredBy; !slices.Equal(got, []string{"bb", "dd"}) {
		t.Errorf("같은 후보 = %v", got)
	}
	if got := cur.Candidates[1].CoveredBy; len(got) != 0 {
		t.Errorf("새 후보 = %v", got)
	}
	// cc는 앞선 실행에서 덮지 않았다고 판정했다. ee는 그때도 판정하지 못했고 ff는 그 뒤에 생긴 지적이다.
	for i, want := range [][]string{
		{"ee", "ff"},
		missing,
		{"cc", "ee", "ff"}, // covered_unknown이 없던 기록
	} {
		if got := cur.Candidates[i].CoveredUnknown; !slices.Equal(got, want) {
			t.Errorf("%s 판정 불가 = %v, want %v", cur.Candidates[i].ID, got, want)
		}
	}
}

// 앞선 값이 없으면 커밋 없음은 그대로 판정 불가로 적는다.
func TestCollectRecordsMissingReviewCommit(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	c.shallow()
	pr := c.record(collectNow).PRs[0]
	for _, d := range []*weekly.Decision{pr.Findings[0].Applied, pr.Findings[0].Outdated, pr.Human[0].Applied, pr.Human[0].Outdated} {
		if d == nil || d.Value != nil || d.Undecidable != score.ReasonCommitMissing {
			t.Errorf("채점 = %+v", d)
		}
	}
}

// 첫 채점의 clone에 리뷰한 커밋이 없으면 지적이 후보 줄을 덮었는지 판정 불가로 남기고, 커밋이 있는 clone에서 채운다.
func TestCollectMarksUnknownCoverageOnFirstShallowRun(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	full := c.repo.Dir
	check := func(step string, covered, unknown []string) {
		t.Helper()
		fu := c.record(collectNow).PRs[0].Followup
		if fu == nil || len(fu.Candidates) != 1 || !slices.Equal(fu.Candidates[0].CoveredBy, covered) ||
			!slices.Equal(fu.Candidates[0].CoveredUnknown, unknown) {
			t.Fatalf("%s: followup = %+v", step, fu)
		}
	}
	id, later := collectFindingID, "00000000000000bb"
	c.shallow()
	shallow := c.repo.Dir
	check("첫 채점", nil, []string{id})
	check("커밋 없이 다시", nil, []string{id})
	c.repo.Dir = full
	check("커밋 있는 clone", []string{id}, nil)
	// 앞선 실행 뒤에 생긴 지적은 앞선 판정이 없다.
	c.artifact("1767700001-2", c.result(later))
	c.repo.Dir = shallow
	check("새 지적", []string{id}, []string{later})
}

// pulls.json에 없는 PR은 다시 채점할 수 없다. 채점이 덜 끝났으면 실패하고 기록을 그대로 둔다.
func TestCollectRejectsUnfinishedPRMissingFromInput(t *testing.T) {
	t.Parallel()
	for name, days := range map[string]int{"outdated와 followup 전": 6, "followup 전": 8} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCollectCase(t)
			c.record(collectMergedAt.AddDate(0, 0, days))
			before := readSource(t, c.out)
			c.write("pulls.json", `[[]]`)
			code, stderr := c.run(collectNow)
			checkFailure(t, code, exitInput, "", stderr, "PR 7")
			if readSource(t, c.out) != before {
				t.Error("기록이 바뀌었다")
			}
		})
	}
}

func TestCollectKeepsFinishedPRMissingFromInput(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	first := c.record(collectNow)
	c.write("pulls.json", `[[]]`)
	if got := c.record(collectNow); !reflect.DeepEqual(got, first) {
		t.Errorf("기록 = %+v", got)
	}
}

// 작성자 우선 표시에서는 봇의 리뷰 댓글이 없다. 봇 지적은 artifact의 result.json으로 채점한다.
func TestCollectScoresFindingsWithoutReviewComments(t *testing.T) {
	t.Parallel()
	c := newCollectCase(t)
	c.write("pr-7/comments.json", `[]`)
	pr := c.record(collectNow).PRs[0]
	if len(pr.Human) != 0 || len(pr.Findings) != 1 || !isTrue(pr.Findings[0].Applied) || !isTrue(pr.Findings[0].Outdated) {
		t.Errorf("PR = %+v", pr)
	}
}

// fetchWeek는 script를 셸로 쓰는 가짜 gh를 PATH에 두고 fetch-week.sh를 실행한다.
func fetchWeek(t *testing.T, script, out string) ([]byte, error) {
	t.Helper()
	bin := t.TempDir()
	writeFile(t, bin, "gh", "#!/bin/sh\n"+script)
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := stdexec.Command("bash", "../../scripts/fetch-week.sh", "o/r", "main", "2026-01-05", "2026-01-12", out)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return cmd.CombinedOutput()
}

func TestFetchWeekStopsOnError(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "week")
	// 둘째 요청(reviews)만 실패한다. 뒤의 요청은 성공하므로 set -e가 없으면 0으로 끝난다.
	msg, err := fetchWeek(t, `case "$*" in
*"pulls?"*) echo '[[{"number":7,"merged_at":"2026-01-08T00:00:00Z"}]]' ;;
*/reviews*) exit 1 ;;
*/artifacts?*) echo '[{"artifacts":[]}]' ;;
*) echo '[[]]' ;;
esac
`, out)
	if err == nil {
		t.Fatalf("요청이 실패했는데 종료 코드가 0이다: %s", msg)
	}
	assertNoFile(t, filepath.Join(out, "pr-7", "events.json"))
}

func TestFetchWeekFiltersArtifacts(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "week")
	artifact := func(id int, expired bool, head int) string {
		return fmt.Sprintf(`{"id":%d,"expired":%t,"created_at":"2026-01-06T00:00:00Z",`+
			`"workflow_run":{"repository_id":1,"head_repository_id":%d}}`, id, expired, head)
	}
	script := fmt.Sprintf(`case "$*" in
*"pulls?"*) echo '[[{"number":7,"merged_at":"2026-01-05T00:00:00Z"},{"number":8,"merged_at":"2026-01-12T00:00:00Z"},{"number":9,"merged_at":null}]]' ;;
*/artifacts?*) echo '[{"artifacts":[%s,%s,%s]}]' ;;
*/zip) echo zip ;;
*) echo '[[]]' ;;
esac
`, artifact(1, false, 1), artifact(2, true, 1), artifact(3, false, 2))
	if msg, err := fetchWeek(t, script, out); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	names := func(dir string) (got []string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			got = append(got, e.Name())
		}
		return got
	}
	if got := names(filepath.Join(out, "pr-7", "results")); !slices.Equal(got, []string{"1767657600-1"}) {
		t.Errorf("내려받은 artifact = %v", got)
	}
	if got := names(out); !slices.Equal(got, []string{"numbers", "pr-7", "pulls.json"}) {
		t.Errorf("출력 = %v", got)
	}
	if msg, err := fetchWeek(t, script, out); err == nil {
		t.Errorf("이미 있는 출력 폴더에 썼다: %s", msg)
	}
}

// 페이지를 넘기는 사이 같은 PR이나 artifact가 두 번 올 수 있다.
func TestFetchWeekSkipsDuplicates(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "week")
	msg, err := fetchWeek(t, `case "$*" in
*"pulls?"*) echo '[[{"number":7,"merged_at":"2026-01-08T00:00:00Z"}],[{"number":7,"merged_at":"2026-01-08T00:00:00Z"}]]' ;;
*/artifacts?*) a='{"artifacts":[{"id":1,"expired":false,"created_at":"2026-01-06T00:00:00Z","workflow_run":{"repository_id":1,"head_repository_id":1}}]}'
  echo "[$a,$a]" ;;
*/zip) echo zip ;;
*) echo '[[]]' ;;
esac
`, out)
	if err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	if got := readSource(t, filepath.Join(out, "numbers")); got != "7\n" {
		t.Errorf("PR 번호 = %q", got)
	}
	if got := readSource(t, filepath.Join(out, "pr-7", "ids")); got != "1 1767657600\n" {
		t.Errorf("artifact = %q", got)
	}
}

// 받을 artifact가 없어도 이미 있는 출력 폴더에는 쓰지 않는다.
func TestFetchWeekRefusesExistingOutput(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	msg, err := fetchWeek(t, `case "$*" in
*"pulls?"*) echo '[[{"number":7,"merged_at":"2026-01-08T00:00:00Z"}]]' ;;
*/artifacts?*) echo '[{"artifacts":[]}]' ;;
*) echo '[[]]' ;;
esac
`, out)
	if err == nil {
		t.Errorf("이미 있는 출력 폴더에 썼다: %s", msg)
	}
	assertNoFile(t, filepath.Join(out, "pulls.json"))
}
