// Package model은 모델 호출 인터페이스와 모델 단계의 실행 기록 형식이다.
package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Client는 모델을 한 번 부른다. 도구를 넘기지 않는다.
type Client interface {
	Generate(ctx context.Context, req Request) (Response, error)
}

// Request는 모델 호출 하나의 입력이다.
type Request struct {
	Model           string
	System          string // 프롬프트 파일 내용
	User            string // 규칙 코드가 조립한 입력
	MaxOutputTokens int
}

// Response는 모델 호출 하나의 결과다.
type Response struct {
	Text         string
	Model        string // 제공자가 알려 준 응답 모델 ID
	InputTokens  int64
	OutputTokens int64
	CostUSD      *float64 // 단가를 모르면 nil. 0으로 채우지 않음
	Truncated    bool     // 출력 한도에서 잘림
}

// PromptVersion은 내용의 SHA-256 앞 12자다.
func PromptVersion(prompt []byte) string {
	sum := sha256.Sum256(prompt)
	return hex.EncodeToString(sum[:])[:12]
}

// Run은 모델 단계 하나의 기록이다(run 파일).
type Run struct {
	Version       int            `json:"version"` // 1
	Stage         string         `json:"stage"`   // finder, verifier, quiz, doccheck
	Status        string         `json:"status"`  // bot.execution_status 값
	Reason        string         `json:"reason"`  // 성공이면 빈 문자열
	Provider      string         `json:"provider"`
	RequestModel  string         `json:"request_model"`
	ResponseModel string         `json:"response_model"`
	PromptVersion string         `json:"prompt_version"`
	RuleVersion   string         `json:"rule_version"`
	StartedAt     time.Time      `json:"started_at"`
	EndedAt       time.Time      `json:"ended_at"`
	Calls         int            `json:"calls"`
	InputTokens   int64          `json:"input_tokens"`
	OutputTokens  int64          `json:"output_tokens"`
	CostUSD       *float64       `json:"cost_usd"` // 호출 하나라도 모르면 null
	Verdicts      map[string]int `json:"verdicts,omitempty"`
}
