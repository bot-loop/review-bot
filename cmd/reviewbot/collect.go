package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/score"
	"github.com/bot-loop/review-bot/weekly"
)

const collectUsage = `       reviewbot collect --week <주> --repository <owner/name> --repo <clone 경로> --ref <머지한 브랜치>
                         --in <fetch-week 출력 폴더> --rules <폴더> --out <records/주.json>`

// resultDirRe는 fetch-week.sh가 만드는 결과 폴더 이름(<만든 시각 epoch 초>-<artifact id>)이다.
var resultDirRe = regexp.MustCompile(`^([0-9]{1,12})-[0-9]+$`)

type collectArgs struct {
	week                  weekly.Week
	repository, repo, ref string
	in                    string
	followup              policy.Followup
}

// weekPull은 pulls.json에서 score.Pull에 없는 필드다.
type weekPull struct {
	Number         int        `json:"number"`
	CreatedAt      time.Time  `json:"created_at"`
	MergedAt       *time.Time `json:"merged_at"`
	MergeCommitSHA string     `json:"merge_commit_sha"`
	User           *struct {
		Login string `json:"login"`
	} `json:"user"`
}

type prReview struct {
	State       string     `json:"state"`
	SubmittedAt *time.Time `json:"submitted_at"` // PENDING이면 없음
	User        *struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
}

type issueEvent struct {
	Event     string    `json:"event"`
	CreatedAt time.Time `json:"created_at"`
}

