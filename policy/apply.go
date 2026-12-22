package policy

import (
	"slices"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/verify"
)

// Form은 지적을 표시하는 표현이다.
type Form string

// 표현.
const (
	Statement Form = "statement" // 지적
	Question  Form = "question"  // 질문
)

// ReasonRefutedByTest는 테스트로 반증돼 뺀 지적의 이유다.
const ReasonRefutedByTest = string(verify.RefutedByTest)

// Item은 규칙을 적용한 지적이다. JSON에서는 finding.Finding의 필드가 그대로 펼쳐진다.
type Item struct {
	finding.Finding                    // Severity는 상한·하한 적용 뒤, SeverityRaw는 모델 원값
	Form            Form               `json:"form"`
	Grade           verify.Grade       `json:"grade,omitempty"`
	GradeReason     verify.GradeReason `json:"grade_reason,omitempty"`
}

// Severity는 path에 처음 맞는 규칙 하나의 상한·하한을 raw에 적용한다.
func (r Rules) Severity(path string, raw finding.Severity) finding.Severity {
	for _, rule := range r.severity {
		if !slices.ContainsFunc(rule.paths, func(p []string) bool { return matchGlob(p, path) }) {
			continue
		}
		switch {
		case rule.max != "" && raw.Rank() > rule.max.Rank():
			return rule.max
		case rule.min != "" && raw.Rank() < rule.min.Rank():
			return rule.min
		}
		return raw
	}
	return raw
}

// Form은 확신이 문턱 미만이면 질문이다.
func (r Rules) Form(confidence float64) Form {
	if confidence < r.confidenceBelow {
		return Question
	}
	return Statement
}

// Apply는 지적에 심각도 규칙과 표현 규칙을 적용한다.
func (r Rules) Apply(f finding.Finding) Item {
	f.Severity = r.Severity(f.Path, f.SeverityRaw)
	return Item{Finding: f, Form: r.Form(f.Confidence)}
}

// Graded는 검증 등급을 붙인다. 미검증은 확신과 관계없이 질문이다. 등급이 질문을 지적으로 올리지는 않는다.
func (it Item) Graded(grade verify.Grade, reason verify.GradeReason) Item {
	it.Grade, it.GradeReason = grade, reason
	if grade == verify.Unverified {
		it.Form = Question
	}
	return it
}
