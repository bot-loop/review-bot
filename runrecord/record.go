// Package runrecord는 리뷰 실행 한 번을 bot-record의 record.Span으로 만들어 JSON Lines 파일에 남긴다.
package runrecord

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/bot-loop/bot-record/record"
)

const botID = "review-bot"

// 리뷰 실행을 다시 채점하는 데 필요한 속성. record.Span.Validate는 요구하지 않는다.
var reviewRequired = []string{
	record.Repository, record.PRNumber, record.ReviewSHA, record.PromptVersion, record.RuleVersion,
}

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

	var external []string
	if r.Provider != "" && !slices.Contains(r.InternalProviders, r.Provider) {
		external = []string{r.Provider}
	}
	errs := []error{s.Validate(external)}
	for _, k := range reviewRequired {
		if _, ok := s[k]; !ok {
			errs = append(errs, fmt.Errorf("리뷰 필수 속성 없음: %s", k))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return s, nil
}

// Append는 s를 path 끝에 JSON 한 줄로 붙인다. 폴더가 없으면 만든다.
func Append(path string, s record.Span) (err error) {
	line, err := json.Marshal(s)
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
