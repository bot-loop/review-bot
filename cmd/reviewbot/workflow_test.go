package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

const (
	reviewWorkflow = "../../.github/workflows/review.yml"
	callerExample  = "../../examples/caller.yml"
)

// 검사 규칙 이름. checkReviewWorkflow가 어긴 것의 이름을 돌려준다.
const (
	ruleYAML        = "yaml"
	ruleTrigger     = "trigger"
	ruleJobs        = "jobs"
	rulePermissions = "permissions"
	ruleSecrets     = "secrets"
	ruleToken       = "github_token"
	ruleUses        = "uses_sha"
	ruleCheckout    = "checkout"
	ruleCache       = "cache"
	ruleDownload    = "download_artifact"
	ruleRun         = "run_expression"
	ruleForbidden   = "forbidden_string"
	ruleRulesSource = "rules_source"
	ruleRecord      = "record_always"
	ruleRecordOrder = "record_order"
	rulePrompt      = "prompt_source"
	rulePostGate    = "post_only_when_planned"
	ruleRerunGate   = "model_steps_gated"
)

var (
	pinnedRe  = regexp.MustCompile(`@[0-9a-f]{40}$`)
	secretsRe = regexp.MustCompile(`(?i)\bsecrets\s*[.\[)]`)
	// run 안의 --rules 값. 줄 잇기(\)와 = 꼴도 읽는다.
	rulesArgRe = regexp.MustCompile(`(?:^|\s)--?rules(?:=|(?:\s|\\\n)+)(\S*)`)
	// run 안의 --prompt 값.
	promptArgRe = regexp.MustCompile(`(?:^|\s)--?prompt(?:=|(?:\s|\\\n)+)(\S*)`)
	// run 안에서 부르는 모델 하위 명령.
	commandRe = regexp.MustCompile(`reviewbot"? (analyze|verify)\b`)
	tokenRe   = regexp.MustCompile(`(?i)\bgithub\s*(\.\s*token\b|\[\s*'token')|toJSON\(\s*github\s*\)`)

	jobPermissions = map[string]any{
		"test":    map[string]any{"contents": "read"},
		"analyze": map[string]any{"actions": "read", "contents": "read"},
		"publish": map[string]any{"pull-requests": "write"},
	}
	// 비밀값이 나타날 수 있는 단계의 env와 그 단계가 받는 비밀값 하나.
	secretSteps = map[string]string{"analyze/지적 생성": "model_api_key", "analyze/지적 검증": "verifier_api_key"}
	// 모델 단계를 여는 조건. 재리뷰 판정이 막으면 입력 준비부터 업로드까지 건너뛴다.
	gatedIf = "steps.gate.outputs.run == 'true'"
	// 판정 뒤에만 도는 reviewbot 하위 명령.
	gatedRe = regexp.MustCompile(`reviewbot"? (context|analyze|verify)\b`)
	// 토큰이 나타날 수 있는 단계의 env.
	tokenSteps = []string{"analyze/리뷰 이력 읽기", "publish/PR 상태 읽기", "publish/리뷰 게시"}
	// 모델을 부르는 하위 명령이 읽는 프롬프트.
	promptFiles = map[string]string{"analyze": "tool/prompts/finder.md", "verify": "tool/prompts/verifier.md"}
)

