package score

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// repo는 로컬 git 저장소 하나다. 읽기 명령만 부르고 네트워크는 쓰지 않는다.
type repo struct {
	ctx context.Context
	dir string
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// env는 호출자의 GIT_* 변수를 뺀다. GIT_DIR 같은 값이 --repo 대신 다른 저장소를 가리키지 않게 한다.
func env() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			out = append(out, kv)
		}
	}
	// 부분 clone에서 빠진 객체를 원격에서 가져오지 않는다.
	return append(out, "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
}

func (r repo) git(args ...string) ([]byte, error) {
	cmd := exec.CommandContext(r.ctx, "git", append([]string{"-C", r.dir, "--literal-pathspecs"}, args...)...)
	cmd.Env = env()
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s 실패: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// commit은 sha를 전체 커밋 id로 바꾼다. 16진수가 아니면 git에 넘기지 않는다.
func (r repo) commit(sha string) (string, error) {
	if !shaRe.MatchString(sha) {
		return "", fmt.Errorf("커밋 id가 아니다: %q", sha)
	}
	out, err := r.git("rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("커밋 %s가 저장소에 없다: %w", sha, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r repo) commitTime(sha string) (time.Time, error) {
	out, err := r.git("show", "--no-patch", "--no-show-signature", "--format=%ct", sha)
	if err != nil {
		return time.Time{}, err
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("커밋 시각 해석 실패: %w", err)
	}
	return time.Unix(sec, 0).UTC(), nil
}

// lastOnBranch는 ref의 first-parent 이력에서 커밋 시각이 until 이하인 마지막 커밋이다.
func (r repo) lastOnBranch(ref string, until time.Time) (string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("ref가 아니다: %q", ref)
	}
	out, err := r.git("rev-list", "-1", "--first-parent", "--until=@"+strconv.FormatInt(until.Unix(), 10), ref, "--")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "", fmt.Errorf("%s에 %s 이전 커밋이 없다", ref, until.Format(time.RFC3339))
	}
	return sha, nil
}

// contains는 ancestor가 sha의 조상이거나 같은 커밋인지 본다.
func (r repo) contains(sha, ancestor string) (bool, error) {
	_, err := r.git("merge-base", "--is-ancestor", ancestor, sha)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// blob은 커밋 안 path의 일반 파일 blob id다. 없거나 일반 파일이 아니면 빈 문자열이다.
func (r repo) blob(commit, path string) (id string, exists bool, err error) {
	out, err := r.git("ls-tree", "-z", "--full-tree", commit, "--", path)
	if err != nil {
		return "", false, err
	}
	entry, _, _ := strings.Cut(string(out), "\x00")
	meta, name, ok := strings.Cut(entry, "\t")
	if !ok || name != path {
		return "", false, nil
	}
	f := strings.Fields(meta) // <mode> <type> <id>
	if len(f) != 3 || f[1] != "blob" || !strings.HasPrefix(f[0], "100") {
		return "", true, nil
	}
	return f[2], true, nil
}

// renamedTo는 old에서 new로 갈 때 path의 새 이름이다. 이름이 바뀌지 않았거나 지워졌으면 빈 문자열이다.
func (r repo) renamedTo(oldCommit, newCommit, path string) (string, error) {
	out, err := r.git("diff-tree", "-r", "-z", "-M", "--name-status", oldCommit, newCommit)
	if err != nil {
		return "", err
	}
	f := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if !strings.HasPrefix(f[i], "R") {
			continue
		}
		if i+2 >= len(f) {
			break
		}
		if f[i+1] == path {
			return f[i+2], nil
		}
		i++ // 이름 바꿈은 경로가 둘이다
	}
	return "", nil
}

// hunks는 두 blob의 차이를 문맥 0줄로 읽는다. 사용자 설정이 결과를 바꾸지 않게 옵션을 고정한다.
func (r repo) hunks(oldBlob, newBlob string) ([]hunk, error) {
	out, err := r.git("diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=0",
		"--inter-hunk-context=0", "--diff-algorithm=myers", "--indent-heuristic", oldBlob, newBlob)
	if err != nil {
		return nil, err
	}
	return parseHunks(string(out))
}

func (r repo) lines(blob string) ([]string, error) {
	out, err := r.git("cat-file", "blob", blob)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"), nil
}
