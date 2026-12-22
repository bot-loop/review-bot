package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bot-loop/review-bot/policy"
)

// apiComment는 comments.json의 PR 리뷰 댓글에서 쓰는 필드다.
type apiComment struct {
	ID   int64 `json:"id"`
	User struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Body             string `json:"body"`
	Path             string `json:"path"`
	Line             *int   `json:"line"` // 댓글을 단 줄이 바뀌면 null
	StartLine        *int   `json:"start_line"`
	Side             string `json:"side"`
	SubjectType      string `json:"subject_type"`
	InReplyToID      *int64 `json:"in_reply_to_id"`
	OriginalCommitID string `json:"original_commit_id"`
}

var findingMarkerRe = regexp.MustCompile(`^<!-- reviewbot:finding id=[0-9a-f]{16} -->$`)

// commentTargets는 중복 비교 대상이 되는 기존 봇 지적 댓글을 고른다.
// head에 단 댓글은 뺀다. 같은 head의 재실행은 already_posted가 맡는다.
func commentTargets(comments []apiComment, head string) []policy.Target {
	var out []policy.Target
	for _, c := range comments {
		if c.User.Login != botLogin || c.User.Type != "Bot" || c.InReplyToID != nil ||
			c.SubjectType != "line" || c.Side != "RIGHT" || c.Line == nil || c.OriginalCommitID == head {
			continue
		}
		body, ok := findingBody(c.Body)
		if !ok {
			continue
		}
		start := *c.Line
		if c.StartLine != nil {
			start = *c.StartLine
		}
		out = append(out, policy.Target{
			Ref: fmt.Sprintf("comment:%d", c.ID), Path: c.Path, Start: start, End: *c.Line, Body: body,
		})
	}
	return out
}

// findingBody는 commentBody가 쓴 댓글에서 모델이 쓴 본문을 꺼낸다. 표식이 깨졌으면 false다.
func findingBody(comment string) (string, bool) {
	comment = strings.ReplaceAll(comment, "\r\n", "\n")
	first, _, _ := strings.Cut(comment, "\n")
	if !findingMarkerRe.MatchString(first) ||
		strings.Count(comment, bodyStart) != 1 || strings.Count(comment, bodyEnd) != 1 {
		return "", false
	}
	_, rest, _ := strings.Cut(comment, bodyStart+"\n")
	body, _, ok := strings.Cut(rest, "\n"+bodyEnd)
	return body, ok
}
