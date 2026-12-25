// Package runrecord는 리뷰 실행 한 번을 bot-record의 record.Span이나 record.Run으로 만들어 JSON Lines 파일에 남긴다.
package runrecord

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/bot-loop/bot-record/record"

	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/verify"
)

const botID = "review-bot"

// 「확인」을 근거로 나눈 값. bot-record의 이름 표에는 없어 bot. 접두사의 정수로 남긴다.
const (
	verifiedByTest   = "bot.verified_by_test"
	verifiedBySource = "bot.verified_by_source"
)

// 실행을 다시 채점하는 데 필요한 속성. record.Span.Validate는 요구하지 않는다.
// 정답 사례의 실행은 PR 번호가 없다.
var (
	reviewRequired = []string{
		record.Repository, record.PRNumber, record.ReviewSHA, record.PromptVersion, record.RuleVersion,
	}
	evalRequired = slices.DeleteFunc(slices.Clone(reviewRequired), func(k string) bool { return k == record.PRNumber })
)

// Run은 리뷰 실행 한 번의 사실이다. 빈 값은 속성에 넣지 않는다.
type Run struct {
	BotVersion string
	Trigger    string
	Status     string
	DataScope  string

	Repository    string
	PRNumber      int
	ReviewSHA     string
	PromptVersion string
	RuleVersion   string

	Provider string // 모델 제공자. 모델을 부르지 않은 실행은 비운다
	// InternalProviders에 없는 Provider는 사내 밖 제공자로 본다.
	InternalProviders []string
}

// Span은 r을 record.Span으로 만들고 검사한다. 하나라도 어긋나면 span 없이 오류를 돌려준다.
func Span(r Run) (record.Span, error) {
	s := attrs(r)
	if err := errors.Join(append(requiredErrors(s, reviewRequired), s.Validate(external(r.InternalProviders, r.Provider)))...); err != nil {
		return nil, withoutValues(err)
	}
	return s, nil
}

// ModelRun은 모델 단계 기록을 묶어 record.Run을 만들고 검사한다. stages의 첫째는 지적 단계다.
// r의 Status, PromptVersion, RuleVersion, Provider는 stages에서 정하므로 쓰지 않는다.
func ModelRun(r Run, stages ...model.Run) (record.Run, error) {
	var none record.Run
	if len(stages) == 0 {
		return none, errors.New("모델 단계 기록이 없다")
	}
	finder := stages[0]
	r.PromptVersion, r.RuleVersion, r.Provider = finder.PromptVersion, finder.RuleVersion, ""

	out := record.Run{Start: finder.StartedAt, End: finder.EndedAt}
	r.Status = finder.Status
	var providers []string
	var inputTokens, outputTokens int64
	var cost float64
	costKnown := true
	for i, st := range stages {
		// 지적 단계가 성공이면 뒤 단계의 상태가 실행의 상태다.
		if i > 0 && finder.Status == "success" {
			r.Status = st.Status
		}
		if st.StartedAt.Before(out.Start) {
			out.Start = st.StartedAt
		}
		if st.EndedAt.After(out.End) {
			out.End = st.EndedAt
		}
		// 부르지 않은 모델은 단계로 남기지 않는다.
		if st.Calls == 0 {
			continue
		}
		if r.Provider == "" {
			r.Provider = st.Provider
		}
		providers = append(providers, st.Provider)
		inputTokens += st.InputTokens
		outputTokens += st.OutputTokens
		if st.CostUSD == nil {
			costKnown = false
		} else {
			cost += *st.CostUSD
		}
		out.Steps = append(out.Steps, modelStep(st))
	}

	out.Attrs = attrs(r)
	out.Attrs[record.LatencyMs] = out.End.Sub(out.Start).Milliseconds()
	if len(out.Steps) > 0 {
		out.Attrs[record.InputTokens] = inputTokens
		out.Attrs[record.OutputTokens] = outputTokens
		if costKnown {
			out.Attrs[record.CostUSD] = cost
		}
	}
	for _, st := range stages {
		// 판정을 낸 단계만 개수를 갖는다. 판정 전에 실패한 실행에는 0도 적지 않는다.
		if len(st.Verdicts) == 0 {
			continue
		}
		count := func(g verify.Grade) int64 { return int64(st.Verdicts[string(g)]) }
		byTest, bySource := count(verify.ConfirmedByTest), count(verify.ConfirmedBySource)
		out.Attrs[verifiedByTest], out.Attrs[verifiedBySource] = byTest, bySource
		out.Attrs[record.Verified] = byTest + bySource
		out.Attrs[record.Unverified] = count(verify.Unverified)
		out.Attrs[record.Refuted] = count(verify.RefutedByTest)
	}
	errs := append(requiredErrors(out.Attrs, reviewRequired), out.Validate(external(r.InternalProviders, providers...)))
	if err := errors.Join(errs...); err != nil {
		return none, withoutValues(err)
	}
	return out, nil
}