// parseYAML은 중복 키와 앵커·별칭을 거부한다. 검사와 실제 해석이 갈리는 길을 없애려는 것이다.
func parseYAML(src []byte) (map[string]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("문서가 하나가 아니다")
	}
	var walk func(*yaml.Node) error
	walk = func(n *yaml.Node) error {
		if n.Kind == yaml.AliasNode || n.Anchor != "" {
			return errors.New("앵커나 별칭이 있다")
		}
		if n.Kind == yaml.MappingNode {
			seen := map[string]bool{}
			for i := 0; i < len(n.Content); i += 2 {
				if k := n.Content[i].Value; seen[k] {
					return fmt.Errorf("중복 키 %q", k)
				} else {
					seen[k] = true
				}
			}
		}
		for _, c := range n.Content {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(&doc); err != nil {
		return nil, err
	}
	var out map[string]any
	err := doc.Decode(&out)
	return out, err
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// scan은 v 안의 모든 문자열(키 포함)을 위치와 함께 방문한다.
func scan(v any, at []string, visit func(at []string, s string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			visit(at, k)
			scan(child, append(slices.Clone(at), k), visit)
		}
	case []any:
		for _, child := range x {
			// 단계는 번호 대신 이름으로 위치를 적는다.
			name, _ := asMap(child)["name"].(string)
			scan(child, append(slices.Clone(at), name), visit)
		}
	case string:
		visit(at, x)
	}
}

func checkReviewWorkflow(src []byte) []string {
	var bad []string
	fail := func(rule string) {
		if !slices.Contains(bad, rule) {
			bad = append(bad, rule)
		}
	}
	for _, s := range []string{"pull_request_target", "workflow_run", "continue-on-error"} {
		if bytes.Contains(src, []byte(s)) {
			fail(ruleForbidden)
		}
	}
	wf, err := parseYAML(src)
	if err != nil {
		return append(bad, ruleYAML)
	}

	if on := asMap(wf["on"]); len(on) != 1 || on["workflow_call"] == nil {
		fail(ruleTrigger)
	}
	if top, ok := wf["permissions"].(map[string]any); !ok || len(top) != 0 {
		fail(rulePermissions)
	}
	jobs := asMap(wf["jobs"])
	if len(jobs) != len(jobPermissions) {
		fail(ruleJobs)
	}
	for name := range jobPermissions {
		if jobs[name] == nil {
			fail(ruleJobs)
		}
	}

	// on 아래의 비밀값 선언은 참조가 아니다.
	for key, v := range wf {
		if key == "on" {
			continue
		}
		scan(v, []string{key}, func(at []string, s string) {
			// jobs/<job>/steps/<단계 이름>/env/<변수>
			step := ""
			if len(at) == 6 && at[0] == "jobs" && at[2] == "steps" && at[4] == "env" {
				step = at[1] + "/" + at[3]
			}
			if secretsRe.MatchString(s) && (secretSteps[step] == "" || s != "${{ secrets."+secretSteps[step]+" }}") {
				fail(ruleSecrets)
			}
			if tokenRe.MatchString(s) && !slices.Contains(tokenSteps, step) {
				fail(ruleToken)
			}
		})
	}

	for name, j := range jobs {
		job := asMap(j)
		if !reflect.DeepEqual(job["permissions"], jobPermissions[name]) {
			fail(rulePermissions)
		}
		if _, ok := job["secrets"]; ok {
			fail(ruleSecrets)
		}
		if uses, ok := job["uses"].(string); ok && !pinnedRe.MatchString(uses) {
			fail(ruleUses)
		}
		steps, _ := job["steps"].([]any)
		if name == "analyze" {
			checkRecordSteps(steps, fail)
			checkGatedSteps(steps, fail)
		}
		for _, s := range steps {
			checkStep(name, asMap(s), fail)
		}
	}
	return bad
}

// checkRecordSteps는 모델 호출이 실패해도 기록하고, 기록한 뒤에만 분석 결과를 올리는지 본다.
func checkRecordSteps(steps []any, fail func(string)) {
	record, upload := -1, -1
	for i, s := range steps {
		switch step := asMap(s); step["id"] {
		case "record":
			record = i
			if step["if"] != "${{ !cancelled() && steps.finder.outcome != 'skipped' }}" {
				fail(ruleRecord)
			}
		case "upload":
			if upload < 0 {
				upload = i
			}
			// 상태 함수가 없는 조건에는 success()가 붙어, 앞 단계가 실패하면 올리지 않는다.
			if step["if"] != gatedIf {
				fail(ruleRecordOrder)
			}
		}
	}
	if record < 0 {
		fail(ruleRecord)
	}
	if upload < record {
		fail(ruleRecordOrder)
	}
}

// checkGatedSteps는 판정 단계가 조건 없이 먼저 돌고, 모델 입력·호출·업로드가 그 결과에 걸리는지 본다.
func checkGatedSteps(steps []any, fail func(string)) {
	decided := false
	for _, s := range steps {
		step := asMap(s)
		run, _ := step["run"].(string)
		if step["id"] == "gate" {
			_, conditional := step["if"]
			decided = !conditional && strings.Contains(run, `reviewbot" gate`)
			continue
		}
		if (gatedRe.MatchString(run) || step["id"] == "upload") && (!decided || step["if"] != gatedIf) {
			fail(ruleRerunGate)
		}
	}
	if !decided {
		fail(ruleRerunGate)
	}
}

func checkStep(job string, step map[string]any, fail func(string)) {
	if run, ok := step["run"].(string); ok {
		// PR에 쓰는 단계는 plan이 게시하라고 한 때만 돈다.
		if strings.Contains(run, "--method POST") && step["if"] != "steps.plan.outputs.post == 'true'" {
			fail(rulePostGate)
		}
		if strings.Contains(run, "${{") {
			fail(ruleRun)
		}
		// 규칙은 도구 커밋에서만 읽는다. 호출 저장소의 rules/는 PR이 바꿀 수 있다.
		var want string
		if c := commandRe.FindStringSubmatch(run); c != nil {
			want = promptFiles[c[1]]
		}
		for _, m := range promptArgRe.FindAllStringSubmatch(run, -1) {
			if m[1] != want {
				fail(rulePrompt)
			}
		}
		for _, m := range rulesArgRe.FindAllStringSubmatch(run, -1) {
			if m[1] != "tool/rules" {
				fail(ruleRulesSource)
			}
		}
	}
	uses, ok := step["uses"].(string)
	if !ok {
		return
	}
	if !pinnedRe.MatchString(uses) {
		fail(ruleUses)
	}
	action, _, _ := strings.Cut(strings.ToLower(uses), "@")
	with := asMap(step["with"])
	switch {
	case action == "actions/checkout":
		if with["persist-credentials"] != false {
			fail(ruleCheckout)
		}
		if job != "test" && with["ref"] != "${{ job.workflow_sha }}" &&
			with["ref"] != "${{ github.event.pull_request.base.sha }}" {
			fail(ruleCheckout)
		}
	case action == "actions/setup-go":
		if with["cache"] != false {
			fail(ruleCache)
		}
	case action == "actions/cache" || strings.HasPrefix(action, "actions/cache/"):
		fail(ruleCache)
	case action == "actions/download-artifact":
		_, name := with["name"]
		_, pattern := with["pattern"]
		if with["artifact-ids"] == nil || with["skip-decompress"] != true || with["digest-mismatch"] != "error" ||
			name || pattern {
			fail(ruleDownload)
		}
	}
}

func readSource(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertRules(t *testing.T, rules ...string) {
	t.Helper()
	bad := checkReviewWorkflow([]byte(readSource(t, reviewWorkflow)))
	for _, rule := range append(rules, ruleYAML) {
		if slices.Contains(bad, rule) {
			t.Errorf("review.yml이 %s 규칙을 어김 (전체: %v)", rule, bad)
		}
	}
}

func TestReviewWorkflowPermissions(t *testing.T) { assertRules(t, rulePermissions, ruleJobs) }
func TestReviewWorkflowSecretScope(t *testing.T) { assertRules(t, ruleSecrets, ruleToken) }
func TestReviewWorkflowCheckoutRefs(t *testing.T) {
	assertRules(t, ruleCheckout)
}
func TestReviewWorkflowNoCache(t *testing.T) { assertRules(t, ruleCache) }

func TestReviewWorkflowRulesSource(t *testing.T) {
	assertRules(t, ruleRulesSource)
	if !strings.Contains(readSource(t, reviewWorkflow), "--rules tool/rules") {
		t.Error("review.yml이 --rules tool/rules를 넘기지 않는다")
	}
}

func TestReviewWorkflowRecordsFailure(t *testing.T) { assertRules(t, ruleRecord) }

func TestReviewWorkflowRecordBeforeUpload(t *testing.T) { assertRules(t, ruleRecordOrder) }

func TestReviewWorkflowPromptSource(t *testing.T) {
	assertRules(t, rulePrompt)
	for _, prompt := range promptFiles {
		if !strings.Contains(readSource(t, reviewWorkflow), "--prompt "+prompt) {
			t.Errorf("review.yml이 --prompt %s를 넘기지 않는다", prompt)
		}
	}
}

func TestReviewWorkflowPostsOnlyWhenPlanned(t *testing.T) {
	assertRules(t, rulePostGate)
	if !strings.Contains(readSource(t, reviewWorkflow), "--method POST") {
		t.Error("게시 단계를 찾지 못했다")
	}
}

// 작성자용 표시는 실행 요약으로만 나간다.
func TestReviewWorkflowShowsAuthorSummary(t *testing.T) {
	if !strings.Contains(readSource(t, reviewWorkflow), `cat "$RUNNER_TEMP/plan/author.md" >> "$GITHUB_STEP_SUMMARY"`) {
		t.Error("review.yml이 author.md를 실행 요약에 붙이지 않는다")
	}
}

func TestReviewWorkflowModelStepsGated(t *testing.T) { assertRules(t, ruleRerunGate) }

func TestReviewWorkflowClean(t *testing.T) {
	if bad := checkReviewWorkflow([]byte(readSource(t, reviewWorkflow))); len(bad) != 0 {
		t.Errorf("review.yml 위반: %v", bad)
	}
}

// 실제 파일을 한 군데씩 바꿨을 때 검사가 잡는지 본다.
func TestWorkflowCheckCatchesMutations(t *testing.T) {
	src := readSource(t, reviewWorkflow)
	const (
		analyzePerm = "    permissions:\n      actions: read\n      contents: read\n    outputs:\n      artifact_id: ${{ steps.upload.outputs.artifact-id }}\n      artifact_digest:"
		analyzeHead = "  analyze:\n    needs: test\n"
		baseRef     = "ref: ${{ github.event.pull_request.base.sha }}"
		keyEnv      = "          MODEL_API_KEY: ${{ secrets.model_api_key }}\n"
	)
	perm := func(block string) string {
		return strings.Replace(analyzePerm, "    permissions:\n      actions: read\n      contents: read\n", block, 1)
	}
	cases := []struct{ name, old, new, rule string }{
		{"analyze_write", analyzePerm, perm("    permissions:\n      contents: read\n      pull-requests: write\n"), rulePermissions},
		{"analyze_contents_write", analyzePerm, perm("    permissions:\n      contents: write\n"), rulePermissions},
		{"analyze_no_permissions", analyzePerm, perm(""), rulePermissions},
		{"write_all", analyzePerm, perm("    permissions: write-all\n"), rulePermissions},
		{"read_all", analyzePerm, perm("    permissions: read-all\n"), rulePermissions},
		{"top_permissions", "permissions: {}\n", "", rulePermissions},
		{"extra_job", "jobs:\n", "jobs:\n  extra:\n    runs-on: x\n    permissions:\n      contents: write\n", ruleJobs},
		{"extra_trigger", "on:\n", "on:\n  push:\n", ruleTrigger},
		{"secret_in_test", "          TEST_COMMAND:", "          K: ${{ secrets.model_api_key }}\n          TEST_COMMAND:", ruleSecrets},
		{"secret_index", "          TEST_COMMAND:", "          K: ${{ secrets['model_api_key'] }}\n          TEST_COMMAND:", ruleSecrets},
		{"secret_all", "          TEST_COMMAND:", "          K: ${{ toJSON(secrets) }}\n          TEST_COMMAND:", ruleSecrets},
		{"secret_job_env", analyzeHead, analyzeHead + "    env:\n      K: ${{ secrets.model_api_key }}\n", ruleSecrets},
		{"secret_other_step", "          DATA_SCOPE:", "          K: ${{ Secrets.model_api_key }}\n          DATA_SCOPE:", ruleSecrets},
		{"secret_in_run", "          mkdir -p \"$RUNNER_TEMP/analysis\"", "          echo ${{ secrets.model_api_key }}", ruleSecrets},
		{"secrets_inherit", analyzeHead, analyzeHead + "    secrets: inherit\n", ruleSecrets},
		{"token_in_analyze", keyEnv, keyEnv + "          T: ${{ github.token }}\n", ruleToken},
		{"unpinned", "actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5", "actions/setup-go@v7", ruleUses},
		{"base_ref_head", baseRef, "ref: ${{ github.event.pull_request.head.sha }}", ruleCheckout},
		{"base_ref_default", "          " + baseRef + "\n", "", ruleCheckout},
		{"persist_credentials", "persist-credentials: false", "persist-credentials: true", ruleCheckout},
		{"cache_on", "cache: false", "cache: true", ruleCache},
		{"cache_default", "          cache: false\n", "", ruleCache},
		{"cache_action", "      - name: reviewbot 빌드\n", "      - uses: actions/cache@0000000000000000000000000000000000000000\n      - name: reviewbot 빌드\n", ruleCache},
		{"download_by_name", "artifact-ids: ${{ needs.test.outputs.artifact_id }}", "name: x", ruleDownload},
		{"download_decompress", "skip-decompress: true", "skip-decompress: false", ruleDownload},
		{"download_digest", "digest-mismatch: error", "digest-mismatch: warn", ruleDownload},
		{"run_expression", "bash tool/scripts/fetch-pr.sh \"$REPO\"", "bash tool/scripts/fetch-pr.sh \"${{ github.head_ref }}\"", ruleRun},
		{"pull_request_target", "github.event_name != 'pull_request' ||", "github.event_name != 'pull_request_target' ||", ruleForbidden},
		{"continue_on_error", "      - name: PR 테스트 실행\n", "      - name: PR 테스트 실행\n        continue-on-error: true\n", ruleForbidden},
		{"rules_from_base", "--rules tool/rules", "--rules base/rules", ruleRulesSource},
		{"rules_equals", "--rules tool/rules", "--rules=base/rules", ruleRulesSource},
		{"rules_next_line", "--rules tool/rules", "--rules \\\n              rules", ruleRulesSource},
		{"record_success_only", "if: ${{ !cancelled() && steps.finder.outcome != 'skipped' }}", "if: ${{ success() }}", ruleRecord},
		{"record_missing", "      - id: record\n", "      - id: other\n", ruleRecord},
		{"upload_before_record", "      - id: finder\n", "      - id: upload\n      - id: finder\n", ruleRecordOrder},
		{"prompt_from_base", "--prompt tool/prompts/finder.md", "--prompt base/prompts/finder.md", rulePrompt},
		{"verifier_key_in_finder", keyEnv, "          MODEL_API_KEY: ${{ secrets.verifier_api_key }}\n", ruleSecrets},
		{"finder_key_in_verifier", "${{ secrets.verifier_api_key }}", "${{ secrets.model_api_key }}", ruleSecrets},
		{"verifier_prompt_from_base", "--prompt tool/prompts/verifier.md", "--prompt base/prompts/verifier.md", rulePrompt},
		{"verifier_reads_finder_prompt", "--prompt tool/prompts/verifier.md", "--prompt tool/prompts/finder.md", rulePrompt},
		{"post_always", "        if: steps.plan.outputs.post == 'true'\n", "", rulePostGate},
		{"post_on_result", "        if: steps.plan.outputs.post == 'true'\n", "        if: steps.plan.outputs.result == 'true'\n", rulePostGate},
		{"finder_ungated", "        name: 지적 생성\n        if: steps.gate.outputs.run == 'true'\n", "        name: 지적 생성\n", ruleRerunGate},
		{"verifier_ungated", "        name: 지적 검증\n        if: steps.gate.outputs.run == 'true'\n", "        name: 지적 검증\n", ruleRerunGate},
		{"context_ungated", "      - name: 모델 입력 준비\n        if: steps.gate.outputs.run == 'true'\n", "      - name: 모델 입력 준비\n", ruleRerunGate},
		{"upload_ungated", "      - id: upload\n        if: steps.gate.outputs.run == 'true'\n", "      - id: upload\n", ruleRecordOrder},
		{"upload_always", "      - id: upload\n        if: steps.gate.outputs.run == 'true'\n", "      - id: upload\n        if: always()\n", ruleRecordOrder},
		{"gate_skipped", "      - id: gate\n", "      - id: gate\n        if: false\n", ruleRerunGate},
		{"gate_missing", "      - id: gate\n", "      - id: other\n", ruleRerunGate},
		{"history_token_in_test", "          TEST_COMMAND:", "          GH_TOKEN: ${{ github.token }}\n          TEST_COMMAND:", ruleToken},
		{"duplicate_key", "    needs: test\n", "    needs: test\n    needs: test\n", ruleYAML},
		{"anchor", "    needs: test\n", "    needs: &n test\n", ruleYAML},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mutated := strings.Replace(src, c.old, c.new, 1)
			if mutated == src {
				t.Fatalf("바꿀 곳이 없다: %q", c.old)
			}
			if bad := checkReviewWorkflow([]byte(mutated)); !slices.Contains(bad, c.rule) {
				t.Errorf("%s 위반을 잡지 못함: %v", c.rule, bad)
			}
		})
	}
}

