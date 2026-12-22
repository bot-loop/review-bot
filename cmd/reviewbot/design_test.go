package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const rulesDesign = "../../docs/design/v0.1-rules.md"

// designSection은 설계 문서에서 heading으로 시작하는 2단계 절의 본문을 꺼낸다.
func designSection(t *testing.T, heading string) string {
	t.Helper()
	_, rest, ok := strings.Cut(readSource(t, rulesDesign), "\n## "+heading)
	if !ok {
		t.Fatalf("%s에 %q 절이 없다", rulesDesign, heading)
	}
	body, _, _ := strings.Cut(rest, "\n## ")
	return body
}

// 안전장치 표가 가리키는 테스트는 같은 절의 검증 명령으로 모두 실행돼야 한다.
func TestDesignVerifyCommandRunsTableTests(t *testing.T) {
	section := designSection(t, "#2 ")
	command := regexp.MustCompile(`(?m)^go test .* -run '([^']+)' -v$`).FindStringSubmatch(section)
	if command == nil {
		t.Fatal("#2 절에 -run 검증 명령이 없다")
	}
	run := regexp.MustCompile(command[1])
	var names []string
	for line := range strings.Lines(section) {
		if strings.HasPrefix(line, "|") {
			for _, m := range regexp.MustCompile("`(Test[A-Za-z0-9_]*)").FindAllStringSubmatch(line, -1) {
				names = append(names, m[1])
			}
		}
	}
	if len(names) == 0 {
		t.Fatal("#2 절의 표에 테스트 이름이 없다")
	}
	for _, name := range names {
		if !run.MatchString(name) {
			t.Errorf("검증 명령의 -run %q에 %s가 걸리지 않는다", command[1], name)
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