// runCollect는 fetch-week.sh가 받은 파일과 로컬 git으로 주간 기록을 만든다. 네트워크는 쓰지 않는다.
func runCollect(args []string, now time.Time, stderr io.Writer) int {
	fl := flag.NewFlagSet("collect", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var a collectArgs
	weekArg := fl.String("week", "", "ISO 주(2026-W52)")
	fl.StringVar(&a.repository, "repository", "", "owner/name")
	fl.StringVar(&a.repo, "repo", "", "git 저장소 경로")
	fl.StringVar(&a.ref, "ref", "", "머지한 브랜치")
	fl.StringVar(&a.in, "in", "", "fetch-week.sh 출력 폴더")
	rulesDir := fl.String("rules", "", "규칙 폴더(measure.yaml)")
	outPath := fl.String("out", "", "주간 기록 파일")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *weekArg == "" || a.repository == "" || a.repo == "" || a.ref == "" || a.in == "" ||
		*rulesDir == "" || *outPath == "" {
		say(stderr, usage)
		return exitUsage
	}
	var code int
	var err error
	if a.week, code, err = endedWeek(*weekArg, now); err != nil {
		say(stderr, err)
		return code
	}
	measure, err := policy.LoadMeasure(*rulesDir)
	if err != nil {
		say(stderr, err)
		if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
			return exitUsage
		}
		return exitInput
	}
	a.followup = measure.Followup

	old, code, err := readOldRecord(*outPath, a.week)
	if err != nil {
		say(stderr, oneLine(err))
		return code
	}
	rec, code, err := collect(context.Background(), a, old, now)
	if err != nil {
		say(stderr, oneLine(err))
		return code
	}
	data, err := encodeJSON(rec)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	// report와 sample이 읽지 못할 기록은 남기지 않는다.
	if _, err := weekly.DecodeRecord(data, a.week); err != nil {
		say(stderr, "만든 기록이 검사를 통과하지 못했다:", oneLine(err))
		return exitInput
	}
	if err := writeFileAtomic(*outPath, data); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// endedWeek는 주를 읽고 now에 끝난 주인지 확인한다.
func endedWeek(s string, now time.Time) (weekly.Week, int, error) {
	week, err := weekly.ParseWeek(s)
	if err != nil {
		return week, exitUsage, err
	}
	if now.Before(week.End()) {
		return week, exitInput, fmt.Errorf("%s 주가 끝나지 않았다(%s 이후에 실행)", week, week.End().Format(time.RFC3339))
	}
	return week, exitOK, nil
}

// oneLine은 git의 여러 줄 오류를 한 줄로 만든다.
func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

// readOldRecord는 --out이 이미 있으면 읽어 검사한다. 없으면 빈 기록이다.
func readOldRecord(path string, week weekly.Week) (weekly.Record, int, error) {
	data, code, err := readLimited(path, maxRecordBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return weekly.Record{}, exitOK, nil
	}
	if err != nil {
		return weekly.Record{}, code, err
	}
	rec, err := weekly.DecodeRecord(data, week)
	if err != nil {
		return weekly.Record{}, exitInput, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return rec, exitOK, nil
}

// collect는 old에 이 저장소의 그 주 머지 PR을 합친다. 다른 저장소의 PR과 입력에 없는 PR은 그대로 둔다.
// 입력에 없는 이 저장소의 PR은 다시 채점할 수 없어, 채점이 덜 끝났으면 실패한다.
func collect(ctx context.Context, a collectArgs, old weekly.Record, now time.Time) (weekly.Record, int, error) {
	none := weekly.Record{}
	data, code, err := readLimited(filepath.Join(a.in, "pulls.json"), maxPullsBytes)
	if err != nil {
		return none, code, err
	}
	pulls, err := score.Pulls(bytes.NewReader(data))
	if err != nil {
		return none, exitInput, err
	}
	var pages [][]weekPull
	if err := json.Unmarshal(data, &pages); err != nil {
		return none, exitInput, errors.New("pulls.json을 해석할 수 없다")
	}

	prs := map[string]weekly.PR{}
	key := func(repository string, number int) string { return repository + "#" + strconv.Itoa(number) }
	for _, pr := range old.PRs {
		prs[key(pr.Repository, pr.PRNumber)] = pr
	}
	fetched := map[string]bool{}
	// 페이지를 넘기는 사이 갱신된 PR은 두 번 올 수 있다. 번호로 덮어써 하나만 남는다.
	for _, p := range slices.Concat(pages...) {
		if p.MergedAt == nil || weekly.WeekOf(*p.MergedAt) != a.week {
			continue
		}
		k := key(a.repository, p.Number)
		fetched[k] = true
		pr, code, err := collectPR(ctx, a, p, pulls, prs[k], now)
		if err != nil {
			return none, code, fmt.Errorf("PR %d: %w", p.Number, err)
		}
		prs[k] = pr
	}

	for _, pr := range old.PRs {
		// followup의 14일 창이 가장 늦게 닫힌다. followup이 있으면 다른 채점도 끝났다.
		if pr.Repository == a.repository && !fetched[key(pr.Repository, pr.PRNumber)] && pr.Followup == nil {
			return none, exitInput, fmt.Errorf("PR %d: 기록에 채점이 덜 끝난 채 있는데 pulls.json의 이 주 머지 목록에 없다", pr.PRNumber)
		}
	}

	rec := weekly.Record{Version: weekly.RecordVersion, Week: a.week.String(), PRs: []weekly.PR{}}
	for _, pr := range prs {
		rec.PRs = append(rec.PRs, pr)
	}
	slices.SortFunc(rec.PRs, func(x, y weekly.PR) int {
		return cmp.Or(cmp.Compare(x.Repository, y.Repository), cmp.Compare(x.PRNumber, y.PRNumber))
	})
	return rec, exitOK, nil
}

// collectPR은 PR 하나의 기록을 만든다. old는 기존 기록의 같은 PR이고 없으면 빈 값이다.
// 기존 지적은 artifact가 만료돼도 남는다.
func collectPR(ctx context.Context, a collectArgs, p weekPull, pulls []score.Pull, old weekly.PR, now time.Time) (weekly.PR, int, error) {
	none := weekly.PR{}
	if p.User == nil || p.CreatedAt.IsZero() {
		return none, exitInput, errors.New("pulls.json에 user나 created_at이 없다")
	}
	dir := filepath.Join(a.in, "pr-"+strconv.Itoa(p.Number))
	reviews, code, err := readPages[prReview](dir, "reviews.json")
	if err != nil {
		return none, code, err
	}
	events, code, err := readPages[issueEvent](dir, "events.json")
	if err != nil {
		return none, code, err
	}
	comments, code, err := readLimited(filepath.Join(dir, "comments.json"), maxCommentsBytes)
	if err != nil {
		return none, code, err
	}
	human, err := score.HumanItems(bytes.NewReader(comments))
	if err != nil {
		return none, exitInput, err
	}
	found, code, err := resultFindings(filepath.Join(dir, "results"))
	if err != nil {
		return none, code, err
	}

	ready := readyAt(p.CreatedAt, events)
	pr := weekly.PR{
		Repository: a.repository, PRNumber: p.Number, MergeSHA: p.MergeCommitSHA, MergedAt: p.MergedAt.UTC(),
		ReadyAt: ready, FirstHumanReviewAt: firstHumanReview(reviews, p.User.Login, ready, *p.MergedAt),
		Findings: earliestFindings(append(slices.Clone(old.Findings), found...)), Human: []weekly.HumanComment{},
	}
	if err := scorePR(ctx, a, &pr, old, human, pulls, now); err != nil {
		return none, exitInput, err
	}
	return pr, exitOK, nil
}

// readPages는 `gh api --paginate --slurp` 출력(페이지 배열)을 읽는다.
func readPages[T any](dir, name string) ([]T, int, error) {
	var pages [][]T
	if code, err := readAPI(dir, name, &pages); err != nil {
		return nil, code, err
	}
	return slices.Concat(pages...), exitOK, nil
}

// resultFindings는 results/<시각>-<id>/artifact.zip의 result.json에서 게시 대상 지적을 읽는다.
func resultFindings(dir string) ([]weekly.Finding, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, exitUsage, err
	}
	var out []weekly.Finding
	for _, e := range entries {
		m := resultDirRe.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, exitInput, errors.New("결과 폴더 이름이 <시각>-<id> 꼴이 아니다")
		}
		// 정규식이 12자리 이하 숫자만 통과시켜 실패하지 않는다.
		at, _ := strconv.ParseInt(m[1], 10, 64)
		files, _, err := readArtifact(filepath.Join(dir, e.Name()), []string{"result.json"}, maxResultBytes)
		if err != nil {
			return nil, exitInput, err
		}
		var res findingResult
		if err := decodeStrict(files["result.json"], &res); err != nil || res.Version != 1 || res.Accepted == nil {
			return nil, exitInput, errors.New("result.json이 형식에 맞지 않는다")
		}
		for _, it := range res.Accepted {
			out = append(out, weekly.Finding{
				ID: it.ID, ReviewSHA: res.ReviewSHA, ReviewedAt: time.Unix(at, 0).UTC(), RuleVersion: res.RuleVersion,
				Category: it.Category, Severity: it.Severity, SeverityRaw: it.SeverityRaw, Confidence: it.Confidence,
				Form: it.Form, Grade: it.Grade, Path: it.Path, StartLine: it.StartLine, EndLine: it.EndLine,
			})
		}
	}
	return out, exitOK, nil
}

