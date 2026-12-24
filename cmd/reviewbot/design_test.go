package main

import (
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/verify"
)

const rulesDesign = "../../docs/design/v0.1-rules.md"

// designSection은 설계 문서에서 heading으로 시작하는 2단계 절의 본문을 꺼낸다.
// 코드 울타리 안의 `## ` 줄은 절의 경계가 아니다.
func designSection(t *testing.T, heading string) string {
	t.Helper()
	var body strings.Builder
	found, fenced := false, false
	for line := range strings.Lines(readSource(t, rulesDesign)) {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "```") {
			fenced = !fenced
		}
		if !fenced && strings.HasPrefix(line, "## ") {
			if found {
				break
			}
			found = strings.HasPrefix(line, "## "+heading)
			continue
		}
		if found {
			body.WriteString(line)
		}
	}
	if !found {
		t.Fatalf("%s에 %q 절이 없다", rulesDesign, heading)
	}
	return body.String()
}

// designTableTests는 절의 표에 적힌 테스트 이름을 꺼낸다. `/이름`은 같은 줄에서 앞에 적은 테스트의 하위 테스트다.
func designTableTests(section string) []string {
	var names []string
	for line := range strings.Lines(section) {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		parent := ""
		for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(line, -1) {
			switch name := m[1]; {
			case strings.HasPrefix(name, "Test"):
				parent, _, _ = strings.Cut(name, "/")
				names = append(names, name)
			case strings.HasPrefix(name, "/") && parent != "":
				names = append(names, parent+name)
			}
		}
	}
	return names
}

func TestDesignTableTests(t *testing.T) {
	const section = "| 안전장치 | `max` | `TestA/x`(`/y`), `TestB`, `/z/<경우>` |\n- `TestOutside`\n| `/tmp` | `record` |\n"
	want := []string{"TestA/x", "TestA/y", "TestB", "TestB/z/<경우>"}
	if got := designTableTests(section); !slices.Equal(got, want) {
		t.Errorf("designTableTests = %q, want %q", got, want)
	}
}

// unmergedTests는 #21의 B가 더할 테스트다. B가 병합되지 않아 코드에 없다. 생기면 실패하므로 그때 지운다.
var unmergedTests = []string{
	"TestReviewWorkflowModelStepsGated",
	"TestWorkflowCheckCatchesMutations/finder_ungated",
	"TestWorkflowCheckCatchesMutations/verifier_ungated",
	"TestWorkflowCheckCatchesMutations/history_token_in_test",
}

// goTest는 저장소 루트에서 go test를 실행하고 표준 출력을 돌려준다.
func goTest(t *testing.T, args ...string) string {
	t.Helper()
	cmd := osexec.Command("go", append([]string{"test"}, args...)...)
	cmd.Dir = "../.."
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go test %v: %v\n%s%s", args, err, out, stderr.String())
	}
	return string(out)
}

// declaredTests는 패키지에 선언된 테스트 함수 이름이다.
func declaredTests(t *testing.T, pkg string) []string {
	t.Helper()
	// 자식 프로세스가 읽는 파일은 테스트 캐시가 모른다. 폴더를 열어 두면 안의 파일이 바뀔 때 다시 실행된다.
	if _, err := os.ReadDir(filepath.Join("../..", pkg)); err != nil {
		t.Fatal(err)
	}
	return strings.Fields(goTest(t, "-list", "^Test", pkg))
}

// passedTests는 pattern으로 실행해 통과한 테스트와 하위 테스트의 이름이다.
func passedTests(t *testing.T, pattern string, pkgs []string) []string {
	t.Helper()
	out := goTest(t, append([]string{"-json", "-count=1", "-run", pattern}, pkgs...)...)
	var passed []string
	for dec := json.NewDecoder(strings.NewReader(out)); dec.More(); {
		var event struct{ Action, Test string }
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Action == "pass" {
			passed = append(passed, event.Test)
		}
	}
	return passed
}

