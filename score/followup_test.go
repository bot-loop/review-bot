package score

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/score/scoretest"
)

// PR은 #7이고 base 10줄의 4번 줄 뒤에 두 줄을 넣는다. 머지 커밋의 5-6번 줄이 PR 줄이다.
const (
	followPR    = 7
	prTitle     = "Add feature (#7)"
	windowAfter = FollowupWindow + time.Hour
	day         = 24 * time.Hour
)

var fixInput = FollowupInput{
	FixTitles: []*regexp.Regexp{regexp.MustCompile(`(?i)^fix:`)},
	FixLabels: []string{"bug"},
}

// after는 머지 뒤 커밋 하나를 만들어 id를 돌려준다. pr은 머지한 파일 내용이다.
type after func(r *scoretest.Repo, at time.Time, path, merge string, pr []string) string

func commit(message string, f func([]string) []string) after {
	return func(r *scoretest.Repo, at time.Time, path, _ string, pr []string) string {
		return r.CommitMessage(at, message, map[string]*string{path: edit(pr, f)})
	}
}

// elsewhere는 PR과 관계없는 파일만 바꾼다.
func elsewhere(message string) after {
	return func(r *scoretest.Repo, at time.Time, path, merge string, _ []string) string {
		return r.CommitMessage(at, strings.ReplaceAll(message, "$MERGE", merge), map[string]*string{path + ".other": text("x")})
	}
}

func gitRevert(r *scoretest.Repo, at time.Time, _, merge string, _ []string) string {
	r.Git(at, "revert", "--no-edit", merge)
	return r.Git(at, "rev-parse", "HEAD")
}

type followCase struct {
	name  string
	merge func([]string) []string // nil이면 4번 줄 뒤에 두 줄을 넣는다
	after []after
	pulls func(shas []string) []Pull
	// 기대값
	value  bool
	reason Reason
	found  []string // "kind@after 순번 줄범위,..."
	lost   []string // "reason@after 순번 줄범위"
}

func twoBlocks(s []string) []string { return insert(8, "b")(insert(4, "a")(s)) }

