// Package scoretest는 채점 테스트가 쓰는 고정 git 저장소를 만든다.
// 내용, 작성자, 커밋 시각이 고정이라 커밋 id가 실행마다 같다.
package scoretest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Repo는 테스트용 git 저장소다.
type Repo struct {
	t   testing.TB
	Dir string
}

// New는 main 브랜치의 빈 저장소를 만든다.
func New(t testing.TB) *Repo {
	t.Helper()
	r := Open(t, t.TempDir())
	r.Git(time.Time{}, "init", "--quiet", "--initial-branch=main")
	return r
}

// Open은 New로 만든 저장소의 사본처럼 이미 있는 저장소를 연다.
func Open(t testing.TB, dir string) *Repo {
	return &Repo{t: t, Dir: dir}
}

// Git은 사용자·시스템 설정을 끊고 git을 부른다.
func (r *Repo) Git(at time.Time, args ...string) string {
	r.t.Helper()
	// 커밋 뒤에 도는 자동 정리를 끈다. 저장소를 복사하는 테스트가 있어 파일이 그 사이 바뀌면 안 된다.
	cmd := exec.Command("git", append([]string{"-C", r.Dir, "-c", "maintenance.auto=false"}, args...)...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	date := "@" + strconv.FormatInt(at.Unix(), 10) + " +0000"
	cmd.Env = append(cmd.Env,
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.com", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.com", "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Commit은 files를 쓰고(값이 nil이면 삭제) at 시각의 커밋을 만들어 id를 돌려준다.
func (r *Repo) Commit(at time.Time, files map[string]*string) string {
	r.t.Helper()
	return r.CommitMessage(at, "c", files)
}

// CommitMessage는 커밋 메시지를 정하는 Commit이다.
func (r *Repo) CommitMessage(at time.Time, message string, files map[string]*string) string {
	r.t.Helper()
	for name, body := range files {
		p := filepath.Join(r.Dir, name)
		if body == nil {
			if err := os.Remove(p); err != nil {
				r.t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(*body), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.Git(at, "add", "--all")
	r.Git(at, "commit", "--quiet", "--allow-empty", "-m", message)
	return r.Git(at, "rev-parse", "HEAD")
}

// Text는 줄마다 줄바꿈을 붙인 파일 내용이다.
func Text(lines ...string) *string {
	s := strings.Join(lines, "\n") + "\n"
	return &s
}
