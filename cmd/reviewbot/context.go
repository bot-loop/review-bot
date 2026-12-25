package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	osexec "os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bot-loop/review-bot/finding"
)

const contextUsage = `       reviewbot context --repo-dir <폴더> --pr <번호> --base <SHA> --head <SHA>
                        --data-scope <internal|customer> --test-artifact <폴더> --out <폴더>`

const (
	maxRulesBytes      = 256 << 10
	maxTestResultBytes = 512 << 10
	testResultName     = "test-result.json"
)

// test job 결과 상태.
const (
	testPassed  = "passed"
	testFailed  = "failed"
	testNotRun  = "not_run"
	testMissing = "missing"
	testInvalid = "invalid"
)

var shaRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// contextMeta는 meta.json이다. plan이 분석 결과가 어느 커밋의 것인지 대조한다.
type contextMeta struct {
	Version      int       `json:"version"`
	PR           int       `json:"pr"`
	BaseSHA      string    `json:"base_sha"`
	HeadSHA      string    `json:"head_sha"`
	DataScope    string    `json:"data_scope"`
	TestStatus   string    `json:"test_status"`
	Rules        []ruleRef `json:"rules"`
	RulesSkipped []string  `json:"rules_skipped"`
}

type ruleRef struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type rule struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Content string `json:"content"`
}

type rulesFile struct {
	Version int    `json:"version"`
	Rules   []rule `json:"rules"`
}

type testResult struct {
	Version  int    `json:"version"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code"`
	LogTail  string `json:"log_tail"`
}

