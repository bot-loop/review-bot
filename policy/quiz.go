package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// quizFile은 이해 확인 문제의 값 파일이다. 리뷰 규칙 판(Rules.Version)에 들어가지 않는다.
const quizFile = "quiz.yaml"

// maxQuizQuestions는 문항 수의 상한이다(#16).
const maxQuizQuestions = 5

// Quiz는 quiz.yaml이다. LoadQuiz로만 만든다.
type Quiz struct {
	Version      string // 파일 내용의 SHA-256 앞 12자
	MaxQuestions int    // 1~5
	Limits       Finder // 지적 모델과 같은 세 한도
}

type quizDoc struct {
	Version         *int `yaml:"version"`
	MaxQuestions    *int `yaml:"max_questions"`
	MaxInputBytes   *int `yaml:"max_input_bytes"`
	MaxOutputTokens *int `yaml:"max_output_tokens"`
	TimeoutSeconds  *int `yaml:"timeout_seconds"`
}

// LoadQuiz는 dir의 quiz.yaml을 읽는다. 오류의 모양은 Load와 같다.
func LoadQuiz(dir string) (Quiz, error) {
	var doc quizDoc
	data, err := loadFile(dir, quizFile, &doc)
	if err != nil {
		return Quiz{}, err
	}
	q, err := quizRules(doc)
	if err != nil {
		return Quiz{}, fmt.Errorf("%s: %w", quizFile, err)
	}
	sum := sha256.Sum256(data)
	q.Version = hex.EncodeToString(sum[:])[:12]
	return q, nil
}

func quizRules(doc quizDoc) (Quiz, error) {
	if err := checkVersion(doc.Version); err != nil {
		return Quiz{}, err
	}
	if doc.MaxQuestions == nil || doc.MaxInputBytes == nil || doc.MaxOutputTokens == nil || doc.TimeoutSeconds == nil {
		return Quiz{}, errors.New("max_questions, max_input_bytes, max_output_tokens, timeout_seconds가 모두 있어야 한다")
	}
	q := Quiz{
		MaxQuestions: *doc.MaxQuestions,
		Limits: Finder{
			MaxInputBytes: *doc.MaxInputBytes, MaxOutputTokens: *doc.MaxOutputTokens, TimeoutSeconds: *doc.TimeoutSeconds,
		},
	}
	if q.MaxQuestions < 1 || q.MaxQuestions > maxQuizQuestions {
		return Quiz{}, fmt.Errorf("max_questions는 1 이상 %d 이하여야 한다", maxQuizQuestions)
	}
	l := q.Limits
	if l.MaxInputBytes < 1 || l.MaxOutputTokens < 1 || l.TimeoutSeconds < 1 || l.TimeoutSeconds > maxTimeoutSeconds {
		return Quiz{}, fmt.Errorf("값은 1 이상이고 timeout_seconds는 %d 이하여야 한다", maxTimeoutSeconds)
	}
	return q, nil
}
