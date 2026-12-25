package score

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Reason은 판정 불가 이유다.
type Reason string

// 판정 불가 이유 코드.
const (
	ReasonNoLine        Reason = "no_line"           // 줄 범위가 없는 댓글(파일 단위)
	ReasonOldSide       Reason = "old_side"          // 지워진 쪽 줄에 단 댓글
	ReasonCommitMissing Reason = "commit_missing"    // 리뷰한 커밋이 저장소에 없음(force push, 얕은 clone)
	ReasonNotInCommit   Reason = "not_in_commit"     // 리뷰한 커밋에 그 파일이 없음
	ReasonOutOfFile     Reason = "range_out_of_file" // 줄 범위가 파일 밖
	ReasonNotRegular    Reason = "not_regular_file"  // 심볼릭 링크, 서브모듈
	ReasonFileDeleted   Reason = "file_deleted"      // 파일이 지워졌거나 이름 바꿈을 못 찾음
	ReasonBinary        Reason = "binary"            // hunk가 없는 차이
	ReasonMoved         Reason = "moved"             // 지워진 범위가 같은 글자 그대로 다른 자리에 생김
	ReasonRemoved       Reason = "range_removed"     // 머지 커밋에 남은 줄이 없어 그 뒤를 볼 수 없음
)

// span은 파일 하나의 줄 범위다.
type span struct {
	path       string
	start, end int
}

// hunk는 문맥 0줄 diff의 덩어리 하나다. oldLen이 0이면 oldStart 줄 뒤에 끼워 넣은 것이다.
type hunk struct {
	oldStart, oldLen int
	newStart, newLen int
	added            []string
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parseHunks(diff string) ([]hunk, error) {
	var out []hunk
	for i, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			m := hunkHeader.FindStringSubmatch(line)
			if m == nil {
				return nil, fmt.Errorf("git diff %d번째 줄: hunk 헤더를 읽을 수 없다", i+1)
			}
			var n [4]int
			for j, s := range m[1:] {
				if s == "" {
					n[j] = 1
					continue
				}
				v, err := strconv.Atoi(s)
				if err != nil {
					return nil, fmt.Errorf("git diff %d번째 줄: hunk 헤더 숫자가 너무 크다", i+1)
				}
				n[j] = v
			}
			out = append(out, hunk{oldStart: n[0], oldLen: n[1], newStart: n[2], newLen: n[3]})
		case len(out) > 0 && strings.HasPrefix(line, "+"):
			h := &out[len(out)-1]
			h.added = append(h.added, line[1:])
		}
	}
	return out, nil
}

// touches는 h가 옛 쪽 [start, end] 줄을 바꾸는지 본다. 범위 바로 앞뒤에 끼워 넣은 줄은 바꾼 것이 아니다.
func (h hunk) touches(start, end int) bool {
	if h.oldLen == 0 {
		return h.oldStart >= start && h.oldStart < end
	}
	return h.oldStart <= end && h.oldStart+h.oldLen-1 >= start
}

// shift는 살아남은 옛 줄 line의 새 줄 번호다.
func shift(hs []hunk, line int) int {
	delta := 0
	for _, h := range hs {
		last := h.oldStart + h.oldLen - 1
		if h.oldLen == 0 {
			last = h.oldStart
		}
		if last < line {
			delta += h.newLen - h.oldLen
		}
	}
	return line + delta
}

// apply는 옛 쪽 [start, end]가 바뀌었는지와 새 쪽에서 차지하는 범위를 돌려준다.
// 남은 줄이 없으면 newStart가 0이다.
func apply(hs []hunk, start, end int) (changed bool, newStart, newEnd int) {
	var at []int
	for line := start; line <= end; line++ {
		if !slices.ContainsFunc(hs, func(h hunk) bool {
			return h.oldLen > 0 && line >= h.oldStart && line < h.oldStart+h.oldLen
		}) {
			at = append(at, shift(hs, line))
		}
	}
	for _, h := range hs {
		if !h.touches(start, end) {
			continue
		}
		changed = true
		if h.newLen > 0 {
			at = append(at, h.newStart, h.newStart+h.newLen-1)
		}
	}
	if len(at) == 0 {
		return changed, 0, 0
	}
	return changed, slices.Min(at), slices.Max(at)
}

// reappears는 block이 어느 hunk의 추가 줄에 연속으로 그대로 들어 있는지 본다.
func reappears(hs []hunk, block []string) bool {
	for _, h := range hs {
		for i := 0; i+len(block) <= len(h.added); i++ {
			if slices.Equal(h.added[i:i+len(block)], block) {
				return true
			}
		}
	}
	return false
}

// track은 oldCommit의 s가 newCommit까지 바뀌었는지 판정하고 새 자리를 돌려준다.
// reason이 비어 있지 않으면 판정 불가다. next.start가 0이면 남은 줄이 없다.
func (r repo) track(oldCommit, newCommit string, s span) (changed bool, next span, reason Reason, err error) {
	oldBlob, exists, err := r.blob(oldCommit, s.path)
	switch {
	case err != nil:
		return false, span{}, "", err
	case !exists:
		return false, span{}, ReasonNotInCommit, nil
	case oldBlob == "":
		return false, span{}, ReasonNotRegular, nil
	}
	old, err := r.lines(oldBlob)
	if err != nil {
		return false, span{}, "", err
	}
	if s.start < 1 || s.end < s.start || s.end > len(old) {
		return false, span{}, ReasonOutOfFile, nil
	}

	next = s
	newBlob, exists, err := r.blob(newCommit, s.path)
	if err != nil {
		return false, span{}, "", err
	}
	if !exists {
		if next.path, err = r.renamedTo(oldCommit, newCommit, s.path); err != nil {
			return false, span{}, "", err
		}
		if next.path == "" {
			return false, span{}, ReasonFileDeleted, nil
		}
		if newBlob, _, err = r.blob(newCommit, next.path); err != nil {
			return false, span{}, "", err
		}
	}
	if newBlob == "" {
		return false, span{}, ReasonNotRegular, nil
	}
	if newBlob == oldBlob {
		return false, next, "", nil
	}
	hs, err := r.hunks(oldBlob, newBlob)
	if err != nil {
		return false, span{}, "", err
	}
	if len(hs) == 0 {
		return false, span{}, ReasonBinary, nil
	}
	changed, next.start, next.end = apply(hs, s.start, s.end)
	if changed && reappears(hs, old[s.start-1:s.end]) {
		return false, span{}, ReasonMoved, nil
	}
	return changed, next, "", nil
}
