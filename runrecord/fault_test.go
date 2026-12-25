package runrecord

import (
	"strings"
	"testing"
	"time"

	"github.com/bot-loop/review-bot/model"
)

const fakeSecret = "sk-fake-1: \x1b[31m\nx"

func assertOmitted(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("오류여야 한다")
	}
	if got := err.Error(); got != want {
		t.Errorf("err = %q, want %q", got, want)
	}
}

func TestErrorsOmitValues(t *testing.T) {
	r := valid()
	r.Trigger, r.Status = fakeSecret, fakeSecret
	_, err := Span(r)
	assertOmitted(t, err, "bot.execution_status 값이 허용 목록 밖; bot.trigger 값이 허용 목록 밖")

	r = valid()
	r.DataScope, r.Provider = "customer", fakeSecret
	_, err = Span(r)
	assertOmitted(t, err, "고객 데이터를 외부 모델 제공자로 보낸 기록")

	// 단계 이름과 토큰 수는 run 파일의 값이다.
	now := time.Now()
	r = valid()
	r.DataScope = "customer"
	stage := model.Run{
		Stage: fakeSecret, Status: "success", Provider: fakeSecret, RequestModel: "m", PromptVersion: "p", RuleVersion: "r",
		StartedAt: now, EndedAt: now, Calls: 1, InputTokens: -12345,
	}
	_, err = ModelRun(r, stage)
	if err == nil || strings.Contains(err.Error(), "sk-fake") || strings.Contains(err.Error(), "12345") ||
		strings.ContainsAny(err.Error(), "\x1b\n") {
		t.Fatalf("err = %q", err)
	}
	for _, want := range []string{"단계 0: gen_ai.usage.input_tokens 값이 음수", "단계 0: 고객 데이터를 외부 모델 제공자로 보낸 기록"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want %q 포함", err, want)
		}
	}

	r = valid()
	r.DataScope = "customer"
	stage.InputTokens = 0
	_, err = EvalRun(r, "case", stage)
	if err == nil || strings.Contains(err.Error(), "sk-fake") {
		t.Errorf("err = %q", err)
	}
}

// bot-record가 문구를 바꾸면 값이 섞였는지 알 수 없다.
func TestUnknownFaultIsNotCopied(t *testing.T) {
	if got := faultKind("새 문구 " + fakeSecret); got != "bot-record 검사를 통과하지 못했다" {
		t.Errorf("got %q", got)
	}
}