func TestCallerExample(t *testing.T) {
	caller, err := parseYAML([]byte(readSource(t, callerExample)))
	if err != nil {
		t.Fatal(err)
	}
	wf, err := parseYAML([]byte(readSource(t, reviewWorkflow)))
	if err != nil {
		t.Fatal(err)
	}
	if on := asMap(caller["on"]); len(on) != 1 || on["pull_request"] == nil {
		t.Errorf("on = %v", on)
	}
	jobs := asMap(caller["jobs"])
	if len(jobs) != 1 {
		t.Fatalf("jobs = %v", jobs)
	}
	job := asMap(jobs["review"])
	uses, _ := job["uses"].(string)
	if !strings.HasPrefix(uses, "bot-loop/review-bot/.github/workflows/review.yml@") || !pinnedRe.MatchString(uses) {
		t.Errorf("uses = %q", uses)
	}
	want := map[string]any{"actions": "read", "contents": "read", "pull-requests": "write"}
	if !reflect.DeepEqual(job["permissions"], want) {
		t.Errorf("permissions = %v", job["permissions"])
	}
	declared := asMap(asMap(wf["on"])["workflow_call"])
	for section, key := range map[string]string{"with": "inputs", "secrets": "secrets"} {
		passed, ok := job[section].(map[string]any) // "inherit"은 맵이 아니다
		if !ok {
			t.Fatalf("%s = %v", section, job[section])
		}
		for name := range passed {
			if asMap(declared[key])[name] == nil {
				t.Errorf("review.yml에 선언되지 않은 %s: %s", section, name)
			}
		}
	}
	for name, spec := range asMap(declared["inputs"]) {
		if asMap(spec)["required"] == true && asMap(job["with"])[name] == nil {
			t.Errorf("필수 입력 %s가 없다", name)
		}
	}
}