func followCases() []followCase {
	moveToEnd := func(s []string) []string {
		block := slices.Clone(s[4:6])
		return append(slices.Delete(s, 4, 6), block...)
	}
	pullFor := func(title, body string, labels ...string) func([]string) []Pull {
		return func(shas []string) []Pull {
			return []Pull{{Number: 9, Title: title, Body: body, MergeCommitSHA: shas[0], Labels: labels}}
		}
	}
	return []followCase{
		{name: "git_revert", after: []after{gitRevert}, value: true, found: []string{"revert@0 5-6"}},
		{name: "revert_stops", after: []after{gitRevert, commit("Reverts example/repo#7", set(1, "z"))}, value: true, found: []string{"revert@0 5-6"}},
		{name: "fix_same_line", after: []after{commit("fix: crash", set(5, "fixed"))}, value: true, found: []string{"fix@0 5-5"}},
		{name: "fix_other_line", after: []after{commit("fix: crash", set(9, "fixed"))}},
		{name: "same_line_without_signal", after: []after{commit("refactor", set(6, "renamed"))}, found: []string{"same_lines@0 6-6"}},
		{name: "changed_line_not_followed", after: []after{commit("refactor", set(5, "renamed")), commit("fix: again", set(5, "fixed"))},
			found: []string{"same_lines@0 5-5"}},
		{name: "fix_by_label", after: []after{commit("handle nil", set(5, "fixed"))}, pulls: pullFor("handle nil", "", "bug"),
			value: true, found: []string{"fix@0 5-5"}},
		{name: "fix_by_pull_title", after: []after{commit("Merge pull request #9", set(5, "fixed"))}, pulls: pullFor("fix: nil", ""),
			value: true, found: []string{"fix@0 5-5"}},
		{name: "insert_between", after: []after{commit("fix: guard", insert(5, "guard"))}, value: true, found: []string{"fix@0 5-6"}},
		{name: "insert_before", after: []after{commit("fix: guard", insert(4, "guard"))}},
		{name: "insert_after", after: []after{commit("fix: guard", insert(6, "guard"))}},
		// PR 줄이 5번과 9번으로 떨어져 있으면 그 사이 끼워 넣기는 첫 덩어리 바로 뒤라도 변경이 아니다.
		{name: "insert_after_first_block", merge: twoBlocks, after: []after{commit("fix: guard", insert(5, "guard"))}},
		{name: "moved_and_fixed", merge: func(s []string) []string { return insert(8, "b")(insert(4, "a1", "a2")(s)) },
			after: []after{commit("fix: order", func(s []string) []string {
				block := slices.Clone(s[4:6])
				s[8] = "fixed"
				return append(slices.Delete(s, 4, 6), block...)
			})}, value: true, found: []string{"fix@0 9-9"}, lost: []string{"moved@0 5-6"}},
		{name: "shifted_then_fixed", after: []after{
			commit("add header", insert(0, "h1", "h2")),
			commit("fix: crash", func(s []string) []string { return set(7, "fixed")(insert(0, "h1", "h2")(s)) }),
		}, value: true, found: []string{"fix@1 5-5"}},
		{name: "renamed_then_fixed", after: []after{
			func(r *scoretest.Repo, at time.Time, path, _ string, _ []string) string {
				r.Git(at, "mv", path, "renamed_then_fixed.new")
				return r.Commit(at, nil)
			},
			func(r *scoretest.Repo, at time.Time, _, _ string, pr []string) string {
				return r.CommitMessage(at, "fix: crash", map[string]*string{"renamed_then_fixed.new": edit(pr, set(6, "fixed"))})
			},
		}, value: true, found: []string{"fix@1 6-6"}},
		{name: "revert_after_rename", after: []after{
			func(r *scoretest.Repo, at time.Time, path, _ string, _ []string) string {
				r.Git(at, "mv", path, "revert_after_rename.new")
				return r.Commit(at, nil)
			},
			func(r *scoretest.Repo, at time.Time, _, _ string, pr []string) string {
				return r.CommitMessage(at, "Reverts example/repo#7",
					map[string]*string{"revert_after_rename.new": edit(pr, set(9, "undone"))})
			},
		}, value: true, found: []string{"revert@1 "}},
		{name: "revert_text_unrelated_file", after: []after{elsewhere("Revert \"Add feature\"\n\nThis reverts commit $MERGE.")}},
		{name: "revert_of_other_pr", after: []after{commit("Revert \"other\" (#9)\n\nReverts example/repo#70", set(9, "x"))}},
		{name: "revert_of_other_repo", after: []after{commit("Reverts example/other#7", set(9, "x"))}},
		{name: "revert_of_other_commit", after: []after{commit("This reverts commit 0123456789.", set(9, "x"))}},
		{name: "revert_of_revert", after: []after{commit("Revert \"Revert \"Add feature (#7)\"\" (#9)", set(9, "x"))}},
		{name: "revert_by_title", after: []after{commit("revert \"Add feature\" (#9)", set(9, "x"))}, value: true, found: []string{"revert@0 "}},
		{name: "revert_by_pr_title", after: []after{commit("Revert \"Feature PR\"", set(9, "x"))},
			pulls: func([]string) []Pull { return []Pull{{Number: followPR, Title: "Feature PR"}} },
			value: true, found: []string{"revert@0 "}},
		{name: "revert_only_in_pull_body", after: []after{commit("undo", set(9, "x"))}, pulls: pullFor("undo", "Reverts example/repo#7"),
			value: true, found: []string{"revert@0 "}},
		{name: "revert_in_merged_branch", after: []after{
			func(r *scoretest.Repo, at time.Time, path, merge string, pr []string) string {
				branch := r.Git(at, "symbolic-ref", "--short", "HEAD")
				r.Git(at, "checkout", "--quiet", "-b", "side")
				r.Git(at, "revert", "--no-edit", merge)
				r.Git(at, "checkout", "--quiet", branch)
				r.Git(at, "merge", "--quiet", "--no-ff", "-m", "Merge pull request #9", "side")
				return r.Git(at, "rev-parse", "HEAD")
			},
		}, value: true, found: []string{"revert@0 5-6"}},
		{name: "file_deleted", after: []after{
			func(r *scoretest.Repo, at time.Time, path, _ string, _ []string) string {
				return r.CommitMessage(at, "fix: drop", map[string]*string{path: nil})
			},
		}, reason: ReasonUntracked, lost: []string{"file_deleted@0 5-6"}},
		{name: "revert_deletes_file", merge: func(s []string) []string { return nil }, after: []after{gitRevert},
			value: true, found: []string{"revert@0 1-12"}},
		{name: "moved", after: []after{commit("fix: order", moveToEnd)}, reason: ReasonUntracked, lost: []string{"moved@0 5-6"}},
		{name: "binary", after: []after{commit("fix: blob", set(1, "\x00"))}, reason: ReasonUntracked, lost: []string{"binary@0 5-6"}},
		{name: "not_regular", after: []after{
			func(r *scoretest.Repo, at time.Time, path, _ string, _ []string) string {
				p := filepath.Join(r.Dir, path)
				if err := os.Remove(p); err != nil {
					panic(err)
				}
				if err := os.Symlink("target", p); err != nil {
					panic(err)
				}
				return r.Commit(at, nil)
			},
		}, reason: ReasonUntracked, lost: []string{"not_regular_file@0 5-6"}},
		{name: "deletion_only", merge: remove(5, 6), after: []after{commit("fix: x", set(5, "x"))}, reason: ReasonNoAddedLines},
		{name: "deletion_only_reverted", merge: remove(5, 6), after: []after{gitRevert}, value: true, found: []string{"revert@0 "}},
		{name: "untouched"},
	}
}

