package policy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testQuizRules = "version: 1\nmax_questions: 5\nmax_input_bytes: 100\nmax_output_tokens: 50\ntimeout_seconds: 30\n"

func loadQuizText(t *testing.T, text string) (Quiz, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "quiz.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadQuiz(dir)
}

func TestLoadQuiz(t *testing.T) {
	q, err := loadQuizText(t, testQuizRules)
	want := Quiz{Version: q.Version, MaxQuestions: 5, Limits: Finder{MaxInputBytes: 100, MaxOutputTokens: 50, TimeoutSeconds: 30}}
	if err != nil || q != want || len(q.Version) != 12 {
		t.Fatalf("quiz=%+v err=%v", q, err)
	}
	other, err := loadQuizText(t, testQuizRules+"# 주석\n")
	if err != nil || other.Version == q.Version {
		t.Errorf("내용이 달라도 버전이 같다: %q %v", other.Version, err)
	}
	real, err := LoadQuiz("../rules")
	if err != nil || real.MaxQuestions != 5 {
		t.Errorf("rules/quiz.yaml: %+v %v", real, err)
	}
	var pathErr *fs.PathError
	if _, err := LoadQuiz(t.TempDir()); !errors.As(err, &pathErr) {
		t.Errorf("파일 없음: %v", err)
	}
}

func TestLoadQuizRejects(t *testing.T) {
	replace := func(old, new string) string { return strings.Replace(testQuizRules, old, new, 1) }
	for name, text := range map[string]string{
		"six_questions":  replace("max_questions: 5", "max_questions: 6"),
		"zero_questions": replace("max_questions: 5", "max_questions: 0"),
		"version":        replace("version: 1", "version: 2"),
		"missing":        replace("max_output_tokens: 50\n", ""),
		"unknown":        testQuizRules + "extra: 1\n",
		"zero_input":     replace("max_input_bytes: 100", "max_input_bytes: 0"),
		"zero_output":    replace("max_output_tokens: 50", "max_output_tokens: 0"),
		"zero_timeout":   replace("timeout_seconds: 30", "timeout_seconds: 0"),
		"long_timeout":   replace("timeout_seconds: 30", "timeout_seconds: 901"),
	} {
		t.Run(name, func(t *testing.T) {
			if q, err := loadQuizText(t, text); err == nil {
				t.Errorf("오류가 없다: %+v", q)
			}
		})
	}
}
