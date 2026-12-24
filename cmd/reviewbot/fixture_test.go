package main

import (
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// fixtureRoot는 fixture의 원본을 두는 폴더다. 패키지의 테스트가 모두 끝나면 지운다.
var fixtureRoot string

// testModelKey는 모든 테스트가 기본으로 쓰는 모델 키다. 다른 값이 필요한 테스트만 t.Setenv로 바꾼다.
const testModelKey = "test-key"

// TestMain은 전역·시스템 git 설정을 끄고 모델 키를 넣는다. t.Setenv로 하면 그 테스트를 병렬로 돌릴 수 없다.
func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	for key, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", modelKeyEnv: testModelKey,
	} {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	root, err := os.MkdirTemp("", "reviewbot-fixture-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fixtureRoot = root
	code := m.Run()
	if err := os.RemoveAll(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return code
}

type fixtureEntry struct {
	mu    sync.Mutex
	dir   string // 비면 아직 만들지 않았다
	value any
}

var fixtureEntries sync.Map // 이름 → *fixtureEntry

// fixture는 build가 빈 폴더에 만든 것을 이름마다 한 번만 만든다. 테스트마다 새 사본의 경로와 build의 반환값을 준다.
// 커밋 하나에 git을 세 번 부르므로 같은 저장소를 테스트마다 만들면 패키지 시간의 대부분이 된다.
// build가 실패하면 그 테스트만 실패하고 다음 테스트가 다시 만든다.
func fixture[T any](t *testing.T, name string, build func(dir string) T) (string, T) {
	t.Helper()
	v, _ := fixtureEntries.LoadOrStore(name, &fixtureEntry{})
	e := v.(*fixtureEntry)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dir == "" {
		dir, err := os.MkdirTemp(fixtureRoot, "")
		if err != nil {
			t.Fatal(err)
		}
		e.value = build(dir)
		e.dir = dir
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(e.dir)); err != nil {
		t.Fatal(err)
	}
	return dir, e.value.(T)
}

// fixtureName은 만드는 데 쓴 파일 내용으로 이름을 짓는다. 내용이 다르면 다른 원본이다. fmt는 맵을 키 순서로 쓴다.
func fixtureName(kind string, files ...map[string]string) string {
	return fmt.Sprintf("%s %q", kind, files)
}

// contextFixture는 두 커밋의 저장소와 그 저장소에 context를 돌린 출력이다.
type contextFixture struct {
	repo       fixtureRepo
	base, head string
	contextDir string
}

func newContextFixture(t *testing.T, baseFiles, headFiles map[string]string) contextFixture {
	t.Helper()
	dir, shas := fixture(t, fixtureName("context", baseFiles, headFiles), func(dir string) [2]string {
		r := initRepo(t, filepath.Join(dir, "repo"))
		base := r.commit(baseFiles)
		head := r.commit(headFiles)
		ctx := r.contextTo(filepath.Join(dir, "context"), base, head, "internal", "")
		if ctx.code != 0 {
			t.Fatalf("context code=%d stderr=%q", ctx.code, ctx.stderr)
		}
		return [2]string{base, head}
	})
	return contextFixture{
		repo: fixtureRepo{t: t, dir: filepath.Join(dir, "repo")}, base: shas[0], head: shas[1],
		contextDir: filepath.Join(dir, "context"),
	}
}

func TestFixtureCopiesAreIndependent(t *testing.T) {
	t.Parallel()
	builds := 0
	get := func() string {
		dir, value := fixture(t, t.Name(), func(dir string) int {
			builds++
			writeFile(t, dir, "a", "원본")
			return builds
		})
		if value != 1 {
			t.Errorf("반환값 = %d", value)
		}
		return filepath.Join(dir, "a")
	}
	first := get()
	writeTestFile(t, first, "바꿈")
	if second := get(); second == first || readSource(t, second) != "원본" {
		t.Errorf("앞선 사본의 변경이 %s에 보인다", second)
	}
	if builds != 1 {
		t.Errorf("원본을 %d번 만들었다", builds)
	}
}

func TestFixtureRebuildsAfterFailure(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// t.Fatal은 Goexit으로 끝난다.
		fixture(t, t.Name(), func(string) int { runtime.Goexit(); return 1 })
	}()
	<-done
	if _, value := fixture(t, t.Name(), func(string) int { return 2 }); value != 2 {
		t.Errorf("반환값 = %d", value)
	}
}

// 이름에 내용이 빠지면 다른 테스트의 저장소를 받는다.
func TestContextFixtureSeparatesContents(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"one\n", "two\n"} {
		c := newContextFixture(t, map[string]string{"a": "0\n"}, map[string]string{"a": body})
		if got := c.repo.git("show", c.head+":a") + "\n"; got != body {
			t.Errorf("head의 a = %q, want %q", got, body)
		}
	}
}

func TestGitConfigIsolated(t *testing.T) {
	config := writeFile(t, t.TempDir(), ".gitconfig", "[reviewbot]\n\tleak = yes\n")
	t.Setenv("HOME", filepath.Dir(config))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_SYSTEM", config)
	if out, err := osexec.Command("git", "config", "--get", "reviewbot.leak").Output(); err == nil {
		t.Errorf("테스트 밖의 git 설정을 읽었다: %s", out)
	}
}
