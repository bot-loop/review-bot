// Package score는 지적 줄 범위가 머지 전과 머지 뒤에 바뀌었는지 git diff로 판정한다.
// 봇 지적과 사람 리뷰 댓글을 같은 함수로 채점한다. 모델을 쓰지 않는다.
package score

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Score 이름. bot-record 스키마와 온톨로지 Finding 속성 이름이 같다.
const (
	AppliedBeforeMerge = "applied_before_merge"
	Outdated7d         = "outdated_7d"
)

// Window는 머지 뒤 Outdated를 보는 기간이다.
const Window = 7 * 24 * time.Hour

// ErrWindowOpen은 창이 아직 끝나지 않아 채점할 수 없다는 오류다. Outdated도 이것을 감싼다.
var ErrWindowOpen = errors.New("창이 아직 끝나지 않았다")

// ReportVersion은 Report.Version 값이다.
const ReportVersion = 1

// Record는 지적 하나의 Score다. Value가 null이면 판정 불가이고 Undecidable에 이유가 있다.
type Record struct {
	Name        string `json:"name"`
	FindingID   string `json:"finding_id"`
	Author      Author `json:"author"`
	Value       *bool  `json:"value"`
	Undecidable Reason `json:"undecidable,omitempty"`
	ReviewSHA   string `json:"review_sha"`
	Path        string `json:"path"`
	StartLine   int    `json:"start_line"`
	EndLine     int    `json:"end_line"`
}

// Tally는 작성 주체별 합계다. Rate는 판정된 것 중 true 비율이고, 판정된 것이 없으면 null이다.
type Tally struct {
	True        int      `json:"true"`
	False       int      `json:"false"`
	Undecidable int      `json:"undecidable"`
	Rate        *float64 `json:"rate"`
}

// Report는 PR 하나의 채점 결과다.
type Report struct {
	Version     int              `json:"version"`
	Name        string           `json:"name"`
	Repository  string           `json:"repository"`
	PRNumber    int              `json:"pr_number"`
	MergeSHA    string           `json:"merge_sha"`
	ObservedSHA string           `json:"observed_sha,omitempty"` // outdated_7d에서 비교한 커밋
	Scores      []Record         `json:"scores"`
	Summary     map[Author]Tally `json:"summary"`
}

// Target은 채점할 PR과 그 저장소 clone이다.
type Target struct {
	Dir        string // git 저장소 경로
	Repository string // owner/name
	PRNumber   int
	MergeSHA   string
}

// Applied는 지적마다 리뷰한 커밋과 머지 커밋 사이에 줄 범위가 바뀌었는지 채점한다.
func Applied(ctx context.Context, t Target, items []Item) (Report, error) {
	r := repo{ctx: ctx, dir: t.Dir}
	merge, err := r.commit("merge-sha", t.MergeSHA)
	if err != nil {
		return Report{}, err
	}
	rep := newReport(AppliedBeforeMerge, t, merge)
	for i, it := range items {
		changed, _, reason, err := r.sinceReview(it, merge)
		if err != nil {
			return Report{}, fmt.Errorf("채점 대상 %d번째 채점 실패: %w", i+1, err)
		}
		rep.add(it, changed, reason)
	}
	return rep, nil
}

// Outdated는 머지 커밋의 지적 자리가 머지 뒤 Window 안에 다시 바뀌었는지 채점한다.
// ref는 머지한 브랜치이고, now가 창 끝보다 이르면 오류다.
func Outdated(ctx context.Context, t Target, ref string, now time.Time, items []Item) (Report, error) {
	r := repo{ctx: ctx, dir: t.Dir}
	merge, err := r.commit("merge-sha", t.MergeSHA)
	if err != nil {
		return Report{}, err
	}
	mergedAt, err := r.commitTime(merge)
	if err != nil {
		return Report{}, err
	}
	deadline := mergedAt.Add(Window)
	if now.Before(deadline) {
		return Report{}, fmt.Errorf("7일 %w(%s 이후에 실행)", ErrWindowOpen, deadline.Format(time.RFC3339))
	}
	observed, err := r.lastOnBranch(ref, deadline)
	if err != nil {
		return Report{}, err
	}
	ok, err := r.contains(observed, merge)
	if err != nil {
		return Report{}, err
	}
	if !ok {
		return Report{}, errors.New("ref에 머지 커밋이 없다")
	}
	rep := newReport(Outdated7d, t, merge)
	rep.ObservedSHA = observed
	for i, it := range items {
		_, at, reason, err := r.sinceReview(it, merge)
		if err != nil {
			return Report{}, fmt.Errorf("채점 대상 %d번째 채점 실패: %w", i+1, err)
		}
		if reason == "" && at.start == 0 {
			reason = ReasonRemoved
		}
		var changed bool
		if reason == "" {
			if changed, _, reason, err = r.track(merge, observed, at); err != nil {
				return Report{}, fmt.Errorf("채점 대상 %d번째 채점 실패: %w", i+1, err)
			}
		}
		rep.add(it, changed, reason)
	}
	return rep, nil
}

// sinceReview는 리뷰한 커밋에서 머지 커밋까지 지적 자리를 따라간다.
func (r repo) sinceReview(it Item, merge string) (bool, span, Reason, error) {
	if it.Skip != "" {
		return false, span{}, it.Skip, nil
	}
	review, err := r.commit("review-sha", it.ReviewSHA)
	if err != nil {
		// 취소는 "커밋 없음"이 아니다.
		if ctxErr := r.ctx.Err(); ctxErr != nil {
			return false, span{}, "", ctxErr
		}
		return false, span{}, ReasonCommitMissing, nil
	}
	return r.track(review, merge, span{path: it.Path, start: it.StartLine, end: it.EndLine})
}

func newReport(name string, t Target, merge string) Report {
	return Report{
		Version: ReportVersion, Name: name, Repository: t.Repository, PRNumber: t.PRNumber, MergeSHA: merge,
		Scores: []Record{}, Summary: map[Author]Tally{Bot: {}, Human: {}},
	}
}

// add는 Score 한 건을 넣고 합계를 고친다. reason이 있으면 changed는 버리고 판정 불가로 남긴다.
func (rep *Report) add(it Item, changed bool, reason Reason) {
	rec := Record{
		Name: rep.Name, FindingID: it.ID, Author: it.Author, Undecidable: reason,
		ReviewSHA: it.ReviewSHA, Path: it.Path, StartLine: it.StartLine, EndLine: it.EndLine,
	}
	t := rep.Summary[it.Author]
	switch {
	case reason != "":
		t.Undecidable++
	case changed:
		rec.Value = &changed
		t.True++
	default:
		rec.Value = &changed
		t.False++
	}
	if n := t.True + t.False; n > 0 {
		rate := float64(t.True) / float64(n)
		t.Rate = &rate
	}
	rep.Summary[it.Author] = t
	rep.Scores = append(rep.Scores, rec)
}