// runContext는 모델 입력 폴더를 만든다. 네트워크를 쓰지 않고 git만 셸 없이 실행한다.
func runContext(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("context", flag.ContinueOnError)
	repoDir := fl.String("repo-dir", "", "호출 저장소 clone")
	pr := fl.Int("pr", 0, "PR 번호")
	base := fl.String("base", "", "기준 커밋")
	head := fl.String("head", "", "PR head 커밋")
	scope := fl.String("data-scope", "", "데이터 범위")
	testDir := fl.String("test-artifact", "", "test job artifact 폴더")
	out := fl.String("out", "", "출력 폴더")
	stderr, ok := parseArgs(fl, args, stderr)
	if !ok {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *repoDir == "" || *pr < 1 || !shaRe.MatchString(*base) || !shaRe.MatchString(*head) ||
		*testDir == "" || *out == "" {
		say(stderr, usage)
		return exitUsage
	}
	switch *scope {
	case "internal":
	case "customer":
		say(stderr, "data-scope가 customer라 모델 입력을 만들지 않는다")
		return exitInput
	default:
		say(stderr, usage)
		return exitUsage
	}

	repo := gitRepo(*repoDir)
	for i, sha := range []string{*base, *head} {
		if _, err := repo.run("cat-file", "-e", sha+"^{commit}"); err != nil {
			say(stderr, "저장소에 커밋이 없다:", []string{"--base", "--head"}[i])
			return exitInput
		}
	}
	diff, changed, err := repo.diff(*base, *head)
	if err != nil {
		say(stderr, err)
		return exitInput
	}
	rules, skipped, err := repo.rules(*base, changed)
	if err != nil {
		say(stderr, err)
		return exitInput
	}
	test := readTestResult(*testDir)

	meta := contextMeta{
		Version: 1, PR: *pr, BaseSHA: *base, HeadSHA: *head, DataScope: *scope,
		TestStatus: test.Status, Rules: []ruleRef{}, RulesSkipped: skipped,
	}
	for _, r := range rules {
		meta.Rules = append(meta.Rules, ruleRef{Path: r.Path, SHA256: r.SHA256})
	}
	files := map[string][]byte{"review.diff": diff}
	for name, v := range map[string]any{
		"meta.json":  meta,
		"rules.json": rulesFile{Version: 1, Rules: rules},
		"test.json":  test,
	} {
		if files[name], err = encodeJSON(v); err != nil {
			say(stderr, err)
			return exitUsage
		}
	}
	if err := writeDirAtomic(*out, files); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// gitRepo는 호출 저장소의 폴더다.
type gitRepo string

// run은 git을 실행해 stdout을 돌려준다. git의 stderr에는 PR이 정한 글이 섞일 수 있어 옮기지 않는다.
func (r gitRepo) run(args ...string) ([]byte, error) {
	out, code, err := r.runStatus(args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("git 실행 실패: 종료 코드 %d", code)
	}
	return out, nil
}

// runStatus는 run과 같지만 0이 아닌 종료 코드를 오류 대신 돌려준다. err는 git을 실행하지 못했거나
// 신호로 끝난 경우다. 종료 코드로 답하는 명령(merge-base --is-ancestor, merge-tree)에 쓴다.
func (r gitRepo) runStatus(args ...string) ([]byte, int, error) {
	cmd := osexec.Command("git", append([]string{"-C", string(r)}, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		var exit *osexec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return out.Bytes(), exit.ExitCode(), nil
		}
		return nil, 0, fmt.Errorf("git 실행 실패: %w", err)
	}
	return out.Bytes(), 0, nil
}

// diff는 base...head의 unified diff와 바뀐 경로 목록이다.
// --attr-source로 base의 .gitattributes만 써서 PR이 diff를 숨기지 못하게 한다.
func (r gitRepo) diff(base, head string) ([]byte, []string, error) {
	args := []string{
		"--attr-source=" + base, "diff", "--no-ext-diff", "--no-textconv", "--no-color",
		"--src-prefix=a/", "--dst-prefix=b/", "-M",
	}
	span := base + "..." + head
	diff, err := r.run(append(args, span, "--")...)
	if err != nil {
		return nil, nil, err
	}
	if len(diff) > maxDiffBytes {
		return nil, nil, fmt.Errorf("diff가 크기 한도(%d바이트)를 넘었다", maxDiffBytes)
	}
	if _, err := finding.ParseDiff(bytes.NewReader(diff)); err != nil {
		return nil, nil, errors.New("diff를 해석할 수 없다")
	}
	names, err := r.run(append(args, "--name-only", "-z", span, "--")...)
	if err != nil {
		return nil, nil, err
	}
	return diff, splitNUL(names), nil
}

// changedFiles는 base...head에서 바뀐 파일의 새 경로다. 지운 파일은 뺀다.
// -z라 한글 경로도 따옴표로 감싸지 않는다.
func (r gitRepo) changedFiles(base, head string) ([]string, error) {
	names, err := r.run("--attr-source="+base, "diff", "--name-only", "-z", "--no-ext-diff", "--diff-filter=d", "-M",
		base+"..."+head, "--")
	if err != nil {
		return nil, err
	}
	return splitNUL(names), nil
}

// rules는 base 커밋에서 모델 입력에 넣을 지시문을 읽는다. head는 보지 않는다.
// 루트와 바뀐 파일의 상위 폴더에 있는 AGENTS.md·CLAUDE.md, 루트 rules/의 md·yaml·yml이 대상이다.
func (r gitRepo) rules(base string, changed []string) ([]rule, []string, error) {
	dirs := map[string]bool{".": true}
	for _, p := range changed {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	tree, err := r.run("ls-tree", "-r", "-z", base)
	if err != nil {
		return nil, nil, err
	}
	rules, skipped := []rule{}, []string{}
	total := 0
	for _, entry := range splitNUL(tree) {
		// "<모드> <종류> <객체 ID>\t<경로>"
		info, p, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(info)
		if !ok || len(fields) != 3 {
			return nil, nil, errors.New("git ls-tree 출력을 해석할 수 없다")
		}
		if !isInstructionFile(p, dirs) {
			continue
		}
		if mode := fields[0]; mode != "100644" && mode != "100755" {
			skipped = append(skipped, p)
			continue
		}
		content, err := r.run("cat-file", "blob", fields[2])
		if err != nil {
			return nil, nil, err
		}
		if total += len(content); total > maxRulesBytes {
			return nil, nil, fmt.Errorf("규칙 파일 합계가 %d바이트를 넘었다", maxRulesBytes)
		}
		if !utf8.Valid(content) {
			return nil, nil, errors.New("규칙 파일이 UTF-8이 아니다")
		}
		sum := sha256.Sum256(content)
		rules = append(rules, rule{Path: p, SHA256: hex.EncodeToString(sum[:]), Content: string(content)})
	}
	slices.SortFunc(rules, func(a, b rule) int { return strings.Compare(a.Path, b.Path) })
	return rules, skipped, nil
}

func isInstructionFile(p string, dirs map[string]bool) bool {
	name := path.Base(p)
	if containsFold([]string{"AGENTS.md", "CLAUDE.md"}, name) && dirs[path.Dir(p)] {
		return true
	}
	top, _, nested := strings.Cut(p, "/")
	return nested && strings.EqualFold(top, "rules") &&
		containsFold([]string{".md", ".yaml", ".yml"}, path.Ext(name))
}

func splitNUL(b []byte) []string {
	s := strings.TrimSuffix(string(b), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

// readTestResult는 test job의 artifact를 읽는다. PR 코드가 고쳤을 수 있는 입력이다.
// 형식 위반에서 멈추면 artifact를 깨뜨려 리뷰를 없앨 수 있으므로 invalid로 두고 계속한다.
func readTestResult(dir string) testResult {
	invalid := testResult{Version: 1, Status: testInvalid}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return testResult{Version: 1, Status: testMissing}
	}
	files, _, err := readArtifact(dir, []string{testResultName}, maxTestResultBytes)
	if err != nil {
		return invalid
	}
	// 필드가 빠진 것과 exit_code가 null인 것을 구분하려고 RawMessage로 받는다.
	var raw struct {
		Version  *int            `json:"version"`
		ExitCode json.RawMessage `json:"exit_code"`
		LogTail  *string         `json:"log_tail"`
	}
	if err := decodeStrict(files[testResultName], &raw); err != nil ||
		raw.Version == nil || *raw.Version != 1 || raw.ExitCode == nil || raw.LogTail == nil {
		return invalid
	}
	var code *int
	if err := json.Unmarshal(raw.ExitCode, &code); err != nil {
		return invalid
	}
	res := testResult{Version: 1, ExitCode: code, LogTail: *raw.LogTail}
	switch {
	case code == nil:
		res.Status = testNotRun
	case *code == 0:
		res.Status = testPassed
	case *code > 0 && *code <= 255:
		res.Status = testFailed
	default:
		return invalid
	}
	return res
}
