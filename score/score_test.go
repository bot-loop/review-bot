package score

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/score/scoretest"
)

var (
	t0     = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	merged = t0.Add(24 * time.Hour)
	later  = merged.Add(30 * 24 * time.Hour) // 창이 끝난 뒤의 "지금"
	text   = scoretest.Text
)

// lines는 prefix-1 … prefix-n이다. 파일마다 내용이 달라야 이름 바꿈이 엇갈리지 않는다.
func lines(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%d", prefix, i+1)
	}
	return out
}

// edit은 base의 사본을 f로 고친 파일 내용이다.
func edit(base []string, f func([]string) []string) *string {
	return text(f(slices.Clone(base))...)
}

func set(at int, v string) func([]string) []string {
	return func(s []string) []string { s[at-1] = v; return s }
}

func insert(after int, v ...string) func([]string) []string {
	return func(s []string) []string { return slices.Insert(s, after, v...) }
}

func remove(from, to int) func([]string) []string {
	return func(s []string) []string { return slices.Delete(s, from-1, to) }
}

// want는 판정 하나다. reason이 있으면 판정 불가, 없으면 value다.
type want struct {
	value  bool
	reason Reason
}

var (
	yes = want{value: true}
	no  = want{}
)

func undecidable(r Reason) want { return want{reason: r} }

// fileCase는 파일 하나의 리뷰 시점, 머지 시점 모습과 지적 범위다.
type fileCase struct {
	name       string
	start, end int
	review     []string
	merge      map[string]*string // 머지 커밋에서 바뀌는 파일. nil이면 그대로
	want       want
}

func appliedCases() []fileCase {
	var out []fileCase
	add := func(name string, start, end int, w want, change func(path string, base []string) map[string]*string) {
		base := lines(name, 10)
		var m map[string]*string
		if change != nil {
			m = change(name+".txt", base)
		}
		out = append(out, fileCase{name: name, start: start, end: end, review: base, merge: m, want: w})
	}
	mod := func(f func([]string) []string) func(string, []string) map[string]*string {
		return func(p string, base []string) map[string]*string { return map[string]*string{p: edit(base, f)} }
	}

	add("unchanged", 5, 6, no, nil)
	add("modified", 5, 6, yes, mod(set(6, "fixed")))
	add("other-line", 5, 6, no, mod(set(9, "fixed")))
	add("line-before", 5, 6, no, mod(set(4, "fixed")))
	add("shift-down", 5, 6, no, mod(insert(1, "new-a", "new-b")))
	add("shift-up", 5, 6, no, mod(remove(1, 3)))
	add("insert-before", 5, 6, no, mod(insert(4, "new")))
	add("insert-after", 5, 6, no, mod(insert(6, "new")))
	add("insert-inside", 5, 6, yes, mod(insert(5, "new")))
	// 범위는 그대로고 같은 글자가 다른 자리에 늘었을 뿐이면 판정할 수 있다.
	add("copied", 5, 6, no, mod(insert(8, "copied-5", "copied-6")))
	add("range-deleted", 5, 6, yes, mod(remove(5, 6)))
	add("block-moved", 2, 3, undecidable(ReasonMoved), mod(func(s []string) []string {
		block := slices.Clone(s[1:3])
		return slices.Insert(slices.Delete(s, 1, 3), 7, block...)
	}))
	add("file-deleted", 5, 6, undecidable(ReasonFileDeleted), func(p string, _ []string) map[string]*string {
		return map[string]*string{p: nil}
	})
	add("renamed", 5, 6, no, func(p string, base []string) map[string]*string {
		return map[string]*string{p: nil, "moved/" + p: edit(base, insert(0, "header"))}
	})
	add("renamed-modified", 5, 6, yes, func(p string, base []string) map[string]*string {
		return map[string]*string{p: nil, "moved/" + p: edit(base, set(5, "fixed"))}
	})
	add("became-binary", 5, 6, undecidable(ReasonBinary), mod(set(1, "\x00")))
	add("out-of-file", 10, 11, undecidable(ReasonOutOfFile), nil)
	add("name with space 한글", 5, 6, yes, mod(set(5, "fixed")))
	return out
}

// fixture는 모든 사례를 한 저장소의 리뷰 커밋과 머지 커밋으로 만든다.
func fixture(t *testing.T, cases []fileCase) (r *scoretest.Repo, review, merge string) {
	t.Helper()
	r = scoretest.New(t)
	before, after := map[string]*string{}, map[string]*string{}
	for _, c := range cases {
		before[c.name+".txt"] = text(c.review...)
		for p, body := range c.merge {
			after[p] = body
		}
	}
	review = r.Commit(t0, before)
	merge = r.Commit(merged, after)
	return r, review, merge
}

