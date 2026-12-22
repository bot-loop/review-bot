package weekly

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// RejectionVersion은 거절 기록 파일의 version 값이다.
const RejectionVersion = 1

// 제안 id의 두 꼴. 잘못 적은 id는 어떤 안도 빼지 못해 조용히 지나가므로 거부한다.
var proposalIDRe = regexp.MustCompile(`^(disable:[a-z][a-z0-9_-]{0,31}|cap:[a-z][a-z0-9_-]{0,31}:(critical|high|medium|low))$`)

// Rejection은 사람이 거절한 개선안 하나다.
type Rejection struct {
	ID     string `yaml:"id"`
	By     string `yaml:"by"`
	Date   string `yaml:"date"`
	Reason string `yaml:"reason"`
}

// DecodeRejections는 docs/proposals/rejected.yaml을 읽는다.
// 해석 오류를 뺀 오류 문구에는 파일의 값을 옮기지 않는다.
func DecodeRejections(data []byte) ([]Rejection, error) {
	var doc struct {
		Version  *int         `yaml:"version"`
		Rejected []*Rejection `yaml:"rejected"`
	}
	if err := yaml.Load(data, &doc, yaml.WithKnownFields()); err != nil {
		return nil, errors.New(strings.Join(strings.Fields(err.Error()), " "))
	}
	if doc.Version == nil || *doc.Version != RejectionVersion {
		return nil, fmt.Errorf("version은 %d이어야 한다", RejectionVersion)
	}
	if doc.Rejected == nil {
		return nil, errors.New("rejected가 있어야 한다")
	}
	out := []Rejection{}
	for i, r := range doc.Rejected {
		fail := func(msg string) ([]Rejection, error) { return nil, fmt.Errorf("rejected[%d]: %s", i, msg) }
		if r == nil || r.ID == "" || r.By == "" || r.Date == "" || strings.TrimSpace(r.Reason) == "" {
			return fail("id, by, date, reason이 모두 있어야 한다")
		}
		if !proposalIDRe.MatchString(r.ID) {
			return fail("id는 disable:<규칙>이나 cap:<규칙>:<심각도> 꼴이어야 한다")
		}
		if !accountRe.MatchString(r.By) {
			return fail("by가 사람의 GitHub 계정 이름이 아니다")
		}
		if _, err := time.Parse(time.DateOnly, r.Date); err != nil {
			return fail("date는 2026-12-23 꼴이어야 한다")
		}
		out = append(out, *r)
	}
	return out, nil
}