func rangeText(ls []Lines) string {
	var out []string
	for _, l := range ls {
		out = append(out, fmt.Sprintf("%d-%d", l.StartLine, l.EndLine))
	}
	return strings.Join(out, ",")
}

func TestFollowUps(t *testing.T) {
	r := scoretest.New(t)
	cases := followCases()
	files := map[string]*string{}
	for _, c := range cases {
		// revert_deletes_file은 PR이 새로 만든 파일이라 base에 없다.
		if c.name != "revert_deletes_file" {
			files[c.name] = text(lines(c.name, 10)...)
		}
	}
	base := r.Commit(t0, files)

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r.Git(t0, "checkout", "--quiet", "-B", "case-"+c.name, base)
			// revert_in_merged_branch의 side 브랜치가 남지 않게 한다.
			defer r.Git(t0, "checkout", "--quiet", "--detach")
			change := c.merge
			if change == nil {
				change = insert(4, c.name+"-a", c.name+"-b")
			}
			pr := change(lines(c.name, 10))
			if c.name == "revert_deletes_file" {
				pr = lines(c.name, 12)
			}
			merge := r.CommitMessage(merged, prTitle, map[string]*string{c.name: text(pr...)})
			var shas []string
			for i, a := range c.after {
				shas = append(shas, a(r, merged.Add(time.Duration(i+1)*time.Hour), c.name, merge, pr))
			}
			in := fixInput
			in.Ref = "case-" + c.name
			if c.pulls != nil {
				in.Pulls = c.pulls(shas)
			}
			got, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(windowAfter), FollowupWindow)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case got.Undecidable != c.reason:
				t.Errorf("undecidable = %q, want %q", got.Undecidable, c.reason)
			case c.reason != "" && got.Value != nil:
				t.Errorf("판정 불가인데 value=%v", *got.Value)
			case c.reason == "" && (got.Value == nil || *got.Value != c.value):
				t.Errorf("value = %v, want %v", got.Value, c.value)
			}
			var found, lost []string
			for _, cand := range got.Candidates {
				found = append(found, fmt.Sprintf("%s@%d %s", cand.Kind, slices.Index(shas, cand.Commit), rangeText(cand.Lines)))
				for _, l := range cand.Lines {
					if l.Path != c.name {
						t.Errorf("path = %s, 머지 커밋의 경로여야 한다", l.Path)
					}
				}
				if cand.CoveredBy != nil {
					t.Errorf("지적 입력이 없는데 covered_by = %v", cand.CoveredBy)
				}
				wantPR := 0
				if c.pulls != nil && len(in.Pulls) > 0 && in.Pulls[0].MergeCommitSHA == cand.Commit {
					wantPR = in.Pulls[0].Number
				}
				if cand.PRNumber != wantPR {
					t.Errorf("pr_number = %d, want %d", cand.PRNumber, wantPR)
				}
			}
			for _, l := range got.Lost {
				lost = append(lost, fmt.Sprintf("%s@%d %s", l.Reason, slices.Index(shas, l.Commit), rangeText([]Lines{l.Lines})))
			}
			if !slices.Equal(found, c.found) {
				t.Errorf("candidates = %q, want %q", found, c.found)
			}
			if !slices.Equal(lost, c.lost) {
				t.Errorf("lost = %q, want %q", lost, c.lost)
			}
			if got.MergeSHA != merge || got.BeforeSHA != base || got.Name != RevertOrFix14d || got.Version != FollowupVersion {
				t.Errorf("%+v", got)
			}
		})
	}
}