// EvalRun은 정답 사례 하나의 모델 호출 기록이다. PR 번호를 요구하지 않는다.
// r의 Trigger, Status, PromptVersion, RuleVersion, Provider, PRNumber는 쓰지 않는다. 호출과 사례에서 정한다.
func EvalRun(r Run, caseName string, st model.Run) (record.Run, error) {
	var none record.Run
	if st.Calls == 0 {
		return none, errors.New("부르지 않은 모델은 기록하지 않는다")
	}
	r.Trigger, r.PRNumber = "human", 0
	r.Status, r.PromptVersion, r.RuleVersion, r.Provider = st.Status, st.PromptVersion, st.RuleVersion, st.Provider
	out := record.Run{Attrs: attrs(r), Start: st.StartedAt, End: st.EndedAt, Steps: []record.Step{modelStep(st)}}
	out.Attrs[record.TaskKey] = "goldset/" + caseName
	out.Attrs[record.ExpectedSource] = "human"
	out.Attrs[record.LatencyMs] = st.EndedAt.Sub(st.StartedAt).Milliseconds()
	out.Attrs[record.InputTokens], out.Attrs[record.OutputTokens] = st.InputTokens, st.OutputTokens
	if st.CostUSD != nil {
		out.Attrs[record.CostUSD] = *st.CostUSD
	}
	errs := append(requiredErrors(out.Attrs, evalRequired), out.Validate(external(r.InternalProviders, st.Provider)))
	if err := errors.Join(errs...); err != nil {
		return none, withoutValues(err)
	}
	return out, nil
}

// modelStep은 모델 호출 하나의 단계다. 모르는 값은 넣지 않는다.
func modelStep(st model.Run) record.Step {
	step := record.Span{
		record.ProviderName:    st.Provider,
		record.RequestModel:    st.RequestModel,
		record.InputTokens:     st.InputTokens,
		record.OutputTokens:    st.OutputTokens,
		record.LatencyMs:       st.EndedAt.Sub(st.StartedAt).Milliseconds(),
		record.PromptVersion:   st.PromptVersion,
		record.ExecutionStatus: st.Status,
	}
	if st.ResponseModel != "" {
		step[record.ResponseModel] = st.ResponseModel
	}
	if st.CostUSD != nil {
		step[record.CostUSD] = *st.CostUSD
	}
	return record.Step{Name: st.Stage, Start: st.StartedAt, End: st.EndedAt, Attrs: step}
}

func attrs(r Run) record.Span {
	s := record.Span{record.BotID: botID}
	for k, v := range map[string]string{
		record.BotVersion:      r.BotVersion,
		record.Trigger:         r.Trigger,
		record.ExecutionStatus: r.Status,
		record.DataScope:       r.DataScope,
		record.Repository:      r.Repository,
		record.ReviewSHA:       r.ReviewSHA,
		record.PromptVersion:   r.PromptVersion,
		record.RuleVersion:     r.RuleVersion,
		record.ProviderName:    r.Provider,
	} {
		if v != "" {
			s[k] = v
		}
	}
	if r.PRNumber > 0 {
		s[record.PRNumber] = r.PRNumber
	}
	// 일 하나는 PR 하나다. 같은 PR의 재실행은 같은 task_key를 갖는다.
	if r.Repository != "" && r.PRNumber > 0 {
		s[record.TaskKey] = fmt.Sprintf("%s#%d", r.Repository, r.PRNumber)
	}
	return s
}

// external은 providers 중 internal에 없는 것이다.
func external(internal []string, providers ...string) []string {
	var out []string
	for _, p := range providers {
		if p != "" && !slices.Contains(internal, p) {
			out = append(out, p)
		}
	}
	return out
}

func requiredErrors(s record.Span, keys []string) []error {
	var errs []error
	for _, k := range keys {
		if _, ok := s[k]; !ok {
			errs = append(errs, fmt.Errorf("리뷰 필수 속성 없음: %s", k))
		}
	}
	return errs
}

// Append는 v(record.Span 또는 record.Run)를 path 끝에 JSON 한 줄로 붙인다. 폴더가 없으면 만든다.
func Append(path string, v any) (err error) {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	_, err = f.Write(append(line, '\n'))
	return err
}
