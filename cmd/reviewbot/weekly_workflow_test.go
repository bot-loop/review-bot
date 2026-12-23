package main

import (
	"encoding/base64"
	"maps"
	"os"
	stdexec "os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const weeklyWorkflow = "../../.github/workflows/weekly.yml"

const (
	ruleWeeklyCommand = "command"
	ruleWeeklyIf      = "condition"
)

const weeklyProposeScript = `week=${WEEK:-$(date -u -d '21 days ago' +%G-W%V)}
"$RUNNER_TEMP/bin/reviewbot" propose --week "$week" \
  --records records --labels labels --rejected docs/proposals/rejected.yaml \
  --eval docs/eval --rules rules --out "$RUNNER_TEMP/proposal"
cat "$RUNNER_TEMP/proposal/summary.md" >> "$GITHUB_STEP_SUMMARY"
action=$(jq -er .action "$RUNNER_TEMP/proposal/proposal.json")
echo "action=$action" >> "$GITHUB_OUTPUT"
echo "week=$week" >> "$GITHUB_OUTPUT"
`

// 이 job이 실행해도 되는 스크립트 전부다. PR, artifact, 다른 저장소를 읽는 명령은 여기에 없다.
var weeklyScripts = []string{
	`go build -trimpath -o "$RUNNER_TEMP/bin/reviewbot" ./cmd/reviewbot`,
	weeklyProposeScript,
	`bash scripts/open-proposal.sh "$REPO" "$WEEK" "$RUNNER_TEMP/proposal/proposal.md"`,
}

// checkWeeklyWorkflow는 어긴 규칙의 이름을 돌려준다.
func checkWeeklyWorkflow(src []byte) []string {
	var bad []string
	fail := func(rule string) {
		if !slices.Contains(bad, rule) {
			bad = append(bad, rule)
		}
	}
	wf, err := parseYAML(src)
	if err != nil {
		return []string{ruleYAML}
	}
	if on := asMap(wf["on"]); !slices.Equal(slices.Sorted(maps.Keys(on)), []string{"schedule", "workflow_dispatch"}) {
		fail(ruleTrigger)
	}
	if top, ok := wf["permissions"].(map[string]any); !ok || len(top) != 0 {
		fail(rulePermissions)
	}
	jobs := asMap(wf["jobs"])
	if len(jobs) != 1 || jobs["propose"] == nil {
		fail(ruleJobs)
	}
	scan(wf, nil, func(at []string, s string) {
		if secretsRe.MatchString(s) || s == "secrets" {
			fail(ruleSecrets)
		}
		if tokenRe.MatchString(s) && !slices.Equal(at, []string{"jobs", "propose", "steps", "개선 PR 열기", "env", "GH_TOKEN"}) {
			fail(ruleToken)
		}
		if s == "continue-on-error" {
			fail(ruleForbidden)
		}
	})
	for _, j := range jobs {
		job := asMap(j)
		if !reflect.DeepEqual(job["permissions"], map[string]any{"contents": "write", "pull-requests": "write"}) {
			fail(rulePermissions)
		}
		if _, ok := job["uses"]; ok {
			fail(ruleUses)
		}
		steps, _ := job["steps"].([]any)
		for _, s := range steps {
			step := asMap(s)
			with := asMap(step["with"])
			if run, ok := step["run"].(string); ok {
				if !slices.Contains(weeklyScripts, strings.TrimSuffix(run, "\n")) && !slices.Contains(weeklyScripts, run) {
					fail(ruleWeeklyCommand)
				}
				if strings.Contains(run, "open-proposal.sh") && step["if"] != "steps.propose.outputs.action == 'open'" {
					fail(ruleWeeklyIf)
				}
				continue
			}
			uses, _ := step["uses"].(string)
			if !pinnedRe.MatchString(uses) {
				fail(ruleUses)
			}
			switch action, _, _ := strings.Cut(uses, "@"); action {
			case "actions/checkout":
				if with["persist-credentials"] != false || with["ref"] != "main" || with["repository"] != nil {
					fail(ruleCheckout)
				}
			case "actions/setup-go":
				if with["cache"] != false {
					fail(ruleCache)
				}
			default:
				fail(ruleUses)
			}
		}
	}
	return bad
}

func TestWeeklyWorkflow(t *testing.T) {
	if bad := checkWeeklyWorkflow([]byte(readSource(t, weeklyWorkflow))); bad != nil {
		t.Errorf("어긴 규칙: %v", bad)
	}
}

func TestWeeklyWorkflowCatchesMutations(t *testing.T) {
	src := readSource(t, weeklyWorkflow)
	const build = "      - name: reviewbot 빌드\n"
	for name, c := range map[string]struct{ old, new, rule string }{
		"permission_added": {"      contents: write\n", "      contents: write\n      actions: read\n", rulePermissions},
		"top_permission":   {"permissions: {}", "permissions: write-all", rulePermissions},
		"secret":           {"          WEEK: ${{ inputs.week }}\n", "          WEEK: ${{ secrets.KEY }}\n", ruleSecrets},
		"pull_request":     {"on:\n", "on:\n  pull_request:\n", ruleTrigger},
		"unpinned_action":  {"actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5", "actions/setup-go@v7", ruleUses},
		"other_action":     {build, "      - uses: actions/download-artifact@d8cbb8045d7f43706b9177cceb36c1f91a6644d5\n" + build, ruleUses},
		"token_elsewhere":  {"          WEEK: ${{ inputs.week }}\n", "          WEEK: ${{ github.token }}\n", ruleToken},
		"collect":          {`reviewbot" propose --week`, `reviewbot" collect --week`, ruleWeeklyCommand},
		"fetch_script":     {build, "      - run: bash scripts/fetch-week.sh o/r main a b c\n" + build, ruleWeeklyCommand},
		"other_ref":        {"ref: main", "ref: ${{ github.head_ref }}", ruleCheckout},
		"credentials":      {"persist-credentials: false", "persist-credentials: true", ruleCheckout},
		"cache":            {"cache: false", "cache: true", ruleCache},
		"always_open":      {"        if: steps.propose.outputs.action == 'open'\n", "", ruleWeeklyIf},
		"ignore_error":     {build, build + "        continue-on-error: true\n", ruleForbidden},
		"second_job":       {"jobs:\n", "jobs:\n  other:\n    runs-on: ubuntu-latest\n", ruleJobs},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(src, c.old) {
				t.Fatalf("워크플로에 %q가 없다", c.old)
			}
			if bad := checkWeeklyWorkflow([]byte(strings.Replace(src, c.old, c.new, 1))); !slices.Contains(bad, c.rule) {
				t.Errorf("%s를 못 잡았다: %v", c.rule, bad)
			}
		})
	}
}

