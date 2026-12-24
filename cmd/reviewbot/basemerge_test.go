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
	dir, shas := fixture(t, fixtureName("merge", start, feature, main), func(dir string) [2]string {
		r := initRepo(t, dir)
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
		reviewed := change(feature)
		r.git("checkout", "-q", "main")
		base := change(main)
		r.git("checkout", "-q", "feature")
		return [2]string{reviewed, base}
	})
	return mergeCase{fixtureRepo: fixtureRepo{t: t, dir: dir}, reviewed: shas[0], base: shas[1]}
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
	t.Parallel()
	for name, resolved := range map[string]string{
		"ours":        mergeFeature,
		"theirs":      mergeMain,
		"ours_theirs": "a\nfeature\nmain\nc\n",
		"theirs_ours": "a\nmain\nfeature\nc\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := conflictCase(t)
			c.expectSkip(c.merge(map[string]string{"f.txt": resolved}))
		})
	}
	t.Run("clean_merge", func(t *testing.T) {
		t.Parallel()
		c := newMergeCase(t, map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
			map[string]string{"f.txt": mergeFeature}, map[string]string{"other.txt": "main\n"})
		c.expectSkip(c.merge(nil))
	})
	t.Run("two_conflicts", func(t *testing.T) {
		t.Parallel()
		lines := func(second, ninth string) string { return "1\n" + second + "\n3\n4\n5\n6\n7\n8\n" + ninth + "\n10\n" }
		c := newMergeCase(t, map[string]string{"f.txt": lines("2", "9")},
			map[string]string{"f.txt": lines("f2", "f9")}, map[string]string{"f.txt": lines("m2", "m9")})
		c.expectSkip(c.merge(map[string]string{"f.txt": lines("f2", "m9")}))
	})
	t.Run("diff3_config", func(t *testing.T) {
		t.Parallel()
		c := conflictCase(t)
		// diff3 모양이면 p1 쪽에 공통 조상 줄이 섞인다.
		head := c.merge(map[string]string{"f.txt": mergeFeature})
		c.git("config", "merge.conflictStyle", "diff3")
		c.expectSkip(head)
	})
}

func TestGateBaseMergeWithChange(t *testing.T) {
	t.Parallel()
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
	// base의 파일 끝에 p1을 적은 시작 표식이 있다.
	unclosedMarker := func(t *testing.T) mergeCase {
		c := conflictCase(t)
		c.git("checkout", "-q", "main")
		c.base = c.commit(map[string]string{"f.txt": mergeMain + "<<<<<<< " + c.reviewed + "\ntail\n"})
		c.git("checkout", "-q", "feature")
		return c
	}
	cases := map[string]func(*testing.T) (mergeCase, string){
		"new_line_in_conflict": resolve(map[string]string{"f.txt": "a\nfeature\nnew\nc\n"}),
		"edit_outside":         resolve(map[string]string{"f.txt": "changed\nfeature\nc\n"}),
		"edit_other_file":      resolve(map[string]string{"f.txt": mergeFeature, "other.txt": "changed\n"}),
		"new_file":             resolve(map[string]string{"f.txt": mergeFeature, "new.txt": "new\n"}),
		"both_removed":         resolve(map[string]string{"f.txt": "a\nc\n"}),
		"line_after_end":       resolve(map[string]string{"f.txt": "a\nfeature\nc\nevil\n"}),
		"fixed_line_removed":   resolve(map[string]string{"f.txt": "feature\nc\n"}),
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
		// 닫히지 않은 구간으로 읽으면 표식 줄과 그 뒤를 지워도 해소로 보인다.
		"unclosed_marker_in_base": func(t *testing.T) (mergeCase, string) {
			c := unclosedMarker(t)
			return c, c.merge(map[string]string{"f.txt": mergeFeature})
		},
		// 짝 불일치를 무시하면 견줄 구간이 하나도 없어 빈 파일이 해소로 보인다.
		"unclosed_marker_emptied": func(t *testing.T) (mergeCase, string) {
			c := unclosedMarker(t)
			return c, c.merge(map[string]string{"f.txt": ""})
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
			t.Parallel()
			c, head := build(t)
			c.expectRun(head)
		})
	}
}

