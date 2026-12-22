package weekly

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/verify"
)

// RecordVersion은 Record.Version 값이다.
const RecordVersion = 1

var (
	repositoryRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
	commitRe      = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	findingIDRe   = regexp.MustCompile(`^[0-9a-f]{16}$`)
	candidateIDRe = regexp.MustCompile(`^` + candidatePrefix + `[0-9a-f]{16}$`)
	// finding 패키지의 분류 식과 같다.
	categoryRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

// candidatePrefix는 놓침 후보 id의 앞부분이다.
const candidatePrefix = "miss-"

// Record는 records/<주>.json이다. 그 주에 머지된 PR만 담는다.
type Record struct {
	Version int    `json:"version"`
	Week    string `json:"week"`
	PRs     []PR   `json:"prs"` // repository, pr_number 순
}

// PR은 머지된 PR 하나의 기록이다.
type PR struct {
	Repository         string          `json:"repository"`
	PRNumber           int             `json:"pr_number"`
	MergeSHA           string          `json:"merge_sha"`
	MergedAt           time.Time       `json:"merged_at"`
	ReadyAt            time.Time       `json:"ready_at"`
	FirstHumanReviewAt *time.Time      `json:"first_human_review_at"` // 없으면 null
	Findings           []Finding       `json:"findings"`
	Human              []HumanComment  `json:"human"`
	Followup           *score.Followup `json:"followup"` // 14일 창이 끝나기 전이면 null
}

// Finding은 표시한 봇 지적이다. 본문은 담지 않는다.
type Finding struct {
	ID          string           `json:"id"`
	ReviewSHA   string           `json:"review_sha"`
	ReviewedAt  time.Time        `json:"reviewed_at"`
	RuleVersion string           `json:"rule_version"`
	Category    string           `json:"category"`
	Severity    finding.Severity `json:"severity"`
	SeverityRaw finding.Severity `json:"severity_raw"`
	Confidence  float64          `json:"confidence"`
	Form        policy.Form      `json:"form"`
	Grade       verify.Grade     `json:"grade"`
	Path        string           `json:"path"`
	StartLine   int              `json:"start_line"`
	EndLine     int              `json:"end_line"`
	Applied     *Decision        `json:"applied_before_merge"` // null이면 채점 전
	Outdated    *Decision        `json:"outdated_7d"`          // null이면 채점 전
}

// HumanComment는 사람 리뷰 댓글 하나의 채점이다. 비교 기준선으로만 쓴다.
type HumanComment struct {
	ID       string    `json:"id"`
	Applied  *Decision `json:"applied_before_merge"`
	Outdated *Decision `json:"outdated_7d"`
}

// Decision은 채점 하나다. Value가 null이면 판정 불가이고 Undecidable에 이유가 있다.
type Decision struct {
	Value       *bool        `json:"value"`
	Undecidable score.Reason `json:"undecidable,omitempty"`
}

// DecodeRecord는 주 w의 기록을 읽는다. 모르는 필드, 다른 주, 중복, 형식에 맞지 않는 값은 오류다.
// 오류 문구에는 기록의 글자를 옮기지 않고 위치만 적는다.
func DecodeRecord(data []byte, w Week) (Record, error) {
	var rec Record
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		// 해석 오류는 모르는 필드 이름을 옮길 수 있다.
		return Record{}, errors.New("기록 JSON을 해석할 수 없거나 모르는 필드가 있다")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Record{}, errors.New("JSON 값 뒤에 내용이 더 있다")
	}
	if rec.Version != RecordVersion {
		return Record{}, fmt.Errorf("version은 %d이어야 한다", RecordVersion)
	}
	if rec.Week != w.String() {
		return Record{}, fmt.Errorf("week가 %s가 아니다", w)
	}
	seen := map[string]bool{}
	for i, pr := range rec.PRs {
		if err := checkPR(pr, w); err != nil {
			return Record{}, fmt.Errorf("prs[%d]: %w", i, err)
		}
		key := prKey(pr.Repository, pr.PRNumber)
		if seen[key] {
			return Record{}, fmt.Errorf("prs[%d]: 같은 PR이 둘이다", i)
		}
		seen[key] = true
	}
	return rec, nil
}