// onePR은 base 위에 PR #7의 머지 커밋 하나를 올린 저장소다.
func onePR(t *testing.T) (r *scoretest.Repo, base, merge string, pr []string) {
	t.Helper()
	r = scoretest.New(t)
	lns := lines("f", 10)
	base = r.Commit(t0, map[string]*string{"f": text(lns...)})
	pr = insert(4, "a", "b")(lns)
	merge = r.CommitMessage(merged, prTitle, map[string]*string{"f": text(pr...)})
	return r, base, merge, pr
}

func followMain(t *testing.T, r *scoretest.Repo, merge string, items []Item) Followup {
	t.Helper()
	in := fixInput
	in.Ref, in.Items = "main", items
	got, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(windowAfter), FollowupWindow)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// followupWindows는 창마다 기대하는 Score 이름이다.
var followupWindows = []struct {
	name   string
	window time.Duration
}{
	{"revert_or_fix_within_14d", 14 * day},
	{"revert_or_fix_within_30d", 30 * day},
	{"revert_or_fix_within_90d", 90 * day},
}

func TestFollowupWindow(t *testing.T) {
	for _, w := range followupWindows {
		for name, c := range map[string]struct {
			at   time.Duration
			want bool
		}{
			"창 끝 정각":   {w.window, true},
			"창 끝 1초 뒤": {w.window + time.Second, false},
		} {
			t.Run(w.name+"/"+name, func(t *testing.T) {
				r, _, merge, pr := onePR(t)
				fix := r.CommitMessage(merged.Add(c.at), "fix: x", map[string]*string{"f": edit(pr, set(5, "x"))})
				in := fixInput
				in.Ref = "main"
				got, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(w.window+time.Hour), w.window)
				if err != nil {
					t.Fatal(err)
				}
				observed := merge
				if c.want {
					observed = fix
				}
				if got.Name != w.name || got.Value == nil || *got.Value != c.want || got.ObservedSHA != observed {
					t.Errorf("%s value=%v observed=%s, want %s %v %s", got.Name, got.Value, got.ObservedSHA, w.name, c.want, observed)
				}
			})
		}
	}
}

