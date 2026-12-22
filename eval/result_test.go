package eval

import (
	"encoding/json"
	"strings"
	"testing"
)

func sample() Result {
	cost := 0.25
	c := CaseResult{Case: "clean-pr", Draft: true, Origin: "synthetic", Runs: []RunResult{
		Succeeded("A", 1, Match(nil, nil), 0, &cost),
		Succeeded("B", 1, Match(nil, nil), 0, nil),
		Succeeded("A", 2, Match(nil, nil), 0, &cost),
		Failed("B", 2, "timeout", "timeout", nil),
	}}
	c.Compare()
	return Result{
		Version: ResultVersion, Runs: 2, Configs: []Config{{Key: "A", Name: "same"}, {Key: "B", Name: "same"}},
		Cases: []CaseResult{c}, Skipped: []Skipped{{Case: "other", Reason: "draft"}},
	}
}

func TestEvalMarkdownRows(t *testing.T) {
	md := sample().Markdown()
	for _, want := range []string{
		"## 사례 `clean-pr`(synthetic, 초안)",
		"| A same | 1 | 0/0 (표본 없음) | 0 | 0 | 0.25 |",
		"| B same | 1 | 0/0 (표본 없음) | 0 | 0 | 모름 |",
		"| B same | 2 | 실패(timeout) | - | - | 모름 |",
		"탐지 비교: undecidable, 오탐 비교: undecidable",
		"| undecidable | 1 | 1 |",
		"- `other`: draft",
	} {
		if !strings.Contains(md, want+"\n") {
			t.Errorf("%q가 없다:\n%s", want, md)
		}
	}
}

func TestEvalFailedResultJSON(t *testing.T) {
	data, err := json.Marshal(Failed("A", 1, "failure", "call_failed", nil))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"config":"A","run":1,"status":"failure","reason":"call_failed","matches":[],"unmatched":[],` +
		`"detected":null,"duplicates":null,"false_positives":null,"rejected":0,"cost_usd":null}`
	if string(data) != want {
		t.Errorf("json = %s", data)
	}
}