// 서브모듈 충돌을 한쪽으로 고른 병합은 내용을 견줄 수 없어 리뷰를 실행한다.
func TestGateBaseMergeSubmoduleConflict(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	// 서브모듈이 가리킬 커밋 셋이다.
	var subs []string
	for _, body := range []string{"0\n", "1\n", "2\n"} {
		subs = append(subs, r.commit(map[string]string{"s.txt": body}))
	}
	r.git("checkout", "-q", "--orphan", "main")
	r.git("rm", "-rqf", ".")
	// 빈 폴더가 있어야 뒤의 add -A가 gitlink를 지우지 않는다.
	if err := os.Mkdir(filepath.Join(r.dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	point := func(sha string) string {
		r.git("update-index", "--add", "--cacheinfo", "160000,"+sha+",sub")
		r.git("commit", "-q", "-m", "c")
		return r.git("rev-parse", "HEAD")
	}
	point(subs[0])
	r.git("checkout", "-q", "-b", "feature")
	c := mergeCase{fixtureRepo: r, reviewed: point(subs[1])}
	r.git("checkout", "-q", "main")
	c.base = point(subs[2])
	r.git("checkout", "-q", "feature")

	// merge-tree는 p1 쪽을 남기므로 p2 쪽을 골라야 차이에 sub가 나온다.
	r.git("update-index", "--cacheinfo", "160000,"+subs[2]+",sub")
	tree := r.git("write-tree")
	c.expectRun(r.git("commit-tree", "-p", c.reviewed, "-p", c.base, "-m", "c", tree))
}

func TestGateSplitConflictsMarkers(t *testing.T) {
	t.Parallel()
	const open, mid, end = "<<<<<<< p1\n", "=======\n", ">>>>>>> p2\n"
	for name, tc := range map[string]struct {
		merged string
		ok     bool
	}{
		"paired":             {"a\n" + open + "x\n" + mid + "y\n" + end + "c\n", true},
		"open_only":          {"a\n" + open + "x\n", false},
		"end_missing":        {"a\n" + open + "x\n" + mid + "y\n", false},
		"open_missing":       {"a\n" + mid + "y\n" + end, false},
		"mid_missing":        {"a\n" + open + "x\n" + end, false},
		"open_twice_in_ours": {"a\n" + open + open + "x\n" + mid + "y\n" + end, false},
		"open_in_theirs":     {"a\n" + open + "x\n" + mid + open + "y\n" + end, false},
		"mid_twice":          {"a\n" + open + "x\n" + mid + mid + "y\n" + end, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, ok := splitConflicts([]byte(tc.merged), "p1", "p2"); ok != tc.ok {
				t.Errorf("splitConflicts(%q) = %t, 기대 %t", tc.merged, ok, tc.ok)
			}
		})
	}
}

func TestGateUnreviewedCommitBeforeMerge(t *testing.T) {
	t.Parallel()
	c := newMergeCase(t, map[string]string{"f.txt": mergeStart, "other.txt": "o\n"},
		map[string]string{"f.txt": mergeFeature}, map[string]string{"other.txt": "main\n"})
	// 리뷰가 취소된 push 뒤에 base 병합이 온다.
	c.commit(map[string]string{"f.txt": "a\nunreviewed\nc\n"})
	c.expectRun(c.merge(nil))
}

func TestGateBaseMergeDepth(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	c := conflictCase(t)
	head := c.merge(map[string]string{"f.txt": mergeFeature})
	if err := os.WriteFile(filepath.Join(c.dir, ".gitattributes"), []byte("f.txt merge=union\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.expectSkip(head)
}
