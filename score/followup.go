package score

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bot-loop/bot-record/record"
	"github.com/bot-loop/review-bot/internal/jsonfault"
)

// 머지 뒤 되돌림·후속 수정 Score의 이름. 30일·90일 창은 record.Window30d, record.Window90d다.
const (
	RevertOrFix14d = "revert_or_fix_within_14d"
	RevertOrFix30d = "revert_or_fix_within_30d"
	RevertOrFix90d = "revert_or_fix_within_90d"
	FollowupWindow = 14 * 24 * time.Hour
)

var followupNames = map[time.Duration]string{
	FollowupWindow:   RevertOrFix14d,
	record.Window30d: RevertOrFix30d,
	record.Window90d: RevertOrFix90d,
}

// FollowUps의 판정 불가 이유.
const (
	ReasonNoAddedLines Reason = "no_added_lines" // PR이 넣은 줄이 없음(삭제만 한 PR, 바이너리)
	ReasonUntracked    Reason = "untracked"      // 끝까지 따라가지 못한 줄이 있음
)

// FollowupVersion은 Followup.Version 값이다.
const FollowupVersion = 1

// Kind는 놓침 후보의 종류다.
type Kind string

// 후보 종류. SameLines는 value를 true로 만들지 않는다.
const (
	Revert    Kind = "revert"
	Fix       Kind = "fix"
	SameLines Kind = "same_lines"
)

// Lines는 머지 커밋 기준 줄 범위다.
type Lines struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

// Candidate는 놓침 후보 하나(커밋 하나)다.
type Candidate struct {
	ID          string    `json:"id"`
	Commit      string    `json:"commit"`
	CommittedAt time.Time `json:"committed_at"`
	PRNumber    int       `json:"pr_number"`  // 후속 변경의 PR. 모르면 0
	Lines       []Lines   `json:"lines"`      // 바뀐 PR 줄. revert면 비어도 됨
	CoveredBy   []string  `json:"covered_by"` // 이 줄에 단 봇 지적 id. 지적 입력이 없으면 null
	// CoveredUnknown은 리뷰한 커밋이 저장소에 없어 이 줄에 달았는지 판정하지 못한 봇 지적 id다. 지적 입력이 없으면 null
	CoveredUnknown []string `json:"covered_unknown"`
	Kind           Kind     `json:"kind"`
}

// Lost는 끝까지 따라가지 못한 줄이다.
type Lost struct {
	Lines  Lines  `json:"lines"`
	Commit string `json:"commit"`
	Reason Reason `json:"reason"` // file_deleted, moved, binary, not_regular_file
}

// Followup은 PR 하나를 창 하나로 본 머지 뒤 채점이다. Value는 후보이고 확정은 사람 라벨이 한다.
type Followup struct {
	Version     int         `json:"version"`
	Name        string      `json:"name"`
	Repository  string      `json:"repository"`
	PRNumber    int         `json:"pr_number"`
	BeforeSHA   string      `json:"before_sha"`
	MergeSHA    string      `json:"merge_sha"`
	ObservedSHA string      `json:"observed_sha"`
	Candidates  []Candidate `json:"candidates"`
	Lost        []Lost      `json:"lost"`
	Value       *bool       `json:"value"`
	Undecidable Reason      `json:"undecidable,omitempty"`
}

// Pull은 GitHub PR 목록에서 쓰는 필드다.
type Pull struct {
	Number         int
	Title, Body    string
	MergeCommitSHA string
	Labels         []string
}

// FollowupInput은 git 저장소 밖에서 받는 값이다.
type FollowupInput struct {
	Before    string // 비면 머지 커밋의 첫째 부모
	Ref       string // 머지한 브랜치
	Pulls     []Pull
	FixTitles []*regexp.Regexp
	FixLabels []string
	Items     []Item // 봇 지적. nil이면 CoveredBy와 CoveredUnknown도 nil
}

