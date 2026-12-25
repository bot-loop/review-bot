package score

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/internal/jsonfault"
)

// Author는 지적을 쓴 주체다.
type Author string

// 작성 주체.
const (
	Bot   Author = "bot"
	Human Author = "human"
)

// Item은 채점 대상 하나다. 봇 지적과 사람 댓글이 같은 모양이 된다.
type Item struct {
	ID        string
	Author    Author
	ReviewSHA string // 줄 번호가 가리키는 커밋
	Path      string
	StartLine int
	EndLine   int
	Skip      Reason // 입력만 보고 판정 불가인 이유
}

// BotItems는 `reviewbot validate` 결과의 accepted를 읽는다.
func BotItems(r io.Reader, reviewSHA string) ([]Item, error) {
	var res finding.Result
	dec := json.NewDecoder(r)
	if err := dec.Decode(&res); err != nil {
		return nil, fmt.Errorf("지적 결과 해석 실패: %w", jsonfault.Describe(dec, err))
	}
	if res.Version != finding.ResultVersion || res.Accepted == nil {
		return nil, fmt.Errorf("지적 결과 해석 실패: version %d의 accepted 배열이 필요하다", finding.ResultVersion)
	}
	var out []Item
	for _, f := range res.Accepted {
		if f.ID == "" || f.Path == "" {
			return nil, errors.New("지적 결과 해석 실패: id나 path가 빈 지적이 있다")
		}
		out = append(out, Item{ID: f.ID, Author: Bot, ReviewSHA: reviewSHA, Path: f.Path, StartLine: f.StartLine, EndLine: f.EndLine})
	}
	return out, nil
}

// reviewComment는 GitHub PR 리뷰 댓글(GET /repos/{owner}/{repo}/pulls/{n}/comments)에서 쓰는 칸이다.
// 작성자 이름은 읽지 않는다.
type reviewComment struct {
	ID      int64 `json:"id"`
	ReplyTo int64 `json:"in_reply_to_id"`
	User    *struct {
		Type string `json:"type"`
	} `json:"user"`
	Path              string `json:"path"`
	SubjectType       string `json:"subject_type"`
	Side              string `json:"side"`
	StartSide         string `json:"start_side"`
	OriginalCommitID  string `json:"original_commit_id"`
	OriginalLine      int    `json:"original_line"`
	OriginalStartLine int    `json:"original_start_line"`
}

// HumanItems는 리뷰 댓글 배열을 읽는다. 답글과 봇 계정 댓글은 뺀다.
// `gh api --paginate`가 배열을 여러 개 이어 쓴 출력도 받는다.
func HumanItems(r io.Reader) ([]Item, error) {
	var out []Item
	dec := json.NewDecoder(r)
	for pages := 0; ; pages++ {
		var page []reviewComment
		err := dec.Decode(&page)
		if errors.Is(err, io.EOF) && pages > 0 {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("리뷰 댓글 해석 실패: %w", jsonfault.Describe(dec, err))
		}
		for _, c := range page {
			if c.ID == 0 || c.Path == "" || c.User == nil {
				return nil, errors.New("리뷰 댓글 해석 실패: id, path, user가 모두 있어야 한다")
			}
			if c.ReplyTo != 0 || c.User.Type == "Bot" {
				continue
			}
			it := Item{
				ID: "comment-" + strconv.FormatInt(c.ID, 10), Author: Human, ReviewSHA: c.OriginalCommitID,
				Path: c.Path, StartLine: c.OriginalStartLine, EndLine: c.OriginalLine,
			}
			if it.StartLine == 0 {
				it.StartLine = it.EndLine
			}
			switch {
			case c.SubjectType == "file":
				// API는 파일 단위 댓글에도 original_line 1을 준다.
				it.StartLine, it.EndLine, it.Skip = 0, 0, ReasonNoLine
			case c.Side == "LEFT" || c.StartSide == "LEFT":
				it.Skip = ReasonOldSide
			case c.OriginalLine == 0:
				it.Skip = ReasonNoLine
			}
			out = append(out, it)
		}
	}
}
