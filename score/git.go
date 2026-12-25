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

// git의 stderr에는 ref와 경로가 섞이므로 오류에 옮기지 않는다.
func (r repo) git(args ...string) ([]byte, error) {
	cmd := exec.CommandContext(r.ctx, "git", append([]string{"-C", r.dir, "--literal-pathspecs"}, args...)...)
	cmd.Env = env()
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s 실패: %w", args[0], err)
	}
	return out.Bytes(), nil
}

// commit은 sha를 전체 커밋 id로 바꾼다. 16진수가 아니면 git에 넘기지 않는다.
// name은 오류에 값 대신 적을 인자 이름이다.
func (r repo) commit(name, sha string) (string, error) {
	if !shaRe.MatchString(sha) {
		return "", fmt.Errorf("%s: 커밋 id가 아니다", name)
	}
	out, err := r.git("rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%s: 커밋이 저장소에 없다: %w", name, err)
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
		return time.Time{}, errors.New("커밋 시각 해석 실패")
	}
	return time.Unix(sec, 0).UTC(), nil
}

// lastOnBranch는 ref의 first-parent 이력에서 커밋 시각이 until 이하인 마지막 커밋이다.
func (r repo) lastOnBranch(ref string, until time.Time) (string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", errors.New("ref가 아니다: -로 시작한다")
	}
	out, err := r.git("rev-list", "-1", "--first-parent", "--until=@"+strconv.FormatInt(until.Unix(), 10), ref, "--")
	if err != nil {
		return "", fmt.Errorf("ref의 이력을 읽을 수 없다: %w", err)
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "", fmt.Errorf("ref에 %s 이전 커밋이 없다", until.Format(time.RFC3339))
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

// change는 두 커밋 사이에 바뀐 파일 하나다. old는 옛 경로, path는 새 경로이고 이름을 바꾸지 않았으면 같다.
type change struct {
	status    byte // A, D, M, R, T
	old, path string
}

// changes는 oldCommit에서 newCommit까지 바뀐 파일 목록이다.
func (r repo) changes(oldCommit, newCommit string) ([]change, error) {
	out, err := r.git("diff-tree", "-r", "-z", "-M", "--name-status", oldCommit, newCommit)
	if err != nil {
		return nil, err
	}
	f := strings.Split(string(out), "\x00")
	var cs []change
	for i := 0; i+1 < len(f); i += 2 {
		if f[i] == "" {
			return nil, errors.New("diff-tree 출력을 해석할 수 없다")
		}
		c := change{status: f[i][0], old: f[i+1], path: f[i+1]}
		if c.status == 'R' {
			if i+2 >= len(f) {
				return nil, errors.New("diff-tree 출력이 잘렸다")
			}
			c.path = f[i+2]
			i++ // 이름 바꿈은 경로가 둘이다
		}
		cs = append(cs, c)
	}
	return cs, nil
}

// renamedTo는 old에서 new로 갈 때 path의 새 이름이다. 이름이 바뀌지 않았거나 지워졌으면 빈 문자열이다.
func (r repo) renamedTo(oldCommit, newCommit, path string) (string, error) {
	cs, err := r.changes(oldCommit, newCommit)
	if err != nil {
		return "", err
	}
	for _, c := range cs {
		if c.status == 'R' && c.old == path {
			return c.path, nil
		}
	}
	return "", nil
}

// firstParents는 sha의 first-parent 이력에서 exclude에서 닿지 않는 커밋을 오래된 순으로 준다.
func (r repo) firstParents(exclude, sha string) ([]string, error) {
	out, err := r.git("rev-list", "--first-parent", "--reverse", sha, "^"+exclude, "--")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// messages는 from..to의 커밋 id와 커밋 메시지 전문이다.
func (r repo) messages(from, to string) (ids, bodies []string, err error) {
	out, err := r.git("log", "-z", "--no-show-signature", "--no-decorate", "--format=%H%n%B", from+".."+to, "--")
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		id, body, _ := strings.Cut(entry, "\n")
		ids, bodies = append(ids, id), append(bodies, body)
	}
	return ids, bodies, nil
}

func (r repo) subject(sha string) (string, error) {
	out, err := r.git("show", "--no-patch", "--no-show-signature", "--format=%s", sha)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(out), "\n"), nil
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