// 같은 이력이라도 창마다 판정이 다르다.
func TestFollowupLateCorrection(t *testing.T) {
	fix := func(pr []string) *string { return edit(pr, set(5, "x")) }
	for name, c := range map[string]struct {
		at      time.Duration
		message string
		file    func([]string) *string
		want    [3]string // 14일, 30일, 90일
	}{
		"20일 뒤 수정":       {20 * day, "fix: x", fix, [3]string{"false", "true", "true"}},
		"60일 뒤 수정":       {60 * day, "fix: x", fix, [3]string{"false", "false", "true"}},
		"60일 뒤 신호 없는 변경": {60 * day, "x", fix, [3]string{"false", "false", "false"}},
		"60일 뒤 파일 삭제":    {60 * day, "x", func([]string) *string { return nil }, [3]string{"false", "false", "untracked"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, merge, pr := onePR(t)
			r.CommitMessage(merged.Add(c.at), c.message, map[string]*string{"f": c.file(pr)})
			in := fixInput
			in.Ref = "main"
			for i, w := range followupWindows {
				rep, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(91*day), w.window)
				if err != nil {
					t.Fatal(err)
				}
				got := string(rep.Undecidable)
				if rep.Value != nil {
					got += fmt.Sprint(*rep.Value)
				}
				if got != c.want[i] {
					t.Errorf("%s = %s, want %s", w.name, got, c.want[i])
				}
			}
		})
	}
}

// 창 안의 커밋보다 앞에 있는 교정은 커밋 시각이 창 밖이어도 창 안의 교정이다.
func TestFollowupClockSkew(t *testing.T) {
	for name, at := range map[string]time.Duration{
		"머지보다 이른 시각":  -time.Hour,
		"창 끝보다 늦은 시각": FollowupWindow + time.Hour,
	} {
		t.Run(name, func(t *testing.T) {
			r, _, merge, pr := onePR(t)
			r.CommitMessage(merged.Add(at), "fix: x", map[string]*string{"f": edit(pr, set(5, "x"))})
			last := r.CommitMessage(merged.Add(day), "other", map[string]*string{"other": text("x")})
			got := followMain(t, r, merge, nil)
			if got.ObservedSHA != last || len(got.Candidates) != 1 || !got.Candidates[0].CommittedAt.Equal(merged.Add(at)) ||
				got.Value == nil || !*got.Value {
				t.Errorf("%+v", got)
			}
		})
	}
}

func TestFollowupUnknownWindow(t *testing.T) {
	r, _, merge, _ := onePR(t)
	in := fixInput
	in.Ref = "main"
	for _, window := range []time.Duration{0, 7 * day, 30*day + time.Second} {
		if got, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(91*day), window); err == nil {
			t.Errorf("창 %s를 받았다: %+v", window, got)
		}
	}
}

func TestFollowupTooEarly(t *testing.T) {
	r, _, merge, pr := onePR(t)
	in := fixInput
	in.Ref = "main"
	// 교정이 이미 있어도 창이 끝나기 전에는 채점하지 않는다.
	r.CommitMessage(merged.Add(time.Hour), "fix: x", map[string]*string{"f": edit(pr, set(5, "x"))})
	for _, w := range followupWindows {
		for _, now := range []time.Duration{w.window - time.Second, w.window} {
			_, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(now), w.window)
			if !errors.Is(err, ErrWindowOpen) || !strings.HasPrefix(err.Error(), fmt.Sprintf("%d일 창이", w.window/day)) {
				t.Errorf("%s, 머지 %s 뒤: err = %v", w.name, now, err)
			}
		}
		if _, err := FollowUps(context.Background(), target(r.Dir, merge), in, merged.Add(w.window+time.Second), w.window); err != nil {
			t.Errorf("%s, 창이 막 끝남: %v", w.name, err)
		}
	}
	_, err := Outdated(context.Background(), target(r.Dir, merge), "main", merged.Add(Window-time.Second), nil)
	if !errors.Is(err, ErrWindowOpen) || !strings.HasPrefix(err.Error(), "7일 창이 아직 끝나지 않았다(2026-") {
		t.Errorf("err = %v", err)
	}
}