// 안전장치 표가 가리키는 테스트는 코드에 있고 같은 절의 검증 명령으로 실행돼야 한다.
func TestDesignVerifyCommandRunsTableTests(t *testing.T) {
	t.Parallel()
	declared := map[string][]string{}
	var subtests, parents, pkgs []string
	for _, heading := range []string{"#2 ", "#3 ", "#5 ", "#6 ", "#21 "} {
		section := designSection(t, heading)
		command := regexp.MustCompile(`(?m)^go test -race (.+) -run '([^']+)' -v$`).FindStringSubmatch(section)
		if command == nil {
			t.Fatalf("%s절에 -run 검증 명령이 없다", heading)
		}
		run := regexp.MustCompile(command[2])
		var tests []string
		for _, pkg := range strings.Fields(command[1]) {
			if declared[pkg] == nil {
				declared[pkg] = declaredTests(t, pkg)
			}
			tests = append(tests, declared[pkg]...)
			if !slices.Contains(pkgs, pkg) {
				pkgs = append(pkgs, pkg)
			}
		}
		names := designTableTests(section)
		if len(names) == 0 {
			t.Fatalf("%s절의 표에 테스트 이름이 없다", heading)
		}
		for _, name := range names {
			top, _, sub := strings.Cut(name, "/")
			if slices.Contains(unmergedTests, name) {
				// 하위 테스트는 실행 결과에서 없는지 확인한다.
				if !sub && slices.Contains(tests, top) {
					t.Errorf("%s가 코드에 있다. unmergedTests에서 지운다", name)
				} else if sub {
					parents = append(parents, top)
				}
				continue
			}
			if !slices.Contains(tests, top) {
				t.Errorf("%s절: %s가 검증 명령의 패키지 %s에 없다", heading, top, command[1])
				continue
			}
			if !run.MatchString(top) {
				t.Errorf("%s절: 검증 명령의 -run %q에 %s가 걸리지 않는다", heading, command[2], name)
			}
			if sub {
				subtests = append(subtests, name)
				parents = append(parents, top)
			}
		}
	}
	// 하위 테스트 이름은 실행해야 알 수 있다. 표에 하위 테스트를 적은 테스트만 실행한다.
	slices.Sort(parents)
	passed := passedTests(t, "^("+strings.Join(slices.Compact(parents), "|")+")$", pkgs)
	for _, name := range subtests {
		// `<경우>`처럼 적은 이름은 하위 테스트가 하나라도 있으면 된다.
		prefix, _, placeholder := strings.Cut(name, "<")
		found := slices.Contains(passed, name)
		if placeholder {
			found = slices.ContainsFunc(passed, func(p string) bool { return strings.HasPrefix(p, prefix) })
		}
		if !found {
			t.Errorf("표의 하위 테스트 %s가 없다", name)
		}
	}
	for _, name := range unmergedTests {
		if slices.Contains(passed, name) {
			t.Errorf("%s가 코드에 있다. unmergedTests에서 지운다", name)
		}
	}
}

func TestPlanOmitsEmptyWithheld(t *testing.T) {
	r := newPlanCase().run(t).expect(t, actionFindings, reasonOK, true)
	data, err := os.ReadFile(filepath.Join(r.out, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	if v, ok := keys["withheld"]; ok {
		t.Errorf("뺀 지적이 없는데 plan.json에 withheld가 있다: %s", v)
	}
	const rule = "- `plan.json`의 `withheld`는 규칙으로 뺀 지적이 없으면 키째 생략함(`omitempty`)\n"
	if !strings.Contains(designSection(t, "구현 순서와 함께 쓰는 것"), rule) {
		t.Errorf("%s에 withheld 생략 규칙이 없다", rulesDesign)
	}
}

func TestPlanOmitsEmptyGrades(t *testing.T) {
	r := gradedCase(verify.RefutedByTest, "", 0.8).run(t).expect(t, actionRefutedOnly, reasonRefuted, true)
	data, err := os.ReadFile(filepath.Join(r.out, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	if v, ok := keys["grades"]; ok {
		t.Errorf("표시한 지적이 없는데 plan.json에 grades가 있다: %s", v)
	}
	const rule = "- `plan.json`의 `grades`는 표시한 지적이 없으면 키째 생략함(`omitempty`)\n"
	if !strings.Contains(designSection(t, "구현 순서와 함께 쓰는 것"), rule) {
		t.Errorf("%s에 grades 생략 규칙이 없다", rulesDesign)
	}
}
