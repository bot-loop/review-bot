package finding

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FileDiff는 diff 안의 파일 하나다.
type FileDiff struct {
	Path  string       // 새 쪽 경로(b/ 뗌)
	Hunks []Hunk       // 길이 0 hunk는 넣지 않는다
	Added map[int]bool // 새 쪽 추가 줄 번호
}

// Hunk는 새 쪽 줄 범위 [Start, End]다.
type Hunk struct{ Start, End int }

// Diff는 새 쪽 경로에서 파일로 가는 표다.
type Diff map[string]*FileDiff

var hunkHeader = regexp.MustCompile(`^@@ -(\d{1,9})(?:,(\d{1,9}))? \+(\d{1,9})(?:,(\d{1,9}))? @@`)

// fileState는 diff --git 한 덩어리를 읽는 동안의 상태다.
type fileState struct {
	path    string // 새 쪽 경로. 모르거나 건너뛰는 파일이면 빈 문자열
	deleted bool
	fd      *FileDiff
}

// ParseDiff는 unified git diff에서 파일별 새 쪽 hunk 범위와 추가 줄을 읽는다.
// 따옴표로 감싼 경로의 파일은 건너뛴다. hunk 본문이 헤더 길이와 맞지 않거나
// diff --git이 하나도 없으면 오류다.
func ParseDiff(r io.Reader) (Diff, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("diff 읽기 실패: %w", err)
	}
	lines := strings.Split(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	d := Diff{}
	var cur *fileState
	sawFile := false
	finish := func() {
		if cur != nil && cur.path != "" && !cur.deleted {
			cur.fd.Path = cur.path
			d[cur.path] = cur.fd
		}
		cur = nil
	}

	for i := 0; i < len(lines); {
		line := strings.TrimSuffix(lines[i], "\r")
		switch {
		case strings.HasPrefix(line, "diff --git "):
			finish()
			sawFile = true
			cur = &fileState{path: pathFromGitLine(line), fd: &FileDiff{Added: map[int]bool{}}}
			i++
		case cur == nil:
			i++ // 첫 diff --git 앞의 내용은 무시한다
		case strings.HasPrefix(line, "@@"):
			next, err := parseHunk(cur, lines, i)
			if err != nil {
				return nil, err
			}
			i = next
		default:
			if err := parseHeaderLine(cur, line); err != nil {
				return nil, fmt.Errorf("diff 형식 오류: %d번째 줄 %w", i+1, err)
			}
			i++
		}
	}
	finish()
	if !sawFile {
		return nil, errors.New("diff 형식 오류: diff --git 줄이 없다")
	}
	return d, nil
}

// pathFromGitLine은 "diff --git a/X b/X"에서 X를 얻는다. 이름 바꿈처럼 두 쪽이 다르거나
// 따옴표 경로면 빈 문자열을 돌려주고, 뒤따르는 rename to·+++ 줄이 정한다.
func pathFromGitLine(line string) string {
	rest := strings.TrimPrefix(line, "diff --git ")
	if n := len(rest) - 5; n >= 1 && n%2 == 0 {
		x := rest[2 : 2+n/2]
		if rest == "a/"+x+" b/"+x {
			return x
		}
	}
	return ""
}

// parseHeaderLine의 오류에는 줄의 글을 적지 않는다. 위치는 ParseDiff가 붙인다.
func parseHeaderLine(cur *fileState, line string) error {
	switch {
	case strings.HasPrefix(line, "deleted file mode "):
		cur.deleted = true
	case strings.HasPrefix(line, "rename to "):
		cur.path = unquoted(strings.TrimPrefix(line, "rename to "))
	case strings.HasPrefix(line, "--- "):
		// 옛 쪽 경로는 쓰지 않는다
	case strings.HasPrefix(line, "+++ "):
		target := line[4:]
		if i := strings.IndexByte(target, '\t'); i >= 0 {
			target = target[:i]
		}
		switch {
		case target == "/dev/null":
			cur.deleted = true
		case strings.HasPrefix(target, `"`):
			cur.path = ""
		case strings.HasPrefix(target, "b/"):
			cur.path = target[2:]
		default:
			return errors.New("+++ 경로를 지원하지 않는다")
		}
	case line != "" && strings.IndexByte("+- ", line[0]) >= 0:
		return errors.New("hunk 본문이 헤더 길이보다 길다")
	}
	return nil
}

// unquoted는 따옴표로 감싼 경로를 건너뛰려고 빈 문자열로 바꾼다.
func unquoted(p string) string {
	if strings.HasPrefix(p, `"`) {
		return ""
	}
	return p
}

// parseHunk는 lines[start]의 @@ 헤더와 본문을 읽고 다음 줄 위치를 돌려준다.
func parseHunk(cur *fileState, lines []string, start int) (int, error) {
	m := hunkHeader.FindStringSubmatch(lines[start])
	if m == nil {
		return 0, fmt.Errorf("diff 형식 오류: %d번째 줄 hunk 헤더를 읽을 수 없다", start+1)
	}
	oldLen := atoiOr(m[2], 1)
	newStart, _ := strconv.Atoi(m[3])
	newLen := atoiOr(m[4], 1)

	i := start + 1
	newLine := newStart
	oldLeft, newLeft := oldLen, newLen
	for oldLeft > 0 || newLeft > 0 {
		if i >= len(lines) {
			return 0, errors.New("diff 형식 오류: hunk가 잘렸다")
		}
		body := strings.TrimSuffix(lines[i], "\r")
		if strings.HasPrefix(body, `\`) {
			i++
			continue
		}
		if body == "" {
			return 0, fmt.Errorf("diff 형식 오류: %d번째 줄 hunk 본문이 맞지 않는다", i+1)
		}
		switch body[0] {
		case '+':
			newLeft--
			cur.fd.Added[newLine] = true
			newLine++
		case ' ':
			oldLeft--
			newLeft--
			newLine++
		case '-':
			oldLeft--
		default:
			return 0, fmt.Errorf("diff 형식 오류: %d번째 줄 hunk 본문이 맞지 않는다", i+1)
		}
		if oldLeft < 0 || newLeft < 0 {
			return 0, fmt.Errorf("diff 형식 오류: %d번째 줄 hunk가 헤더 길이를 넘는다", i+1)
		}
		i++
	}
	if newLen > 0 {
		cur.fd.Hunks = append(cur.fd.Hunks, Hunk{Start: newStart, End: newStart + newLen - 1})
	}
	return i, nil
}

func atoiOr(s string, def int) int {
	if s == "" {
		return def
	}
	n, _ := strconv.Atoi(s) // 정규식이 숫자 1~9자리만 통과시킨다
	return n
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