func TestFollowupNotFirstParent(t *testing.T) {
	r := scoretest.New(t)
	r.Commit(t0, map[string]*string{"f": text("x")})
	r.Git(t0, "checkout", "--quiet", "-b", "side")
	side := r.Commit(merged, map[string]*string{"f": text("x", "y")})
	r.Git(t0, "checkout", "--quiet", "main")
	r.Git(merged, "merge", "--quiet", "--no-ff", "-m", "Merge pull request #7", "side")
	top := r.Git(merged, "rev-parse", "HEAD")

	in := fixInput
	in.Ref = "main"
	_, err := FollowUps(context.Background(), target(r.Dir, side), in, merged.Add(windowAfter), FollowupWindow)
	if err == nil || !strings.Contains(err.Error(), "first-parent") {
		t.Errorf("err = %v", err)
	}
	if _, err := FollowUps(context.Background(), target(r.Dir, top), in, merged.Add(windowAfter), FollowupWindow); err != nil {
		t.Error(err)
	}
}

func TestFollowupBefore(t *testing.T) {
	r := scoretest.New(t)
	base := r.Commit(t0, map[string]*string{"a": text("1"), "b": text("1")})
	first := r.Commit(merged, map[string]*string{"a": text("1", "first")})
	last := r.Commit(merged, map[string]*string{"b": text("1", "second")})
	r.CommitMessage(merged.Add(time.Hour), "fix: first", map[string]*string{"a": text("1", "fixed")})

	in := fixInput
	in.Ref = "main"
	run := func(before string) (Followup, error) {
		in.Before = before
		return FollowUps(context.Background(), target(r.Dir, last), in, merged.Add(windowAfter), FollowupWindow)
	}
	got, err := run("")
	if err != nil || got.BeforeSHA != first || got.Value == nil || *got.Value {
		t.Errorf("기본값은 M^1: %+v %v", got, err)
	}
	got, err = run(base)
	if err != nil || got.BeforeSHA != base || got.Value == nil || !*got.Value || len(got.Candidates) != 1 ||
		!slices.Equal(got.Candidates[0].Lines, []Lines{{Path: "a", StartLine: 2, EndLine: 2}}) {
		t.Errorf("--before: %+v %v", got, err)
	}
	// rebase 머지의 첫 커밋을 되돌렸다는 문구도 이 PR이다.
	r.CommitMessage(merged.Add(2*time.Hour), "This reverts commit "+first[:7]+".", map[string]*string{"b": text("1")})
	if got, err = run(base); err != nil || len(got.Candidates) != 2 || got.Candidates[1].Kind != Revert {
		t.Errorf("첫 커밋의 revert: %+v %v", got, err)
	}
	r.Git(t0, "checkout", "--quiet", "-b", "other", base)
	other := r.Commit(merged, map[string]*string{"c": text("1")})
	if _, err := run(other); err == nil || !strings.Contains(err.Error(), "조상") {
		t.Errorf("조상이 아닌 --before: %v", err)
	}
}

func TestFollowupCoveredBy(t *testing.T) {
	r, _, merge, pr := onePR(t)
	r.CommitMessage(merged.Add(time.Hour), "fix: x", map[string]*string{"f": edit(pr, set(5, "x"))})
	items := []Item{
		item("on-line", Bot, merge, "f", 4, 5),
		item("other-line", Bot, merge, "f", 9, 9),
		item("other-file", Bot, merge, "g", 1, 1),
		item("lost-b", Bot, strings.Repeat("0", 40), "f", 5, 5),
		item("lost-a", Bot, strings.Repeat("0", 40), "f", 5, 5),
	}
	for name, c := range map[string]struct {
		items []Item
		want  string
	}{
		"입력 없음": {nil, `"covered_by":null,"covered_unknown":null`},
		"지적 0건": {[]Item{}, `"covered_by":[],"covered_unknown":[]`},
		"겹침 없음": {items[1:3], `"covered_by":[],"covered_unknown":[]`},
		"겹침":    {items[:3], `"covered_by":["on-line"],"covered_unknown":[]`},
		"커밋 없음": {items, `"covered_by":["on-line"],"covered_unknown":["lost-a","lost-b"]`},
	} {
		t.Run(name, func(t *testing.T) {
			got := followMain(t, r, merge, c.items)
			out, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(out), c.want) || got.Value == nil || !*got.Value {
				t.Errorf("%s, want %s", out, c.want)
			}
		})
	}
}

