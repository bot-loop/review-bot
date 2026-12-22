package main

import (
	"testing"

	"go.yaml.in/yaml/v4"
)

const ciWorkflow = "../../.github/workflows/ci.yml"

// git diff가 실패해도 바뀐 것으로 본다.
const labelCheckScript = `changed_by=
if [ "$GITHUB_EVENT_NAME" = pull_request ] && ! git diff --quiet HEAD^1 HEAD -- labels; then
  changed_by=${AUTHOR_TYPE:-unknown}
fi
go run ./cmd/reviewbot labels --labels labels --records records --changed-by "$changed_by"
`

func TestCIChecksLabels(t *testing.T) {
	var wf struct {
		Jobs map[string]struct {
			If    string `yaml:"if"`
			Steps []struct {
				Name            string            `yaml:"name"`
				Uses            string            `yaml:"uses"`
				If              string            `yaml:"if"`
				ContinueOnError bool              `yaml:"continue-on-error"`
				With            map[string]any    `yaml:"with"`
				Env             map[string]string `yaml:"env"`
				Run             string            `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Load([]byte(readSource(t, ciWorkflow)), &wf); err != nil {
		t.Fatal(err)
	}
	job := wf.Jobs["check"]
	if job.If != "" || len(job.Steps) == 0 {
		t.Fatalf("check job = %+v", job)
	}
	// HEAD^1(머지 커밋의 base)을 보려면 깊이 2가 필요하다.
	if first := job.Steps[0]; first.Uses != "actions/checkout@v4" || first.With["fetch-depth"] != 2 {
		t.Errorf("checkout = %+v", first)
	}
	found := false
	for _, step := range job.Steps {
		if step.Name != "라벨 파일 검사" {
			continue
		}
		found = true
		if step.Run != labelCheckScript {
			t.Errorf("run = %q", step.Run)
		}
		if step.Env["AUTHOR_TYPE"] != "${{ github.event.pull_request.user.type }}" {
			t.Errorf("env = %v", step.Env)
		}
		if step.If != "" || step.ContinueOnError {
			t.Errorf("검사를 건너뛰거나 실패를 무시한다: %+v", step)
		}
	}
	if !found {
		t.Error("라벨 파일 검사 단계가 없다")
	}
}
