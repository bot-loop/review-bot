package main

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

const (
	mergeStart   = "a\nb\nc\n"
	mergeFeature = "a\nfeature\nc\n"
	mergeMain    = "a\nmain\nc\n"
)

// mergeCase는 feature에서 리뷰를 받은 뒤 main이 더 나아간 저장소다.
type mergeCase struct {
	fixtureRepo
	reviewed, base string // feature의 리뷰한 커밋, main의 끝
}

// newMergeCase는 main과 feature에 각각 바꿀 파일을 받는다. 빈 내용은 그 파일을 지운다.
func newMergeCase(t *testing.T, start, feature, main map[string]string) mergeCase {
	t.Helper()
	r := newRepo(t)
	change := func(files map[string]string) string {
		for name, body := range files {
			if body == "" {
				r.git("rm", "-q", name)
				delete(files, name)
			}
		}
		return r.commit(files)
	}
	r.commit(start)
	r.git("branch", "-M", "main")
	r.git("checkout", "-q", "-b", "feature")
	c := mergeCase{fixtureRepo: r, reviewed: change(feature)}
	r.git("checkout", "-q", "main")
	c.base = change(main)
	r.git("checkout", "-q", "feature")
	return c
}

// conflictCase는 f.txt의 같은 줄이 양쪽에서 바뀐 경우다.
func conflictCase(t *testing.T) mergeCase {
	t.Helper()
	return newMergeCase(t,
		map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
		map[string]string{"f.txt": mergeFeature},
		map[string]string{"f.txt": mergeMain})
}

// merge는 main을 합치고 files를 덮어쓴 뒤 병합 커밋을 만든다. 충돌은 허용한다.
func (c mergeCase) merge(files map[string]string) string {
	c.t.Helper()
	cmd := osexec.Command("git", "-C", c.dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"merge", "--no-commit", "--no-ff", "main")
	if out, err := cmd.CombinedOutput(); err != nil {
		if exit, ok := err.(*osexec.ExitError); !ok || exit.ExitCode() != 1 {
			c.t.Fatalf("merge: %v\n%s", err, out)
		}
	}
	return c.commit(files)
}

// gate는 리뷰 한 번이 끝난 이력으로 head를 판정한다.
func (c mergeCase) gate(head string) gateRun {
	c.t.Helper()
	return gate(c.t, c.fixtureRepo, c.base, head, records(1), []map[string]any{resultOf(1, c.reviewed)})
}

func (c mergeCase) expectSkip(head string) {
	c.t.Helper()
	c.gate(head).expect(c.t, false, gateBaseMergeOnly, c.reviewed)
}

func (c mergeCase) expectRun(head string) {
	c.t.Helper()
	c.gate(head).expect(c.t, true, gateChanged, "")
}

func TestGateBaseMergeOnly(t *testing.T) {
	for name, resolved := range map[string]string{
		"ours":        mergeFeature,
		"theirs":      mergeMain,
		"ours_theirs": "a\nfeature\nmain\nc\n",
		"theirs_ours": "a\nmain\nfeature\nc\n",
	} {
		t.Run(name, func(t *testing.T) {
			c := conflictCase(t)
			c.expectSkip(c.merge(map[string]string{"f.txt": resolved}))
		})
	}
	t.Run("clean_merge", func(t *testing.T) {
		c := newMergeCase(t, map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
			map[string]string{"f.txt": mergeFeature}, map[string]string{"other.txt": "main\n"})
		c.expectSkip(c.merge(nil))
	})
	t.Run("two_conflicts", func(t *testing.T) {
		lines := func(second, ninth string) string { return "1\n" + second + "\n3\n4\n5\n6\n7\n8\n" + ninth + "\n10\n" }
		c := newMergeCase(t, map[string]string{"f.txt": lines("2", "9")},
			map[string]string{"f.txt": lines("f2", "f9")}, map[string]string{"f.txt": lines("m2", "m9")})
		c.expectSkip(c.merge(map[string]string{"f.txt": lines("f2", "m9")}))
	})
	t.Run("diff3_config", func(t *testing.T) {
		c := conflictCase(t)
		// diff3 모양이면 p1 쪽에 공통 조상 줄이 섞인다.
		head := c.merge(map[string]string{"f.txt": mergeFeature})
		c.git("config", "merge.conflictStyle", "diff3")
		c.expectSkip(head)
	})
}

