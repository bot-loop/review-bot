// Package finding는 지적 모델이 낸 JSON을 diff와 대조해 게시해도 되는 지적만 남기는 검사기다.
// 모델 출력은 신뢰할 수 없는 입력으로 다룬다.
package finding

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/bot-loop/review-bot/internal/jsonfault"
)

// Severity는 지적 심각도다.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
)

// Rank는 critical=4 … low=1, 알 수 없으면 0이다.
func (s Severity) Rank() int {
	switch s {
	case SeverityCritical:
		return 4
	case SeverityHigh:
		return 3
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 1
	}
	return 0
}

// Input은 모델이 내는 지적 하나다. id·severity_raw는 받지 않는다(규칙 코드가 정한다).
// 숫자 필드는 빠졌는지 구분하려고 포인터로 받는다.
type Input struct {
	Path           string   `json:"path"`
	StartLine      *int     `json:"start_line"`
	EndLine        *int     `json:"end_line"`
	Severity       string   `json:"severity"`
	Category       string   `json:"category"`
	Confidence     *float64 `json:"confidence"`
	Body           string   `json:"body"`
	EvidenceLines  []int    `json:"evidence_lines"`
	Counterexample string   `json:"counterexample"` // 비어도 된다
}

// File은 지적 파일 최상위다. {"findings":[...]} 외 필드는 파일 오류다.
type File struct {
	Findings []json.RawMessage `json:"findings"`
}

// Finding은 검사를 통과한 지적이다.
type Finding struct {
	ID             string   `json:"id"`
	Path           string   `json:"path"`
	StartLine      int      `json:"start_line"`
	EndLine        int      `json:"end_line"`
	Severity       Severity `json:"severity"` // 지금은 SeverityRaw와 같다(상한 규칙은 후속 이슈)
	SeverityRaw    Severity `json:"severity_raw"`
	Category       string   `json:"category"`
	Confidence     float64  `json:"confidence"`
	Body           string   `json:"body"`           // Sanitize 뒤
	EvidenceLines  []int    `json:"evidence_lines"` // 오름차순, 중복 제거
	Counterexample string   `json:"counterexample"` // Sanitize 뒤
	Sanitized      []string `json:"sanitized,omitempty"`
}

// Reason은 지적을 버린 이유 코드다.
type Reason string

// 이유 코드. 선언 순서가 Rejected.Reasons에 담기는 순서다.
const (
	ReasonBadJSON       Reason = "bad_json"
	ReasonMissingField  Reason = "missing_field"
	ReasonBadPath       Reason = "bad_path"
	ReasonBadLineRange  Reason = "bad_line_range"
	ReasonUnknownSev    Reason = "unknown_severity"
	ReasonBadCategory   Reason = "bad_category"
	ReasonBadConfidence Reason = "bad_confidence"
	ReasonEmptyEvidence Reason = "empty_evidence"
	ReasonBadEvidence   Reason = "bad_evidence"
	ReasonPathNotInDiff Reason = "path_not_in_diff"
	ReasonNoHunk        Reason = "no_hunk"
	ReasonOutsideHunk   Reason = "outside_hunk"
	ReasonNoAddedLine   Reason = "no_added_line"
	ReasonBodyTooLong   Reason = "body_too_long"
	ReasonEmptyBody     Reason = "empty_body"
	ReasonDuplicateID   Reason = "duplicate_id"
	ReasonTooMany       Reason = "too_many"
)

// Rejected는 버린 지적의 기록이다.
type Rejected struct {
	Index     int      `json:"index"`      // 입력 배열 위치(0부터)
	Path      string   `json:"path"`       // 입력값 그대로(검사 전), 200바이트에서 자름
	StartLine int      `json:"start_line"` // 없으면 0
	EndLine   int      `json:"end_line"`
	Reasons   []Reason `json:"reasons"` // 걸린 이유 전부, 코드 선언 순서
}

// ResultVersion은 Result.Version 값이다.
const ResultVersion = 1

// Result는 검사 결과다.
type Result struct {
	Version  int        `json:"version"`
	Accepted []Finding  `json:"accepted"`
	Rejected []Rejected `json:"rejected"`
}

// DecodeFile은 지적 파일 최상위만 엄격하게 해석한다. 지적 하나하나는 Validate가 본다.
// 최상위가 객체가 아니거나, findings 외 필드가 있거나, findings가 배열이 아니거나 없거나,
// 뒤에 다른 값이 이어지면 오류다.
func DecodeFile(r io.Reader) (File, error) {
	var f File
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("지적 파일 해석 실패: %w", jsonfault.Describe(dec, err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return File{}, errors.New("지적 파일 해석 실패: 최상위 값 뒤에 내용이 더 있다")
	}
	if f.Findings == nil {
		return File{}, errors.New(`지적 파일 해석 실패: "findings" 배열이 없다`)
	}
	return f, nil
}

// decodeInput은 지적 객체 하나를 엄격하게 해석한다. 객체가 아니거나 모르는 필드가 있으면 오류다.
func decodeInput(raw json.RawMessage) (Input, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Input{}, errors.New("객체가 아니다")
	}
	var in Input
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return Input{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Input{}, errors.New("객체 뒤에 내용이 더 있다")
	}
	return in, nil
}