func TestCandidateID(t *testing.T) {
	// printf 'example/repo\n7\n<0 40개>' | shasum -a 256
	const want = "miss-7ae9d714ea4a77e6"
	if got := candidateID("example/repo", 7, strings.Repeat("0", 40)); got != want {
		t.Errorf("id = %s, want %s", got, want)
	}
}

func TestPulls(t *testing.T) {
	got, err := Pulls(strings.NewReader(`[[{"number":1,"title":"a","body":null,"merge_commit_sha":null,"labels":[]}],
	 [{"number":2,"title":"b","body":"c","merge_commit_sha":"abc","labels":[{"name":"bug"}],"user":{"login":"someone"}}]]`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Pull{{Number: 1, Title: "a"}, {Number: 2, Title: "b", Body: "c", MergeCommitSHA: "abc", Labels: []string{"bug"}}}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Errorf("%+v", got)
	}
	for name, in := range map[string]string{
		"빈 입력":      "",
		"null":      "null",
		"slurp 없음":  `[{"number":1}]`,
		"number 없음": `[[{"title":"a"}]]`,
		"뒤에 다른 값":   `[] []`,
	} {
		if _, err := Pulls(strings.NewReader(in)); err == nil {
			t.Errorf("%s: 오류여야 한다", name)
		}
	}
}

// 줄 번호가 같아도 다른 파일의 지적은 후보 줄을 덮은 것이 아니다.
func TestFollowupCoveredByOtherFileSameLine(t *testing.T) {
	r := scoretest.New(t)
	lns := lines("f", 10)
	r.Commit(t0, map[string]*string{"f": text(lns...), "g": text(lines("g", 10)...)})
	pr := insert(4, "a", "b")(lns)
	merge := r.CommitMessage(merged, prTitle, map[string]*string{"f": text(pr...)})
	r.CommitMessage(merged.Add(time.Hour), "fix: x", map[string]*string{"f": edit(pr, set(5, "x"))})

	got := followMain(t, r, merge, []Item{item("same-file", Bot, merge, "f", 5, 5), item("other-file", Bot, merge, "g", 5, 5)})
	if len(got.Candidates) != 1 || !slices.Equal(got.Candidates[0].CoveredBy, []string{"same-file"}) {
		t.Errorf("candidates = %+v", got.Candidates)
	}
}

// 지적 자리는 리뷰한 커밋의 줄 번호라 머지 커밋의 줄로 옮긴 뒤 견준다.
func TestFollowupCoveredByShiftedFinding(t *testing.T) {
	r := scoretest.New(t)
	lns := lines("f", 10)
	base := r.Commit(t0, map[string]*string{"f": text(lns...)})
	r.Git(t0, "checkout", "--quiet", "-b", "pr")
	first := insert(4, "a", "b")(lns)
	review := r.Commit(t0, map[string]*string{"f": text(first...)})
	// 리뷰 뒤에 파일 앞에 두 줄이 들어가 a, b가 5-6번에서 7-8번으로 밀린다.
	pr := insert(0, "h1", "h2")(first)
	r.Commit(t0, map[string]*string{"f": text(pr...)})
	r.Git(t0, "checkout", "--quiet", "main")
	r.Git(merged, "merge", "--quiet", "--no-ff", "-m", prTitle, "pr")
	merge := r.Git(merged, "rev-parse", "HEAD")
	r.CommitMessage(merged.Add(time.Hour), "fix: x", map[string]*string{"f": edit(pr, set(7, "x"))})

	got := followMain(t, r, merge, []Item{
		item("shifted-onto", Bot, review, "f", 5, 5),
		item("shifted-away", Bot, review, "f", 7, 7), // 머지 커밋에서는 9번 줄
	})
	if got.BeforeSHA != base || len(got.Candidates) != 1 || !slices.Equal(got.Candidates[0].CoveredBy, []string{"shifted-onto"}) {
		t.Errorf("before = %s, candidates = %+v", got.BeforeSHA, got.Candidates)
	}
}