func TestGateBaseMergeWithChange(t *testing.T) {
	resolve := func(files map[string]string) func(*testing.T) (mergeCase, string) {
		return func(t *testing.T) (mergeCase, string) {
			c := conflictCase(t)
			return c, c.merge(files)
		}
	}
	modifyDelete := func(t *testing.T) mergeCase {
		return newMergeCase(t, map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
			map[string]string{"f.txt": mergeFeature}, map[string]string{"f.txt": ""})
	}
	cases := map[string]func(*testing.T) (mergeCase, string){
		"new_line_in_conflict": resolve(map[string]string{"f.txt": "a\nfeature\nnew\nc\n"}),
		"edit_outside":         resolve(map[string]string{"f.txt": "changed\nfeature\nc\n"}),
		"edit_other_file":      resolve(map[string]string{"f.txt": mergeFeature, "other.txt": "changed\n"}),
		"new_file":             resolve(map[string]string{"f.txt": mergeFeature, "new.txt": "new\n"}),
		"both_removed":         resolve(map[string]string{"f.txt": "a\nc\n"}),
		"markers_left":         resolve(nil),
		"mode_change": func(t *testing.T) (mergeCase, string) {
			c := conflictCase(t)
			c.merge(map[string]string{"f.txt": mergeFeature})
			c.git("update-index", "--chmod=+x", "f.txt")
			c.git("commit", "-q", "--amend", "--no-edit")
			return c, c.git("rev-parse", "HEAD")
		},
		// merge-tree가 만든 내용을 그대로 커밋한다. 다른 파일이 없어 표식 검사만이 거른다.
		"computed_content_committed": func(t *testing.T) (mergeCase, string) {
			c := conflictCase(t)
			return c, c.merge(map[string]string{"f.txt": "a\n<<<<<<< " + c.reviewed + "\nfeature\n=======\nmain\n>>>>>>> " + c.base + "\nc\n"})
		},
		"clean_merge_with_edit": func(t *testing.T) (mergeCase, string) {
			c := newMergeCase(t, map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
				map[string]string{"f.txt": mergeFeature}, map[string]string{"other.txt": "main\n"})
			return c, c.merge(map[string]string{"f.txt": "a\nfeature\nslipped\nc\n"})
		},
		"modify_delete_kept": func(t *testing.T) (mergeCase, string) {
			c := modifyDelete(t)
			return c, c.merge(nil)
		},
		"modify_delete_removed": func(t *testing.T) (mergeCase, string) {
			c := modifyDelete(t)
			c.merge(nil)
			c.git("rm", "-q", "f.txt")
			c.git("commit", "-q", "--amend", "--no-edit")
			return c, c.git("rev-parse", "HEAD")
		},
		// 충돌 구간 안의 ======= 줄은 경계를 알 수 없게 만든다.
		"separator_in_side": func(t *testing.T) (mergeCase, string) {
			c := newMergeCase(t, map[string]string{"f.txt": mergeStart},
				map[string]string{"f.txt": "a\ntitle\n=======\nc\n"}, map[string]string{"f.txt": mergeMain})
			// 첫 =======를 경계로 읽으면 p1 쪽과 같아 보이지만 실제로는 줄 하나를 지운 결과다.
			return c, c.merge(map[string]string{"f.txt": "a\ntitle\nc\n"})
		},
		"p2_outside_base": func(t *testing.T) (mergeCase, string) {
			c := conflictCase(t)
			head := c.merge(map[string]string{"f.txt": mergeFeature})
			c.base = c.git("rev-parse", "main~1")
			return c, head
		},
		// 셋째 부모가 리뷰하지 않은 커밋을 이력에 넣는다. 트리는 두 부모의 병합과 같다.
		"octopus": func(t *testing.T) (mergeCase, string) {
			c := conflictCase(t)
			merged := c.merge(map[string]string{"f.txt": mergeFeature})
			third := c.git("commit-tree", "-p", c.base, "-m", "c", merged+"^{tree}")
			return c, c.git("commit-tree", "-p", c.reviewed, "-p", c.base, "-p", third, "-m", "c", merged+"^{tree}")
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			c, head := build(t)
			c.expectRun(head)
		})
	}
}

func TestGateUnreviewedCommitBeforeMerge(t *testing.T) {
	c := newMergeCase(t, map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
		map[string]string{"f.txt": mergeFeature}, map[string]string{"other.txt": "main\n"})
	// 리뷰가 취소된 push 뒤에 base 병합이 온다.
	c.commit(map[string]string{"f.txt": "a\nunreviewed\nc\n"})
	c.expectRun(c.merge(nil))
}

func TestGateBaseMergeDepth(t *testing.T) {
	c := newMergeCase(t, map[string]string{"f.txt": mergeStart},
		map[string]string{"f.txt": mergeFeature}, map[string]string{"main.txt": "0\n"})
	var heads []string
	for i := range maxBaseMerges + 1 {
		if i > 0 {
			c.git("checkout", "-q", "main")
			c.base = c.commit(map[string]string{"main.txt": strconv.Itoa(i) + "\n"})
			c.git("checkout", "-q", "feature")
		}
		heads = append(heads, c.merge(nil))
	}
	c.expectSkip(heads[maxBaseMerges-1])
	c.expectRun(heads[maxBaseMerges])
}

// base의 속성만 쓴다. 작업 폴더의 .gitattributes가 병합 방식을 바꾸지 못한다.
func TestGateBaseMergeUsesBaseAttributes(t *testing.T) {
	c := conflictCase(t)
	head := c.merge(map[string]string{"f.txt": mergeFeature})
	if err := os.WriteFile(filepath.Join(c.dir, ".gitattributes"), []byte("f.txt merge=union\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.expectSkip(head)
}