func item(id string, a Author, sha, path string, start, end int) Item {
	return Item{ID: id, Author: a, ReviewSHA: sha, Path: path, StartLine: start, EndLine: end}
}

func target(dir, merge string) Target {
	return Target{Dir: dir, Repository: "example/repo", PRNumber: 7, MergeSHA: merge}
}

func assertScore(t *testing.T, rec Record, name string, w want) {
	t.Helper()
	if rec.Name != name || rec.Undecidable != w.reason {
		t.Errorf("name=%s undecidable=%q, want %s %q", rec.Name, rec.Undecidable, name, w.reason)
	}
	switch {
	case w.reason != "":
		if rec.Value != nil {
			t.Errorf("판정 불가인데 value=%v", *rec.Value)
		}
	case rec.Value == nil || *rec.Value != w.value:
		t.Errorf("value=%v, want %v", rec.Value, w.value)
	}
}

func TestApplied(t *testing.T) {
	cases := appliedCases()
	r, review, merge := fixture(t, cases)
	var items []Item
	for _, c := range cases {
		items = append(items, item(c.name, Bot, review, c.name+".txt", c.start, c.end))
	}
	rep, err := Applied(context.Background(), target(r.Dir, merge), items)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Scores) != len(cases) || rep.MergeSHA != merge || rep.ObservedSHA != "" {
		t.Fatalf("%+v", rep)
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertScore(t, rep.Scores[i], AppliedBeforeMerge, c.want) })
	}
}

func TestSameFunctionScoresBotAndHuman(t *testing.T) {
	cases := appliedCases()
	r, review, merge := fixture(t, cases)
	comments := fmt.Sprintf(`[
	 {"id":1,"user":{"type":"User","login":"someone"},"path":"modified.txt","side":"RIGHT","original_commit_id":%[1]q,"original_line":6,"original_start_line":5},
	 {"id":2,"user":{"type":"User"},"path":"shift-down.txt","side":"RIGHT","original_commit_id":%[1]q,"original_line":5,"original_start_line":null},
	 {"id":3,"in_reply_to_id":1,"user":{"type":"User"},"path":"modified.txt","original_commit_id":%[1]q,"original_line":6},
	 {"id":4,"user":{"type":"Bot"},"path":"modified.txt","original_commit_id":%[1]q,"original_line":6}
	][
	 {"id":5,"user":{"type":"User"},"path":"modified.txt","side":"LEFT","original_commit_id":%[1]q,"original_line":6},
	 {"id":6,"user":{"type":"User"},"path":"modified.txt","side":"RIGHT","original_commit_id":%[1]q,"original_line":null},
	 {"id":7,"user":{"type":"User"},"path":"modified.txt","side":"RIGHT","original_commit_id":"0123456789012345678901234567890123456789","original_line":6},
	 {"id":8,"user":{"type":"User"},"path":"modified.txt","side":"RIGHT","original_commit_id":"--help","original_line":6},
	 {"id":9,"user":{"type":"User"},"path":"nope.txt","side":"RIGHT","original_commit_id":%[1]q,"original_line":1},
	 {"id":10,"subject_type":"file","user":{"type":"User"},"path":"modified.txt","side":"RIGHT","line":1,"original_line":1,"original_position":1,"original_commit_id":%[1]q}
	]`, review)
	human, err := HumanItems(strings.NewReader(comments))
	if err != nil {
		t.Fatal(err)
	}
	items := append([]Item{
		item("bot-modified", Bot, review, "modified.txt", 5, 6),
		item("bot-unchanged", Bot, review, "unchanged.txt", 5, 6),
		item("bot-moved", Bot, review, "block-moved.txt", 2, 3),
	}, human...)
	rep, err := Applied(context.Background(), target(r.Dir, merge), items)
	if err != nil {
		t.Fatal(err)
	}
	wants := []struct {
		id     string
		author Author
		want   want
	}{
		{"bot-modified", Bot, yes},
		{"bot-unchanged", Bot, no},
		{"bot-moved", Bot, undecidable(ReasonMoved)},
		{"comment-1", Human, yes},
		{"comment-2", Human, no},
		{"comment-5", Human, undecidable(ReasonOldSide)},
		{"comment-6", Human, undecidable(ReasonNoLine)},
		{"comment-7", Human, undecidable(ReasonCommitMissing)},
		{"comment-8", Human, undecidable(ReasonCommitMissing)},
		{"comment-9", Human, undecidable(ReasonNotInCommit)},
		{"comment-10", Human, undecidable(ReasonNoLine)},
	}
	if len(rep.Scores) != len(wants) {
		t.Fatalf("scores = %d, want %d: %+v", len(rep.Scores), len(wants), rep.Scores)
	}
	for i, w := range wants {
		rec := rep.Scores[i]
		if rec.FindingID != w.id || rec.Author != w.author {
			t.Errorf("[%d] id=%s author=%s, want %s %s", i, rec.FindingID, rec.Author, w.id, w.author)
		}
		assertScore(t, rec, AppliedBeforeMerge, w.want)
	}
	// 파일 단위 댓글의 original_line 1은 지적 줄이 아니다.
	if rec := rep.Scores[len(rep.Scores)-1]; rec.StartLine != 0 || rec.EndLine != 0 {
		t.Errorf("파일 단위 댓글에 줄 범위가 남았다: %+v", rec)
	}
	got, err := json.Marshal(rep.Summary)
	if err != nil {
		t.Fatal(err)
	}
	const sum = `{"bot":{"true":1,"false":1,"undecidable":1,"rate":0.5},"human":{"true":1,"false":1,"undecidable":6,"rate":0.5}}`
	if string(got) != sum {
		t.Errorf("summary = %s", got)
	}
	all, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(all), "someone") {
		t.Error("작성자 이름이 결과에 남았다")
	}
	if !strings.Contains(string(all), `"value":null,"undecidable":"moved"`) {
		t.Errorf("판정 불가는 value null이어야 한다: %s", all)
	}
}

