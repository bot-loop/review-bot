package runrecord

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/model"
)

func valid() Run {
	return Run{
		BotVersion:    "0123abc",
		Trigger:       "human",
		Status:        "success",
		DataScope:     "internal",
		Repository:    "example/repo",
		PRNumber:      7,
		ReviewSHA:     "deadbeef",
		PromptVersion: "p1",
		RuleVersion:   "r1",
		Provider:      "anthropic",
	}
}

// readLines는 파일의 각 줄을 bot-record의 해석기로 다시 읽는다.
func readLines(t *testing.T, path string) []record.Span {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatalf("줄 끝 없음: %q", data)
	}
	var spans []record.Span
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		r, err := record.DecodeRun(strings.NewReader(`{"attrs":` + line + `}`))
		if err != nil {
			t.Fatal(err)
		}
		spans = append(spans, r.Attrs)
	}
	return spans
}

func TestSpanJSONPassesValidate(t *testing.T) {
	s, err := Span(valid())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "out", "spans.jsonl")
	if err := Append(path, s); err != nil {
		t.Fatal(err)
	}
	got := readLines(t, path)
	if len(got) != 1 {
		t.Fatalf("줄 수 = %d", len(got))
	}
	if err := got[0].Validate([]string{"anthropic"}); err != nil {
		t.Fatalf("Validate 실패: %v", err)
	}
	want := record.Span{
		record.BotID:           "review-bot",
		record.BotVersion:      "0123abc",
		record.Trigger:         "human",
		record.TaskKey:         "example/repo#7",
		record.ExecutionStatus: "success",
		record.DataScope:       "internal",
		record.Repository:      "example/repo",
		record.PRNumber:        int64(7),
		record.ReviewSHA:       "deadbeef",
		record.PromptVersion:   "p1",
		record.RuleVersion:     "r1",
		record.ProviderName:    "anthropic",
	}
	if len(got[0]) != len(want) {
		t.Errorf("속성 = %v", got[0])
	}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s = %#v, want %#v", k, got[0][k], v)
		}
	}
}

func TestAppendKeepsEarlierLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spans.jsonl")
	for _, status := range []string{"success", "failure"} {
		r := valid()
		r.Status = status
		s, err := Span(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := Append(path, s); err != nil {
			t.Fatal(err)
		}
	}
	got := readLines(t, path)
	if len(got) != 2 || got[0][record.ExecutionStatus] != "success" || got[1][record.ExecutionStatus] != "failure" {
		t.Errorf("spans = %v", got)
	}
}

func TestSpanRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Run)
		want   string
	}{
		{"버전 없음", func(r *Run) { r.BotVersion = "" }, record.BotVersion},
		{"호출 방식 없음", func(r *Run) { r.Trigger = "" }, record.Trigger},
		{"실행 상태 없음", func(r *Run) { r.Status = "" }, record.ExecutionStatus},
		{"실행 상태 허용 밖", func(r *Run) { r.Status = "ok" }, record.ExecutionStatus},
		{"데이터 범위 없음", func(r *Run) { r.DataScope = "" }, record.DataScope},
		{"저장소 없음", func(r *Run) { r.Repository = "" }, record.Repository},
		{"PR 번호 없음", func(r *Run) { r.PRNumber = 0 }, record.PRNumber},
		{"PR 번호 음수", func(r *Run) { r.PRNumber = -1 }, record.PRNumber},
		{"리뷰 커밋 없음", func(r *Run) { r.ReviewSHA = "" }, record.ReviewSHA},
		{"프롬프트 버전 없음", func(r *Run) { r.PromptVersion = "" }, record.PromptVersion},
		{"규칙 버전 없음", func(r *Run) { r.RuleVersion = "" }, record.RuleVersion},
		{"고객 데이터를 외부 모델로", func(r *Run) { r.DataScope = "customer" }, "고객 데이터를 외부 모델 제공자로"},
		{"목록에 없는 제공자", func(r *Run) { r.DataScope, r.InternalProviders = "customer", []string{"local"} }, "고객 데이터를 외부 모델 제공자로"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := valid()
			c.mutate(&r)
			s, err := Span(r)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q 포함", err, c.want)
			}
			if s != nil {
				t.Errorf("실패했는데 span이 있음: %v", s)
			}
		})
	}
}

