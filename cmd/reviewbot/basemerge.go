package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
)

// baseMergeOnly는 c가 base를 합치고 충돌을 해소한 것 말고는 바꾸지 않은 병합 커밋인지 본다.
// 맞으면 첫째 부모를 함께 돌려준다. 판단이 갈리면 false다(리뷰를 실행하는 쪽).
func (r gitRepo) baseMergeOnly(base, c string) (first string, ok bool, err error) {
	line, err := r.run("rev-list", "--parents", "-n", "1", c)
	if err != nil {
		return "", false, err
	}
	ids := strings.Fields(string(line)) // 커밋, 부모들
	if len(ids) != 3 {
		return "", false, nil
	}
	p1, p2 := ids[1], ids[2]
	_, code, err := r.runStatus("merge-base", "--is-ancestor", p2, base)
	if err != nil || code > 1 {
		return "", false, gitFailed("merge-base", err)
	}
	if code != 0 {
		return "", false, nil
	}

	// 병합을 다시 계산한다. --attr-source로 base의 .gitattributes만 쓰고, 표식 모양이 설정에 따라
	// 달라지지 않게 conflictStyle을 고정한다. 종료 코드 0은 충돌 없음, 1은 충돌이다.
	out, code, err := r.runStatus("--attr-source="+base, "-c", "merge.conflictStyle=merge",
		"merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", p1, p2)
	if err != nil || code > 1 {
		return "", false, gitFailed("merge-tree", err)
	}
	names := splitNUL(out) // 트리, 충돌 파일들
	if len(names) == 0 {
		return "", false, errors.New("git merge-tree 출력을 해석할 수 없다")
	}
	tree, conflicts := names[0], names[1:]

	raw, err := r.run("diff-tree", "-r", "-z", "--no-renames", tree, c+"^{tree}")
	if err != nil {
		return "", false, err
	}
	// ":<모드> <모드> <객체> <객체> <상태>\x00<경로>\x00"의 되풀이다.
	entries := splitNUL(raw)
	if len(entries)%2 != 0 {
		return "", false, errors.New("git diff-tree 출력을 해석할 수 없다")
	}
	resolved := 0
	for i := 0; i < len(entries); i += 2 {
		f := strings.Fields(strings.TrimPrefix(entries[i], ":"))
		if len(f) != 5 {
			return "", false, errors.New("git diff-tree 출력을 해석할 수 없다")
		}
		oldMode, newMode, status := f[0], f[1], f[4]
		if !slices.Contains(conflicts, entries[i+1]) || status != "M" || oldMode != newMode ||
			(oldMode != "100644" && oldMode != "100755") {
			return "", false, nil
		}
		merged, err := r.run("cat-file", "blob", f[2])
		if err != nil {
			return "", false, err
		}
		actual, err := r.run("cat-file", "blob", f[3])
		if err != nil {
			return "", false, err
		}
		if !isResolution(merged, actual, p1, p2) {
			return "", false, nil
		}
		resolved++
	}
	// 계산한 내용 그대로인 충돌 파일은 표식이 남은 것이다.
	if resolved != len(conflicts) {
		return "", false, nil
	}
	return p1, true, nil
}

func gitFailed(command string, err error) error {
	if err != nil {
		return err
	}
	return errors.New("git " + command + " 실행 실패")
}

// hunk는 충돌 표식이 든 내용의 한 조각이다. 고정 구간이면 fixed, 충돌 구간이면 ours와 theirs를 쓴다.
type hunk struct {
	conflict            bool
	fixed, ours, theirs []byte
}

// splitConflicts는 merge-tree가 만든 내용을 고정 구간과 충돌 구간으로 나눈다.
// 표식은 커밋 ID까지 정확히 같은 줄만 본다. 한 구간에 =======가 둘이거나 짝이 맞지 않으면 false다.
func splitConflicts(merged []byte, p1, p2 string) ([]hunk, bool) {
	const (
		outside = iota
		inOurs
		inTheirs
	)
	open, mid, end := "<<<<<<< "+p1+"\n", "=======\n", ">>>>>>> "+p2+"\n"
	var out []hunk
	var cur hunk
	state := outside
	for _, line := range bytes.SplitAfter(merged, []byte("\n")) {
		switch s := string(line); {
		case state == outside && s == open:
			out = append(out, cur)
			cur, state = hunk{conflict: true}, inOurs
		case state == inOurs && s == mid:
			state = inTheirs
		case state == inTheirs && s == end:
			out = append(out, cur)
			cur, state = hunk{}, outside
		case s == open || s == end || (state == inTheirs && s == mid):
			return nil, false
		case state == outside:
			cur.fixed = append(cur.fixed, line...)
		case state == inOurs:
			cur.ours = append(cur.ours, line...)
		default:
			cur.theirs = append(cur.theirs, line...)
		}
	}
	if state != outside {
		return nil, false
	}
	return append(out, cur), true
}

// isResolution은 actual이 고정 구간은 그대로 두고 충돌 구간마다 p1 쪽, p2 쪽, p1+p2, p2+p1 가운데
// 하나를 골라 이어 붙인 내용인지 본다. 충돌 구간에 새로 쓴 줄은 코드 변경이다.
func isResolution(merged, actual []byte, p1, p2 string) bool {
	hunks, ok := splitConflicts(merged, p1, p2)
	if !ok {
		return false
	}
	// 고를 때마다 길이가 달라지므로 지금까지 맞은 끝 위치를 모두 들고 간다.
	ends := map[int]bool{0: true}
	for _, h := range hunks {
		choices := [][]byte{h.fixed}
		if h.conflict {
			choices = [][]byte{h.ours, h.theirs, slices.Concat(h.ours, h.theirs), slices.Concat(h.theirs, h.ours)}
		}
		next := map[int]bool{}
		for at := range ends {
			for _, c := range choices {
				if bytes.HasPrefix(actual[at:], c) {
					next[at+len(c)] = true
				}
			}
		}
		ends = next
	}
	return ends[len(actual)]
}