func TestSummaryRateIsNullWithoutDecisions(t *testing.T) {
	r := scoretest.New(t)
	sha := r.Commit(t0, map[string]*string{"a": text("x")})
	rep, err := Applied(context.Background(), target(r.Dir, sha), []Item{item("a", Bot, sha, "gone", 1, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Summary[Bot].Rate != nil || rep.Summary[Human].Rate != nil {
		t.Errorf("%+v", rep.Summary)
	}
}

func TestSymlinkIsUndecidable(t *testing.T) {
	r := scoretest.New(t)
	regular := r.Commit(t0, map[string]*string{"a": text("x"), "b": text("y")})
	r.Git(t0, "rm", "--quiet", "a")
	blob := r.Git(t0, "rev-parse", "HEAD:b")
	r.Git(t0, "update-index", "--add", "--cacheinfo", "120000,"+blob+",a")
	r.Git(merged, "commit", "--quiet", "-m", "link")
	link := r.Git(merged, "rev-parse", "HEAD")
	for name, c := range map[string]struct{ review, merge string }{
		"머지 커밋에서 링크": {regular, link},
		"리뷰 커밋에서 링크": {link, regular},
	} {
		t.Run(name, func(t *testing.T) {
			rep, err := Applied(context.Background(), target(r.Dir, c.merge), []Item{item("a", Bot, c.review, "a", 1, 1)})
			if err != nil {
				t.Fatal(err)
			}
			assertScore(t, rep.Scores[0], AppliedBeforeMerge, undecidable(ReasonNotRegular))
		})
	}
}

func TestOutdated(t *testing.T) {
	r := scoretest.New(t)
	base := func(n string) []string { return lines(n, 10) }
	names := []string{"again", "quiet", "late", "fixed-then-again", "removed", "dropped", "boundary"}
	first := map[string]*string{}
	for _, n := range names {
		first[n] = text(base(n)...)
	}
	review := r.Commit(t0, first)
	merge := r.Commit(merged, map[string]*string{
		"fixed-then-again": edit(base("fixed-then-again"), func(s []string) []string {
			return insert(0, "header")(set(5, "fixed")(s))
		}),
		"removed": edit(base("removed"), remove(5, 6)),
	})
	r.Commit(merged.Add(time.Hour), map[string]*string{
		"again": edit(base("again"), set(5, "after-merge")),
		"quiet": edit(base("quiet"), insert(0, "header")),
		"fixed-then-again": edit(base("fixed-then-again"), func(s []string) []string {
			return insert(0, "header")(set(5, "fixed again")(s))
		}),
		"dropped": nil,
	})
	// 창 끝과 같은 시각의 커밋은 포함하고, 1초 뒤는 뺀다.
	edge := r.Commit(merged.Add(Window), map[string]*string{"boundary": edit(base("boundary"), set(5, "edge"))})
	r.Commit(merged.Add(Window+time.Second), map[string]*string{"late": edit(base("late"), set(5, "too late"))})

	wants := []want{yes, no, no, yes, undecidable(ReasonRemoved), undecidable(ReasonFileDeleted), yes}
	var items []Item
	for i, n := range names {
		a := Bot
		if i%2 == 1 {
			a = Human
		}
		items = append(items, item(n, a, review, n, 5, 6))
	}
	rep, err := Outdated(context.Background(), target(r.Dir, merge), "main", later, items)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ObservedSHA != edge {
		t.Errorf("observed = %s, want %s", rep.ObservedSHA, edge)
	}
	if len(rep.Scores) != len(wants) {
		t.Fatalf("%+v", rep.Scores)
	}
	for i, w := range wants {
		t.Run(names[i], func(t *testing.T) { assertScore(t, rep.Scores[i], Outdated7d, w) })
	}

	t.Run("창이 끝나기 1초 전", func(t *testing.T) {
		_, err := Outdated(context.Background(), target(r.Dir, merge), "main", merged.Add(Window-time.Second), items)
		if err == nil || !strings.Contains(err.Error(), "7일 창") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("창이 막 끝남", func(t *testing.T) {
		if _, err := Outdated(context.Background(), target(r.Dir, merge), "main", merged.Add(Window), items); err != nil {
			t.Error(err)
		}
	})
	t.Run("머지 커밋이 없는 브랜치", func(t *testing.T) {
		r.Git(t0, "branch", "other", review)
		_, err := Outdated(context.Background(), target(r.Dir, merge), "other", later, items)
		if err == nil || !strings.Contains(err.Error(), "머지 커밋") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("옵션처럼 생긴 ref", func(t *testing.T) {
		_, err := Outdated(context.Background(), target(r.Dir, merge), "--all", later, items)
		if err == nil || !strings.Contains(err.Error(), "ref가 아니다") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestTargetErrors(t *testing.T) {
	r := scoretest.New(t)
	sha := r.Commit(t0, map[string]*string{"a": text("x")})
	for name, tg := range map[string]Target{
		"저장소 아님":   target(t.TempDir(), sha),
		"없는 머지 커밋": target(r.Dir, strings.Repeat("0", 40)),
		"커밋 id 아님": target(r.Dir, "main"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Applied(context.Background(), tg, nil); err == nil {
				t.Error("오류여야 한다")
			}
			if _, err := Outdated(context.Background(), tg, "main", later, nil); err == nil {
				t.Error("오류여야 한다")
			}
		})
	}
}

func TestCallerGitEnvAndConfigDoNotChangeResult(t *testing.T) {
	cases := appliedCases()
	r, review, merge := fixture(t, cases)
	t.Setenv("GIT_DIR", t.TempDir())
	// 이 설정이 먹으면 가까운 두 hunk가 합쳐져 사이 줄까지 바뀐 것으로 보인다.
	r2 := scoretest.New(t)
	base := lines("gap", 10)
	a := r2.Commit(t0, map[string]*string{"f": text(base...)})
	b := r2.Commit(merged, map[string]*string{"f": edit(base, func(s []string) []string { return set(7, "y")(set(3, "x")(s)) })})
	r2.Git(t0, "config", "diff.interHunkContext", "10")

	rep, err := Applied(context.Background(), target(r2.Dir, b), []Item{item("gap", Bot, a, "f", 5, 5)})
	if err != nil {
		t.Fatal(err)
	}
	assertScore(t, rep.Scores[0], AppliedBeforeMerge, no)
	rep, err = Applied(context.Background(), target(r.Dir, merge), []Item{item("m", Bot, review, "modified.txt", 5, 6)})
	if err != nil {
		t.Fatal(err)
	}
	assertScore(t, rep.Scores[0], AppliedBeforeMerge, yes)
}

func TestInputErrors(t *testing.T) {
	for name, in := range map[string]string{
		"빈 입력":     "",
		"배열 아님":    `{}`,
		"id 없음":    `[{"path":"a","user":{"type":"User"}}]`,
		"user 없음":  `[{"id":1,"path":"a"}]`,
		"뒤에 깨진 내용": `[] x`,
	} {
		if _, err := HumanItems(strings.NewReader(in)); err == nil {
			t.Errorf("댓글 %s: 오류여야 한다", name)
		}
	}
	for name, in := range map[string]string{
		"빈 입력":        "",
		"version 다름":  `{"version":2,"accepted":[]}`,
		"accepted 없음": `{"version":1}`,
		"id 없음":       `{"version":1,"accepted":[{"path":"a"}]}`,
	} {
		if _, err := BotItems(strings.NewReader(in), "abc"); err == nil {
			t.Errorf("지적 %s: 오류여야 한다", name)
		}
	}
}