func TestSpanAllowsCustomerDataOnInternalProvider(t *testing.T) {
	r := valid()
	r.DataScope, r.InternalProviders = "customer", []string{"anthropic"}
	if _, err := Span(r); err != nil {
		t.Fatal(err)
	}
}

func TestSpanWithoutProvider(t *testing.T) {
	r := valid()
	r.Provider = ""
	s, err := Span(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s[record.ProviderName]; ok {
		t.Errorf("부르지 않은 모델 속성이 있음: %v", s)
	}
}

func TestAppendReportsWriteError(t *testing.T) {
	dir := t.TempDir()
	if err := Append(dir, record.Span{}); err == nil {
		t.Fatal("폴더에 쓰기는 실패해야 한다")
	}
}

func stage(name, status string, start time.Time, cost *float64) model.Run {
	return model.Run{
		Version: 1, Stage: name, Status: status, Provider: "anthropic", RequestModel: name + "-model",
		PromptVersion: name + "-prompt", RuleVersion: "r1", StartedAt: start, EndedAt: start.Add(2 * time.Second),
		Calls: 1, InputTokens: 10, OutputTokens: 3, CostUSD: cost,
	}
}

var stageStart = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func modelBase() Run {
	r := valid()
	r.Status, r.PromptVersion, r.RuleVersion, r.Provider = "", "", "", ""
	return r
}

func TestRecordModelRuns(t *testing.T) {
	cost := 0.25
	got, err := ModelRun(modelBase(), stage("finder", "success", stageStart, &cost),
		stage("verifier", "timeout", stageStart.Add(3*time.Second), &cost))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := Append(path, got); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run, err := record.DecodeRun(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Validate([]string{"anthropic"}); err != nil {
		t.Fatalf("Validate 실패: %v", err)
	}
	for k, want := range map[string]any{
		record.ExecutionStatus: "timeout", record.PromptVersion: "finder-prompt", record.RuleVersion: "r1",
		record.ProviderName: "anthropic", record.InputTokens: int64(20), record.OutputTokens: int64(6),
		record.CostUSD: 0.5, record.LatencyMs: int64(5000),
	} {
		if run.Attrs[k] != want {
			t.Errorf("%s = %#v, want %#v", k, run.Attrs[k], want)
		}
	}
	if _, ok := run.Attrs[record.RequestModel]; ok {
		t.Error("실행 속성에는 모델 이름을 두지 않는다")
	}
	if len(run.Steps) != 2 || run.Steps[0].Name != "finder" || run.Steps[1].Attrs[record.RequestModel] != "verifier-model" ||
		run.Steps[1].Attrs[record.LatencyMs] != int64(2000) {
		t.Errorf("steps = %+v", run.Steps)
	}
}

func TestRecordFinderFailureWins(t *testing.T) {
	got, err := ModelRun(modelBase(), stage("finder", "undecidable", stageStart, nil),
		stage("verifier", "success", stageStart, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got.Attrs[record.ExecutionStatus] != "undecidable" {
		t.Errorf("status = %v", got.Attrs[record.ExecutionStatus])
	}
}

func TestRecordUnknownCostOmitted(t *testing.T) {
	cost := 0.25
	got, err := ModelRun(modelBase(), stage("finder", "success", stageStart, &cost),
		stage("verifier", "success", stageStart, nil))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := got.Attrs[record.CostUSD]; ok {
		t.Errorf("모르는 단계가 있는데 비용이 있음: %v", v)
	}
	if _, ok := got.Steps[1].Attrs[record.CostUSD]; ok || got.Steps[0].Attrs[record.CostUSD] != 0.25 {
		t.Errorf("steps = %+v", got.Steps)
	}
}

func TestRecordUncalledModelHasNoStep(t *testing.T) {
	finder := stage("finder", "failure", stageStart, nil)
	finder.Calls = 0
	r := modelBase()
	r.DataScope = "customer"
	got, err := ModelRun(r, finder)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{record.ProviderName, record.InputTokens, record.OutputTokens, record.CostUSD} {
		if v, ok := got.Attrs[k]; ok {
			t.Errorf("%s = %v", k, v)
		}
	}
	if len(got.Steps) != 0 {
		t.Errorf("steps = %+v", got.Steps)
	}
}

func TestRecordRejectsInvalidRun(t *testing.T) {
	cases := map[string]func(*Run, *model.Run){
		"상태 허용 밖":     func(_ *Run, s *model.Run) { s.Status = "ok" },
		"시작 시각 없음":    func(_ *Run, s *model.Run) { s.StartedAt = time.Time{} },
		"규칙 판 없음":     func(_ *Run, s *model.Run) { s.RuleVersion = "" },
		"고객 데이터를 외부로": func(r *Run, _ *model.Run) { r.DataScope = "customer" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r, s := modelBase(), stage("finder", "success", stageStart, nil)
			mutate(&r, &s)
			if got, err := ModelRun(r, s); err == nil {
				t.Errorf("오류여야 한다: %+v", got)
			}
		})
	}
}

func TestRecordVerdictCounts(t *testing.T) {
	finder, verifier := stage("finder", "success", stageStart, nil), stage("verifier", "success", stageStart, nil)
	verifier.Verdicts = map[string]int{
		"confirmed_by_test": 1, "confirmed_by_source": 2, "refuted_by_test": 3, "unverified": 4,
	}
	got, err := ModelRun(modelBase(), finder, verifier)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]int64{
		record.Verified: 3, record.Unverified: 4, record.Refuted: 3,
		"bot.verified_by_test": 1, "bot.verified_by_source": 2,
	} {
		if got.Attrs[k] != want {
			t.Errorf("%s = %#v, want %d", k, got.Attrs[k], want)
		}
	}
	// 판정을 내지 못한 실행에는 0도 적지 않는다.
	verifier.Verdicts = nil
	got, err = ModelRun(modelBase(), finder, verifier)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{record.Verified, record.Unverified, record.Refuted, "bot.verified_by_test", "bot.verified_by_source"} {
		if v, ok := got.Attrs[k]; ok {
			t.Errorf("%s = %#v", k, v)
		}
	}
}

func TestEvalRunRecord(t *testing.T) {
	cost := 0.5
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	call := model.Run{
		Version: 1, Stage: "finder", Status: "success", Provider: "anthropic", RequestModel: "m", ResponseModel: "m-1",
		PromptVersion: "p1", RuleVersion: "r1", StartedAt: start, EndedAt: start.Add(time.Second),
		Calls: 1, InputTokens: 11, OutputTokens: 7, CostUSD: &cost,
	}
	// PR 번호와 trigger는 호출 쪽 값을 쓰지 않는다.
	base := Run{BotVersion: "0123abc", DataScope: "internal", Repository: "example/repo", ReviewSHA: "deadbeef",
		PRNumber: 7, Trigger: "bot"}
	run, err := EvalRun(base, "nil-response", call)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := Append(path, run); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := record.DecodeRun(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Validate([]string{"anthropic"}); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{
		record.TaskKey: "goldset/nil-response", record.ReviewSHA: "deadbeef", record.ExpectedSource: "human",
		record.Trigger: "human", record.ExecutionStatus: "success", record.ProviderName: "anthropic",
		record.LatencyMs: int64(1000), record.InputTokens: int64(11), record.CostUSD: 0.5, record.PRNumber: nil,
	} {
		if got.Attrs[k] != want {
			t.Errorf("%s = %v, want %v", k, got.Attrs[k], want)
		}
	}
	if len(got.Steps) != 1 || got.Steps[0].Kind() != record.StepModel || got.Steps[0].Attrs[record.ResponseModel] != "m-1" {
		t.Errorf("steps = %+v", got.Steps)
	}

	for name, mutate := range map[string]func(*Run, *model.Run){
		"not_called":    func(_ *Run, c *model.Run) { c.Calls = 0 },
		"no_repository": func(r *Run, _ *model.Run) { r.Repository = "" },
		"no_rules":      func(_ *Run, c *model.Run) { c.RuleVersion = "" },
		// bot-record의 Validate만 거르는 값이다.
		"bad_status": func(_ *Run, c *model.Run) { c.Status = "done" },
		"no_version": func(r *Run, _ *model.Run) { r.BotVersion = "" },
	} {
		t.Run(name, func(t *testing.T) {
			r, c := base, call
			mutate(&r, &c)
			if _, err := EvalRun(r, "nil-response", c); err == nil {
				t.Error("기록이 만들어졌다")
			}
		})
	}
}