// fakeGH는 요청을 적고 정해 둔 답을 내는 gh다. pr list의 --jq는 실제 jq에 넘긴다.
const fakeGH = `#!/usr/bin/env bash
echo "$*" >> "$GH_LOG"
case "$1 $2" in
"pr list")
  while [ $# -gt 1 ] && [ "$1" != --jq ]; do shift; done
  printf '%s' "$GH_PRS" | jq -r "$2" ;;
"pr create") [ -z "$GH_FAIL_CREATE" ] || exit 1 ;;
"api repos/o/r/git/ref/heads/main") echo abc123 ;;
"api repos/o/r/contents/docs/proposals?ref=abc123")
  [ -z "$GH_FAIL_LIST" ] || exit 1
  [ "$3" = --jq ] && printf '%s' "${GH_PROPOSALS:-[]}" | jq -r "$4" ;;
esac
`

// openProposal은 가짜 gh로 open-proposal.sh를 실행하고 요청 목록을 돌려준다.
func openProposal(t *testing.T, env ...string) (requests []string, body string, err error) {
	t.Helper()
	bin := t.TempDir()
	writeFile(t, bin, "gh", fakeGH)
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(bin, "log")
	body = writeFile(t, bin, "proposal.md", "# 개선안\n")
	cmd := stdexec.Command("bash", "../../scripts/open-proposal.sh", "o/r", "2026-W50", body)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GH_LOG="+log)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	return strings.Split(strings.TrimSpace(readSource(t, log)), "\n"), body, err
}