// prKey는 라벨 파일이 PR을 가리키는 꼴이다.
func prKey(repository string, number int) string {
	return fmt.Sprintf("%s#%d", repository, number)
}

func checkPR(pr PR, w Week) error {
	switch {
	case !repositoryRe.MatchString(pr.Repository):
		return errors.New("repository는 owner/name이어야 한다")
	case pr.PRNumber <= 0:
		return errors.New("pr_number는 1 이상이어야 한다")
	case !commitRe.MatchString(pr.MergeSHA):
		return errors.New("merge_sha가 커밋 형식이 아니다")
	case WeekOf(pr.MergedAt) != w:
		return errors.New("merged_at이 그 주 밖이다")
	}
	ids := map[string]bool{}
	for i, f := range pr.Findings {
		if err := checkFinding(f); err != nil {
			return fmt.Errorf("findings[%d]: %w", i, err)
		}
		if ids[f.ID] {
			return fmt.Errorf("findings[%d]: 같은 지적 id가 둘이다", i)
		}
		ids[f.ID] = true
	}
	if pr.Followup == nil {
		return nil
	}
	if err := checkFollowup(*pr.Followup); err != nil {
		return fmt.Errorf("followup: %w", err)
	}
	return nil
}

func checkFinding(f Finding) error {
	switch {
	case !findingIDRe.MatchString(f.ID):
		return errors.New("id는 16진 16자여야 한다")
	case !commitRe.MatchString(f.ReviewSHA):
		return errors.New("review_sha가 커밋 형식이 아니다")
	case !categoryRe.MatchString(f.Category):
		return errors.New("category 형식이 아니다")
	case f.Severity.Rank() == 0 || f.SeverityRaw.Rank() == 0:
		return errors.New("모르는 심각도다")
	case f.Form != policy.Statement && f.Form != policy.Question:
		return errors.New("모르는 form이다")
	case !validGrade(f.Grade):
		return errors.New("모르는 grade다")
	case !validPath(f.Path):
		return errors.New("path가 비었거나 제어 문자가 있다")
	case f.StartLine < 1 || f.EndLine < f.StartLine:
		return errors.New("줄 범위가 잘못됐다")
	}
	return nil
}

func checkFollowup(f score.Followup) error {
	for _, sha := range []string{f.BeforeSHA, f.MergeSHA, f.ObservedSHA} {
		if !commitRe.MatchString(sha) {
			return errors.New("커밋 형식이 아닌 값이 있다")
		}
	}
	ids := map[string]bool{}
	for i, c := range f.Candidates {
		switch {
		case !candidateIDRe.MatchString(c.ID) || ids[c.ID]:
			return fmt.Errorf("candidates[%d]: id 형식이 아니거나 둘이다", i)
		case !commitRe.MatchString(c.Commit):
			return fmt.Errorf("candidates[%d]: commit 형식이 아니다", i)
		case c.Kind != score.Revert && c.Kind != score.Fix && c.Kind != score.SameLines:
			return fmt.Errorf("candidates[%d]: 모르는 kind다", i)
		}
		ids[c.ID] = true
		for _, l := range c.Lines {
			if !validPath(l.Path) {
				return fmt.Errorf("candidates[%d]: path가 비었거나 제어 문자가 있다", i)
			}
		}
	}
	for i, l := range f.Lost {
		if !validPath(l.Lines.Path) {
			return fmt.Errorf("lost[%d]: path가 비었거나 제어 문자가 있다", i)
		}
	}
	return nil
}

func validGrade(g verify.Grade) bool { return slices.Contains(verify.Grades, g) }

func validPath(p string) bool {
	return p != "" && strings.IndexFunc(p, unicode.IsControl) < 0
}
