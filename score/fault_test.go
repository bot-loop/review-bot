package score

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/score/scoretest"
)

const fakeSecret = "sk-fake-1\x1b[31m\n"

// assertPlaced는 오류에 want(위치)가 있고 가짜 비밀값과 제어 문자가 없는지 본다.
func assertPlaced(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("오류여야 한다")
	}
	got := err.Error()
	if !strings.Contains(got, want) || strings.Contains(got, "sk-fake") || strings.ContainsAny(got, "\x1b\n") {
		t.Errorf("err = %q, want %q 포함", got, want)
	}
}

func TestHunkErrorsOmitLine(t *testing.T) {
	_, err := parseHunks("--- a\n+++ b\n@@ " + strings.TrimSuffix(fakeSecret, "\n"))
	assertPlaced(t, err, "git diff 3번째 줄: hunk 헤더를 읽을 수 없다")
	_, err = parseHunks("@@ -99999999999999999999 +1 @@ " + strings.TrimSuffix(fakeSecret, "\n"))
	assertPlaced(t, err, "git diff 1번째 줄: hunk 헤더 숫자가 너무 크다")
}

func TestInputErrorsOmitValues(t *testing.T) {
	_, err := BotItems(strings.NewReader(`{"version":123456789012345678901}`), "")
	assertPlaced(t, err, "지적 결과 해석 실패: 33번째 바이트 앞")
	if strings.Contains(err.Error(), "1234") {
		t.Errorf("숫자를 옮겼다: %q", err)
	}
	for name, read := range map[string]func() error{
		"리뷰 댓글": func() error {
			_, err := HumanItems(strings.NewReader(`[{"id":123456789012345678901}]`))
			return err
		},
		"PR 목록": func() error {
			_, err := Pulls(strings.NewReader(`[[{"number":123456789012345678901}]]`))
			return err
		},
	} {
		err := read()
		assertPlaced(t, err, name+" 해석 실패: ")
		if strings.Contains(err.Error(), "1234") || !strings.Contains(err.Error(), "번째 바이트 앞") {
			t.Errorf("err = %q", err)
		}
	}
}

func TestArgumentErrorsOmitValues(t *testing.T) {
	ctx := context.Background()
	r := scoretest.New(t)
	root := r.Commit(t0, map[string]*string{"a": text("x")})
	merge := r.Commit(merged, map[string]*string{"a": text("y")})
	side := "sk-fake-1"
	r.Git(t0, "branch", side, root)
	hexSecret := "deadbeefcafe0123" // 16진수 비밀값은 커밋 id의 형식을 통과한다

	outdated := func(merge, ref string) error {
		_, err := Outdated(ctx, target(r.Dir, merge), ref, later, nil)
		return err
	}
	followups := func(merge, ref, before string) error {
		_, err := FollowUps(ctx, target(r.Dir, merge), FollowupInput{Ref: ref, Before: before}, later.Add(100*24*time.Hour), FollowupWindow)
		return err
	}
	assertPlaced(t, outdated(fakeSecret, "main"), "merge-sha: 커밋 id가 아니다")
	assertPlaced(t, outdated(merge, "-"+fakeSecret), "ref가 아니다")
	// git은 stderr에 ref를 인용한다.
	assertPlaced(t, outdated(merge, "none-"+fakeSecret), "ref의 이력을 읽을 수 없다: git rev-list 실패")
	assertPlaced(t, outdated(merge, side), "ref에 머지 커밋이 없다")
	assertPlaced(t, followups(merge, side, ""), "ref의 first-parent 이력에 머지 커밋이 없다")
	assertPlaced(t, followups(merge, "main", fakeSecret), "before: 커밋 id가 아니다")
	assertPlaced(t, followups(root, "main", merge), "before가 머지 커밋의 조상이 아니다")
	assertPlaced(t, followups(root, "main", ""), "머지 커밋의 부모가 없다")

	missing := outdated(hexSecret, "main")
	assertPlaced(t, missing, "merge-sha: 커밋이 저장소에 없다")
	for _, err := range []error{missing, outdated(merge, side), followups(merge, side, ""), followups(root, "main", merge), followups(root, "main", "")} {
		for _, sha := range []string{hexSecret, root, merge} {
			if strings.Contains(err.Error(), sha) {
				t.Errorf("커밋 id를 옮겼다: %q", err)
			}
		}
	}
	_, err := repo{ctx: ctx, dir: r.Dir}.lastOnBranch(side, t0.Add(-time.Second))
	assertPlaced(t, err, "ref에 ")
}

// 지적 id와 파일 경로는 모델과 PR 작성자가 정한다.
func TestItemErrorsOmitIDAndPath(t *testing.T) {
	ctx := context.Background()
	r := scoretest.New(t)
	path := "dir/" + fakeSecret
	root := r.Commit(t0, map[string]*string{"a": text("x"), path: text("1", "2")})
	merge := r.Commit(merged, map[string]*string{path: text("1", "3")})
	end := r.Commit(merged.Add(time.Hour), map[string]*string{path: text("1", "4")})
	items := []Item{item("ok", Bot, root, "a", 1, 1), item(fakeSecret, Bot, root, path, 1, 1)}

	remove := func(commit string) {
		t.Helper()
		id, _, err := repo{ctx: ctx, dir: r.Dir}.blob(commit, path)
		if err != nil || id == "" {
			t.Fatalf("blob = %q, %v", id, err)
		}
		if err := os.Remove(filepath.Join(r.Dir, ".git", "objects", id[:2], id[2:])); err != nil {
			t.Fatal(err)
		}
	}
	now := later.Add(100 * 24 * time.Hour)
	outdated := func() error {
		_, err := Outdated(ctx, target(r.Dir, merge), "main", now, items)
		return err
	}
	followups := func() error {
		_, err := FollowUps(ctx, target(r.Dir, merge), FollowupInput{Ref: "main", Items: items}, now, FollowupWindow)
		return err
	}

	remove(end)
	assertPlaced(t, outdated(), "채점 대상 2번째 채점 실패: git ")
	r.Git(t0, "hash-object", "-w", "--", path) // 작업 폴더에는 end의 내용이 있다
	if err := outdated(); err != nil {
		t.Fatal(err)
	}
	remove(root)
	assertPlaced(t, outdated(), "채점 대상 2번째 채점 실패: git ")
	_, err := Applied(ctx, target(r.Dir, merge), items)
	assertPlaced(t, err, "채점 대상 2번째 채점 실패: git ")
	assertPlaced(t, followups(), "PR이 바꾼 파일 1번째의 추가 줄 읽기 실패: git ")

	_, _, err = repo{ctx: ctx, dir: r.Dir}.findingsAt(items, merge)
	assertPlaced(t, err, "지적 2번째의 자리 찾기 실패: git ")
}