func matching(requests []string, part string) []string {
	var out []string
	for _, r := range requests {
		if strings.Contains(r, part) {
			out = append(out, r)
		}
	}
	return out
}

// 다른 접두어의 PR은 열려 있어도 새 개선 PR을 막지 않는다.
const otherPRs = `GH_PRS=[{"number":3,"headRefName":"feat/x"}]`

func TestOpenProposalWritesOnlyProposalFile(t *testing.T) {
	// 다른 주의 문서나 이름이 비슷한 파일은 막지 않는다.
	requests, body, err := openProposal(t, otherPRs,
		`GH_PROPOSALS=[{"name":"README.md"},{"name":"2026-W48.md"},{"name":"old-2026-W50.md"},{"name":"2026-W50_md"}]`)
	if err != nil {
		t.Fatal(err)
	}
	// 첫 요청은 main의 문서 목록 읽기이고 쓰기는 하나뿐이다.
	files := matching(requests, "contents/")
	if len(files) != 2 || files[0] != "api repos/o/r/contents/docs/proposals?ref=abc123 --jq .[].name" ||
		!strings.HasPrefix(files[1], "api --method PUT repos/o/r/contents/docs/proposals/2026-W50.md ") ||
		!strings.Contains(files[1], "branch=reviewbot/proposal-2026-W50") {
		t.Errorf("파일 요청 = %q", files)
	}
	if got := readSource(t, body+".b64"); got != base64.StdEncoding.EncodeToString([]byte("# 개선안\n")) {
		t.Errorf("내용 = %q", got)
	}
	if len(matching(requests, "pr create -R o/r --base main --head reviewbot/proposal-2026-W50")) != 1 ||
		len(matching(requests, "DELETE")) != 0 {
		t.Errorf("요청 = %q", requests)
	}
}

func TestOpenProposalSkipsWhenOpen(t *testing.T) {
	requests, _, err := openProposal(t, `GH_PRS=[{"number":5,"headRefName":"reviewbot/proposal-2026-W48"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 {
		t.Errorf("열린 PR이 있는데 요청이 더 있다: %q", requests)
	}
}

// 그 주의 제안 문서가 main에 있으면 덮어쓰지 않고 브랜치도 만들지 않는다.
func TestOpenProposalSkipsWhenDocumentExists(t *testing.T) {
	requests, _, err := openProposal(t, otherPRs, `GH_PROPOSALS=[{"name":"README.md"},{"name":"2026-W50.md"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Concat(matching(requests, "--method"), matching(requests, "pr create")); len(got) != 0 {
		t.Errorf("쓰기 요청 = %q", got)
	}
}

// 문서 목록을 읽지 못하면 없는 것으로 보지 않고 실패한다.
func TestOpenProposalFailsWhenListFails(t *testing.T) {
	requests, _, err := openProposal(t, otherPRs, "GH_FAIL_LIST=1")
	if err == nil {
		t.Error("목록을 읽지 못했는데 종료 코드가 0이다")
	}
	if got := slices.Concat(matching(requests, "--method"), matching(requests, "pr create")); len(got) != 0 {
		t.Errorf("쓰기 요청 = %q", got)
	}
}

func TestOpenProposalCleansUp(t *testing.T) {
	requests, _, err := openProposal(t, "GH_PRS=[]", "GH_FAIL_CREATE=1")
	if err == nil {
		t.Error("PR 생성이 실패했는데 종료 코드가 0이다")
	}
	if len(matching(requests, "api --method DELETE repos/o/r/git/refs/heads/reviewbot/proposal-2026-W50")) != 1 {
		t.Errorf("브랜치를 지우지 않았다: %q", requests)
	}
}