// Pulls는 `gh api --paginate --slurp` 출력(페이지 배열)을 읽는다.
func Pulls(r io.Reader) ([]Pull, error) {
	var pages [][]struct {
		Number         int    `json:"number"`
		Title          string `json:"title"`
		Body           string `json:"body"`
		MergeCommitSHA string `json:"merge_commit_sha"`
		Labels         []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	dec := json.NewDecoder(r)
	if err := dec.Decode(&pages); err != nil {
		return nil, fmt.Errorf("PR 목록 해석 실패: %w", jsonfault.Describe(dec, err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) || pages == nil {
		return nil, errors.New("PR 목록 해석 실패: 페이지 배열 하나여야 한다(gh api --paginate --slurp)")
	}
	var out []Pull
	for _, page := range pages {
		for _, p := range page {
			if p.Number <= 0 {
				return nil, errors.New("PR 목록 해석 실패: number가 없는 PR이 있다")
			}
			pull := Pull{Number: p.Number, Title: p.Title, Body: p.Body, MergeCommitSHA: p.MergeCommitSHA}
			for _, l := range p.Labels {
				pull.Labels = append(pull.Labels, l.Name)
			}
			out = append(out, pull)
		}
	}
	return out, nil
}

// FollowUps는 PR이 넣은 줄을 머지 커밋부터 따라가며 window 안의 되돌림·후속 수정을 찾는다.
// window는 FollowupWindow, record.Window30d, record.Window90d 중 하나다. 판정은 record.CorrectedWithin이 한다.
// now가 창 끝을 지나지 않았으면(창 끝과 같은 시각 포함) ErrWindowOpen이다.
func FollowUps(ctx context.Context, t Target, in FollowupInput, now time.Time, window time.Duration) (Followup, error) {
	var none Followup
	name, ok := followupNames[window]
	if !ok {
		return none, fmt.Errorf("모르는 창이다: %s", window)
	}
	r := repo{ctx: ctx, dir: t.Dir}
	merge, err := r.commit("merge-sha", t.MergeSHA)
	if err != nil {
		return none, err
	}
	mergedAt, err := r.commitTime(merge)
	if err != nil {
		return none, err
	}
	deadline := mergedAt.Add(window)
	// 교정을 이미 찾았어도 창이 끝나야 후보 목록이 확정된다. 그래서 교정 없이 물어 창이 끝났는지만 본다.
	if _, closed := record.CorrectedWithin(mergedAt, nil, now, window); !closed {
		return none, fmt.Errorf("%d일 %w(%s를 지난 뒤에 실행)", window/(24*time.Hour), ErrWindowOpen, deadline.Format(time.RFC3339))
	}
	before, err := r.before(in.Before, merge)
	if err != nil {
		return none, err
	}
	observed, err := r.lastOnBranch(in.Ref, deadline)
	if err != nil {
		return none, err
	}
	// 머지 커밋의 첫째 부모에서 닿는 커밋을 빼면, first-parent 이력에 있는 머지 커밋만 목록의 처음에 남는다.
	chain, err := r.firstParents(merge+"^1", observed)
	if err != nil {
		return none, err
	}
	if len(chain) == 0 || chain[0] != merge {
		return none, errors.New("ref의 first-parent 이력에 머지 커밋이 없다")
	}

	w, err := r.follow(before, merge)
	if err != nil {
		return none, err
	}
	o, err := r.original(t, before, merge, in.Pulls)
	if err != nil {
		return none, err
	}
	covered, unknown, err := r.findingsAt(in.Items, merge)
	if err != nil {
		return none, err
	}
	added := len(w.files) > 0

	out := Followup{
		Version: FollowupVersion, Name: name, Repository: t.Repository, PRNumber: t.PRNumber,
		BeforeSHA: before, MergeSHA: merge, ObservedSHA: observed, Candidates: []Candidate{}, Lost: []Lost{},
	}
	var fixes []time.Time
	prev := merge
	for _, sha := range chain[1:] {
		parent := prev
		prev = sha
		cs, err := r.changes(parent, sha)
		if err != nil {
			return none, err
		}
		// PR의 파일을 바꾸지 않은 커밋은 되돌림도 후속 수정도 아니다.
		if !w.touches(cs) {
			continue
		}
		hit, lost, err := r.step(&w, parent, sha, cs)
		if err != nil {
			return none, err
		}

		var pull Pull
		if i := slices.IndexFunc(in.Pulls, func(p Pull) bool { return p.MergeCommitSHA == sha }); i >= 0 {
			pull = in.Pulls[i]
		}
		title := pull.Title
		if title == "" {
			if title, err = r.subject(sha); err != nil {
				return none, err
			}
		}
		_, texts, err := r.messages(parent, sha)
		if err != nil {
			return none, err
		}
		if pull.Number != 0 {
			texts = append(texts, pull.Title+"\n"+pull.Body)
		}

		var kind Kind
		switch {
		case o.revertedBy(texts):
			kind = Revert
			// 되돌린 커밋이 파일을 지웠으면 그 줄도 바뀐 줄이다.
			for _, l := range lost {
				for n := l.Lines.StartLine; n <= l.Lines.EndLine; n++ {
					hit[l.Lines.Path] = append(hit[l.Lines.Path], n)
				}
			}
		case len(hit) > 0 && fixSignal(in, title, pull.Labels):
			kind = Fix
		case len(hit) > 0:
			kind = SameLines
		}
		if kind != Revert {
			for _, l := range lost {
				l.Commit = sha
				out.Lost = append(out.Lost, l)
			}
		}
		if kind == "" {
			continue
		}
		at, err := r.commitTime(sha)
		if err != nil {
			return none, err
		}
		c := Candidate{
			ID: candidateID(t.Repository, t.PRNumber, sha), Commit: sha, CommittedAt: at, PRNumber: pull.Number,
			Lines: ranges(hit), Kind: kind,
		}
		if in.Items != nil {
			c.CoveredBy, c.CoveredUnknown = overlapping(covered, c.Lines), slices.Clone(unknown)
		}
		out.Candidates = append(out.Candidates, c)
		if kind != SameLines {
			// 이력에서 머지 커밋과 창 안의 마지막 커밋 사이에 있으므로, 시계가 어긋나 커밋 시각이 창 밖이어도 창 안의 교정이다.
			if at.Before(mergedAt) {
				at = mergedAt
			} else if at.After(deadline) {
				at = deadline
			}
			fixes = append(fixes, at)
		}
		if kind == Revert {
			break // 되돌린 뒤의 변경은 이 PR의 줄이 아니다.
		}
	}

	corrected, _ := record.CorrectedWithin(mergedAt, fixes, now, window)
	switch {
	case corrected:
		out.Value = &corrected
	case !added:
		out.Undecidable = ReasonNoAddedLines
	case len(out.Lost) > 0:
		out.Undecidable = ReasonUntracked
	default:
		out.Value = &corrected
	}
	return out, nil
}

// before는 머지 직전 커밋이다.
func (r repo) before(sha, merge string) (string, error) {
	if sha == "" {
		out, err := r.git("rev-parse", "--verify", "--quiet", merge+"^1")
		if err != nil {
			return "", fmt.Errorf("머지 커밋의 부모가 없다: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	before, err := r.commit("before", sha)
	if err != nil {
		return "", err
	}
	ok, err := r.contains(merge, before)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("before가 머지 커밋의 조상이 아니다")
	}
	return before, nil
}

// trackedLine은 PR이 넣은 줄 하나다. orig는 머지 커밋의 줄 번호, cur는 지금 보는 커밋의 줄 번호다.
type trackedLine struct{ orig, cur int }

type trackedFile struct {
	origPath, path string
	lines          []trackedLine // cur 오름차순
}

// follower는 따라가는 줄과 PR이 바꾼 파일이다.
type follower struct {
	files   []*trackedFile
	changed map[string]bool // PR이 바꾼 경로. 뒤의 이름 바꿈도 더한다
}

func (w follower) touches(cs []change) bool {
	return slices.ContainsFunc(cs, func(c change) bool { return w.changed[c.old] || w.changed[c.path] })
}

// follow는 before..merge가 넣은 줄을 모은다.
func (r repo) follow(before, merge string) (follower, error) {
	w := follower{changed: map[string]bool{}}
	cs, err := r.changes(before, merge)
	if err != nil {
		return w, err
	}
	for i, c := range cs {
		w.changed[c.old], w.changed[c.path] = true, true
		if c.status == 'D' {
			continue
		}
		added, err := r.addedLines(before, merge, c)
		if err != nil {
			return w, fmt.Errorf("PR이 바꾼 파일 %d번째의 추가 줄 읽기 실패: %w", i+1, err)
		}
		if len(added) > 0 {
			w.files = append(w.files, &trackedFile{origPath: c.path, path: c.path, lines: added})
		}
	}
	return w, nil
}

func (r repo) addedLines(before, merge string, c change) ([]trackedLine, error) {
	newBlob, _, err := r.blob(merge, c.path)
	if err != nil || newBlob == "" {
		return nil, err
	}
	var oldBlob string
	if c.status != 'A' {
		if oldBlob, _, err = r.blob(before, c.old); err != nil {
			return nil, err
		}
	}
	var out []trackedLine
	add := func(from, n int) {
		for i := from; i < from+n; i++ {
			out = append(out, trackedLine{orig: i, cur: i})
		}
	}
	switch oldBlob {
	case newBlob:
	case "":
		lines, err := r.lines(newBlob)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.ContainsRune(l, 0) }) {
			add(1, len(lines))
		}
	default:
		hs, err := r.hunks(oldBlob, newBlob)
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			add(h.newStart, h.newLen)
		}
	}
	return out, nil
}

// step은 parent에서 sha까지 따라가는 줄을 옮긴다. hit은 바뀐 줄(머지 커밋 기준 경로별 줄 번호),
// lost는 더 따라갈 수 없는 줄(Commit은 비움)이다. 둘 중 하나에 든 줄은 그 뒤로 따라가지 않는다.
// 끼워 넣은 줄의 앞뒤 줄은 hit에 들지만 그대로 남으므로 계속 따라간다.
func (r repo) step(w *follower, parent, sha string, cs []change) (hit map[string][]int, lost []Lost, err error) {
	hit = map[string][]int{}
	for _, c := range cs {
		if w.changed[c.old] {
			w.changed[c.path] = true
		}
	}
	for _, f := range w.files {
		i := slices.IndexFunc(cs, func(c change) bool { return c.old == f.path })
		if i < 0 || len(f.lines) == 0 {
			continue
		}
		drop := func(reason Reason, lines []trackedLine) {
			var n []int
			for _, l := range lines {
				n = append(n, l.orig)
			}
			for _, l := range ranges(map[string][]int{f.origPath: n}) {
				lost = append(lost, Lost{Lines: l, Reason: reason})
			}
		}
		dropAll := func(reason Reason) {
			drop(reason, f.lines)
			f.lines = nil
		}
		if cs[i].status == 'D' {
			dropAll(ReasonFileDeleted)
			continue
		}
		oldBlob, _, err := r.blob(parent, f.path)
		if err != nil {
			return nil, nil, err
		}
		f.path = cs[i].path
		newBlob, _, err := r.blob(sha, f.path)
		if err != nil {
			return nil, nil, err
		}
		if newBlob == "" {
			dropAll(ReasonNotRegular)
			continue
		}
		if newBlob == oldBlob {
			continue
		}
		hs, err := r.hunks(oldBlob, newBlob)
		if err != nil {
			return nil, nil, err
		}
		if len(hs) == 0 {
			dropAll(ReasonBinary)
			continue
		}
		old, err := r.lines(oldBlob)
		if err != nil {
			return nil, nil, err
		}

		for _, h := range hs {
			if h.oldLen != 0 {
				continue
			}
			j := slices.IndexFunc(f.lines, func(l trackedLine) bool { return l.cur == h.oldStart })
			if j >= 0 && j+1 < len(f.lines) && f.lines[j+1].cur == h.oldStart+1 {
				hit[f.origPath] = append(hit[f.origPath], f.lines[j].orig, f.lines[j+1].orig)
			}
		}
		var kept, run []trackedLine // run은 잇달아 지워진 줄
		flush := func() {
			if len(run) == 0 {
				return
			}
			if reappears(hs, old[run[0].cur-1:run[len(run)-1].cur]) {
				drop(ReasonMoved, run)
			} else {
				for _, l := range run {
					hit[f.origPath] = append(hit[f.origPath], l.orig)
				}
			}
			run = nil
		}
		for _, l := range f.lines {
			removed := slices.ContainsFunc(hs, func(h hunk) bool {
				return h.oldLen > 0 && l.cur >= h.oldStart && l.cur < h.oldStart+h.oldLen
			})
			if !removed || (len(run) > 0 && l.cur != run[len(run)-1].cur+1) {
				flush()
			}
			if removed {
				run = append(run, l)
			} else {
				kept = append(kept, trackedLine{orig: l.orig, cur: shift(hs, l.cur)})
			}
		}
		flush()
		f.lines = kept
	}
	return hit, lost, nil
}

// ranges는 경로별 줄 번호를 경로, 줄 순서의 범위로 묶는다.
func ranges(byPath map[string][]int) []Lines {
	out := []Lines{}
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		n := slices.Clone(byPath[path])
		slices.Sort(n)
		for i, line := range slices.Compact(n) {
			if i > 0 && line == out[len(out)-1].EndLine+1 {
				out[len(out)-1].EndLine = line
				continue
			}
			out = append(out, Lines{Path: path, StartLine: line, EndLine: line})
		}
	}
	return out
}

// original은 되돌림 표시를 대조할 PR의 값이다.
type original struct {
	repository string
	number     int
	commits    []string // before..merge
	titles     []string // PR 제목과 머지 커밋 제목. 끝의 (#번호)는 뗀다
}

var (
	revertsCommit = regexp.MustCompile(`(?i:reverts) commit ([0-9a-f]{7,64})\b`)
	revertsPR     = regexp.MustCompile(`(?m)^(?i:reverts) ([\w.-]+/[\w.-]+)#(\d+)\b`)
	revertTitle   = regexp.MustCompile(`^(?i:revert) "(.*)"$`)
	prSuffix      = regexp.MustCompile(` \(#\d+\)$`)
)

func (r repo) original(t Target, before, merge string, pulls []Pull) (original, error) {
	o := original{repository: t.Repository, number: t.PRNumber}
	var err error
	if o.commits, _, err = r.messages(before, merge); err != nil {
		return o, err
	}
	subject, err := r.subject(merge)
	if err != nil {
		return o, err
	}
	o.titles = []string{prSuffix.ReplaceAllString(subject, "")}
	for _, p := range pulls {
		if p.Number == t.PRNumber {
			o.titles = append(o.titles, prSuffix.ReplaceAllString(p.Title, ""))
		}
	}
	return o, nil
}

// revertedBy는 texts(커밋 메시지, PR 제목과 본문) 중 하나에 이 PR을 되돌린다는 표시가 있는지 본다.
func (o original) revertedBy(texts []string) bool {
	for _, text := range texts {
		for _, m := range revertsCommit.FindAllStringSubmatch(text, -1) {
			if slices.ContainsFunc(o.commits, func(c string) bool { return strings.HasPrefix(c, m[1]) }) {
				return true
			}
		}
		for _, m := range revertsPR.FindAllStringSubmatch(text, -1) {
			if m[1] == o.repository && m[2] == strconv.Itoa(o.number) {
				return true
			}
		}
		title, _, _ := strings.Cut(text, "\n")
		title = prSuffix.ReplaceAllString(strings.TrimSuffix(title, "\r"), "")
		if m := revertTitle.FindStringSubmatch(title); m != nil &&
			slices.Contains(o.titles, prSuffix.ReplaceAllString(m[1], "")) {
			return true
		}
	}
	return false
}

func fixSignal(in FollowupInput, title string, labels []string) bool {
	return slices.ContainsFunc(in.FixTitles, func(re *regexp.Regexp) bool { return re.MatchString(title) }) ||
		slices.ContainsFunc(labels, func(l string) bool { return slices.Contains(in.FixLabels, l) })
}

// findingsAt은 지적 자리를 머지 커밋의 줄로 옮긴다. 옮길 수 없거나 남은 줄이 없는 지적은 뺀다.
// 리뷰한 커밋이 저장소에 없는 지적은 자리를 알 수 없으므로 unknown에 id 순서로 담는다.
func (r repo) findingsAt(items []Item, merge string) (at map[string]span, unknown []string, err error) {
	at, unknown = map[string]span{}, []string{}
	for i, it := range items {
		_, s, reason, err := r.sinceReview(it, merge)
		if err != nil {
			return nil, nil, fmt.Errorf("지적 %d번째의 자리 찾기 실패: %w", i+1, err)
		}
		switch {
		case reason == ReasonCommitMissing:
			unknown = append(unknown, it.ID)
		case reason == "" && s.start > 0:
			at[it.ID] = s
		}
	}
	slices.Sort(unknown)
	return at, unknown, nil
}

// overlapping은 lines와 한 줄 이상 겹치는 지적 id를 id 순서로 준다.
func overlapping(findings map[string]span, lines []Lines) []string {
	out := []string{}
	for _, id := range slices.Sorted(maps.Keys(findings)) {
		s := findings[id]
		if slices.ContainsFunc(lines, func(l Lines) bool {
			return l.Path == s.path && l.StartLine <= s.end && s.start <= l.EndLine
		}) {
			out = append(out, id)
		}
	}
	return out
}

// candidateID는 다시 채점해도 같은 후보 id다. 라벨이 이 값으로 후보를 가리킨다.
func candidateID(repository string, pr int, commit string) string {
	sum := sha256.Sum256([]byte(repository + "\n" + strconv.Itoa(pr) + "\n" + commit))
	return "miss-" + hex.EncodeToString(sum[:])[:16]
}