// earliestFindings는 id가 같은 지적 가운데 먼저 리뷰한 것만 남긴다. 리뷰 시각, id 순이다.
func earliestFindings(all []weekly.Finding) []weekly.Finding {
	byID := map[string]weekly.Finding{}
	for _, f := range all {
		if prev, ok := byID[f.ID]; !ok || f.ReviewedAt.Before(prev.ReviewedAt) {
			byID[f.ID] = f
		}
	}
	out := []weekly.Finding{}
	for _, f := range byID {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b weekly.Finding) int {
		return cmp.Or(a.ReviewedAt.Compare(b.ReviewedAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// readyAt은 마지막 ready_for_review 이벤트 시각이다. 초안으로 연 적이 없으면 PR을 만든 시각이다.
func readyAt(created time.Time, events []issueEvent) time.Time {
	var last time.Time
	for _, e := range events {
		if e.Event == "ready_for_review" && e.CreatedAt.After(last) {
			last = e.CreatedAt
		}
	}
	if last.IsZero() {
		return created.UTC()
	}
	return last.UTC()
}

// firstHumanReview는 작성자가 아닌 사람이 머지 전에 낸 첫 리뷰 시각이다. ready보다 이르면 ready다.
func firstHumanReview(reviews []prReview, author string, ready, merged time.Time) *time.Time {
	var first *time.Time
	for _, r := range reviews {
		if r.User == nil || r.User.Type != humanAccount || r.User.Login == author ||
			r.State == "PENDING" || r.SubmittedAt == nil || r.SubmittedAt.After(merged) {
			continue
		}
		if first == nil || r.SubmittedAt.Before(*first) {
			first = r.SubmittedAt
		}
	}
	if first == nil {
		return nil
	}
	at := first.UTC()
	if at.Before(ready) {
		at = ready
	}
	return &at
}

// keepScored는 이번 clone에 리뷰한 커밋이 없을 때 앞선 실행의 값을 남긴다.
func keepScored(old, cur *weekly.Decision) *weekly.Decision {
	if old != nil && cur != nil && cur.Undecidable == score.ReasonCommitMissing {
		return old
	}
	return cur
}

// keepCovered는 이번에 자리를 찾지 못한 지적(CoveredUnknown)을 앞선 실행의 판정대로 남긴다.
// 덮은 지적은 CoveredBy에 두고, 덮지 않았다고 판정한 지적은 뺀다. 앞선 판정이 없으면 CoveredUnknown에 남긴다.
func keepCovered(old weekly.PR, cur *score.Followup) {
	if old.Followup == nil {
		return
	}
	scored := map[string]bool{}
	for _, f := range old.Findings {
		scored[f.ID] = true
	}
	for i := range cur.Candidates {
		c := &cur.Candidates[i]
		j := slices.IndexFunc(old.Followup.Candidates, func(p score.Candidate) bool { return p.ID == c.ID })
		if j < 0 {
			continue
		}
		prev := old.Followup.Candidates[j]
		unknown := []string{}
		for _, id := range c.CoveredUnknown {
			switch {
			case slices.Contains(prev.CoveredBy, id):
				c.CoveredBy = append(c.CoveredBy, id)
			// CoveredUnknown이 null인 기록은 이 필드가 생기기 전 것이라 덮지 않았다는 근거가 없다.
			case !scored[id] || prev.CoveredUnknown == nil || slices.Contains(prev.CoveredUnknown, id):
				unknown = append(unknown, id)
			}
		}
		c.CoveredUnknown = unknown
		slices.Sort(c.CoveredBy)
	}
}

// scorePR은 지적과 사람 댓글을 채점해 pr에 적는다. 창이 안 끝난 채점만 null로 두고 다른 오류는 실패다.
// pr.Findings에 남은 값과 old의 값은 커밋이 없어 다시 재지 못할 때 그대로 둔다.
func scorePR(ctx context.Context, a collectArgs, pr *weekly.PR, old weekly.PR, human []score.Item, pulls []score.Pull, now time.Time) error {
	// 지적이 0건이어도 입력은 있으므로 covered_by와 covered_unknown은 null이 아니라 []이다.
	bot := []score.Item{}
	for _, f := range pr.Findings {
		bot = append(bot, score.Item{
			ID: f.ID, Author: score.Bot, ReviewSHA: f.ReviewSHA, Path: f.Path, StartLine: f.StartLine, EndLine: f.EndLine,
		})
	}
	items := append(slices.Clone(bot), human...)
	t := score.Target{Dir: a.repo, Repository: pr.Repository, PRNumber: pr.PRNumber, MergeSHA: pr.MergeSHA}

	applied, err := score.Applied(ctx, t, items)
	if err != nil {
		return err
	}
	outdated, err := score.Outdated(ctx, t, a.ref, now, items)
	outdatedOpen := errors.Is(err, score.ErrWindowOpen)
	if err != nil && !outdatedOpen {
		return err
	}
	// Scores는 items와 같은 순서다.
	decisions := func(i int) (x, y *weekly.Decision) {
		x = &weekly.Decision{Value: applied.Scores[i].Value, Undecidable: applied.Scores[i].Undecidable}
		if !outdatedOpen {
			y = &weekly.Decision{Value: outdated.Scores[i].Value, Undecidable: outdated.Scores[i].Undecidable}
		}
		return x, y
	}
	for i := range pr.Findings {
		f := &pr.Findings[i]
		x, y := decisions(i)
		f.Applied, f.Outdated = keepScored(f.Applied, x), keepScored(f.Outdated, y)
	}
	before := map[string]weekly.HumanComment{}
	for _, c := range old.Human {
		before[c.ID] = c
	}
	for i, h := range human {
		x, y := decisions(len(bot) + i)
		prev := before[h.ID]
		c := weekly.HumanComment{ID: h.ID, Applied: keepScored(prev.Applied, x), Outdated: keepScored(prev.Outdated, y)}
		pr.Human = append(pr.Human, c)
	}

	followup, err := score.FollowUps(ctx, t, score.FollowupInput{
		Ref: a.ref, Pulls: pulls, FixTitles: a.followup.FixTitles, FixLabels: a.followup.FixLabels, Items: bot,
	}, now, score.FollowupWindow)
	switch {
	case errors.Is(err, score.ErrWindowOpen):
	case err != nil:
		return err
	default:
		keepCovered(old, &followup)
		pr.Followup = &followup
	}
	return nil
}
