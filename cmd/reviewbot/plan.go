package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/verify"
)

const planUsage = `       reviewbot plan --pr-dir <폴더> --pr <번호> --base-ref <브랜치> --base <SHA> --head <SHA>
                     --analysis-artifact <폴더> --analysis-digest <16진 64자> --rules <폴더> --out <폴더>`

const (
	maxAPIBytes    = 100 << 20 // gh api 응답 파일 하나
	maxListedPaths = 20
	maxPathShown   = 200
	// reviewEvent는 리뷰 생성 API의 event다. 승인·변경 요청을 하지 않으려고 상수로 둔다.
	reviewEvent = "COMMENT"
	botLogin    = "github-actions[bot]"
	// 지적 댓글에서 모델이 쓴 본문을 감싸는 표식.
	bodyStart    = "<!-- reviewbot:body -->"
	bodyEnd      = "<!-- /reviewbot:body -->"
	questionLead = "확신이 낮은 지적입니다. 아래 내용이 이 변경에 해당하나요?"
	// 미검증 질문의 첫 줄. 확신이 낮아도 이 문구를 쓴다.
	unverifiedLead = "근거를 확인하지 못한 지적입니다. 아래 내용이 이 변경에 해당하나요?"
)

// 게시 행동.
const (
	actionNone        = "none"
	actionHumanReview = "human_review"
	actionFindings    = "findings"
	// 표시할 지적은 없지만 테스트로 반증해 뺀 지적이 있다. 꾸민 테스트 로그로 지적을 숨긴 것이 드러나게 개수만 표시한다.
	actionRefutedOnly = "refuted_only"
)

// 판정 이유.
const (
	reasonClosed          = "closed"
	reasonStale           = "stale"
	reasonRuleFiles       = "rule_files_changed"
	reasonFilesTruncated  = "files_truncated"
	reasonDiffUnavailable = "diff_unavailable"
	reasonNoAnalysis      = "no_analysis"
	reasonNoFindings      = "no_findings"
	reasonRefuted         = policy.ReasonRefutedByTest
	reasonOK              = "ok"
)

// gradeNames는 댓글에 적는 등급 이름이다. 반증된 지적은 게시하지 않는다.
var gradeNames = map[verify.Grade]string{
	verify.ConfirmedByTest:   "테스트로 확인",
	verify.ConfirmedBySource: "소스로만 확인",
	verify.Unverified:        "미검증",
}

type planArgs struct {
	prDir, baseRef, base, head, analysisDir, digest string
	pr                                              int
	rules                                           policy.Rules
}

type planResult struct {
	Version       int                    `json:"version"`
	Action        string                 `json:"action"`
	Reason        string                 `json:"reason"`
	Audience      policy.Audience        `json:"audience"`
	Post          bool                   `json:"post"`
	Result        bool                   `json:"result"` // result.json을 만들었는지
	AlreadyPosted bool                   `json:"already_posted"`
	Accepted      int                    `json:"accepted"`
	Questions     int                    `json:"questions"`          // accepted 중 질문형
	Withheld      map[string]int         `json:"withheld,omitempty"` // 이유별로 뺀 지적 수
	Grades        map[verify.Grade]int   `json:"grades,omitempty"`   // accepted의 등급별 수
	Rejected      map[finding.Reason]int `json:"rejected"`
}

// findingResult는 result.json이다. 분석 결과를 검사했을 때만 만든다.
type findingResult struct {
	Version     int                `json:"version"`
	ReviewSHA   string             `json:"review_sha"`
	RuleVersion string             `json:"rule_version"`
	Accepted    []policy.Item      `json:"accepted"`
	Withheld    []policy.Withheld  `json:"withheld"` // 규칙으로 뺀 지적
	Rejected    []finding.Rejected `json:"rejected"`
}

// review는 리뷰 생성 API의 요청 본문이다.
type review struct {
	CommitID string          `json:"commit_id"`
	Event    string          `json:"event"`
	Body     string          `json:"body"`
	Comments []reviewComment `json:"comments,omitempty"`
}

type reviewComment struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
	StartSide string `json:"start_side,omitempty"`
	Line      int    `json:"line"`
	Side      string `json:"side"`
	Body      string `json:"body"`
}

// GitHub API 응답에서 쓰는 필드만 읽는다.
type apiPull struct {
	State string `json:"state"`
	Head  struct {
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	ChangedFiles *int `json:"changed_files"`
}

type apiFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
}

type apiReview struct {
	User struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Body string `json:"body"`
}

// runPlan은 게시할지, 무엇을 게시할지 정한다. 네트워크를 쓰지 않는다.
func runPlan(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("plan", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var a planArgs
	fl.StringVar(&a.prDir, "pr-dir", "", "fetch-pr.sh 출력 폴더")
	fl.IntVar(&a.pr, "pr", 0, "PR 번호")
	fl.StringVar(&a.baseRef, "base-ref", "", "base 브랜치")
	fl.StringVar(&a.base, "base", "", "기준 커밋")
	fl.StringVar(&a.head, "head", "", "PR head 커밋")
	fl.StringVar(&a.analysisDir, "analysis-artifact", "", "analyze job artifact 폴더")
	fl.StringVar(&a.digest, "analysis-digest", "", "analyze job이 알려 준 artifact SHA-256")
	rulesDir := fl.String("rules", "", "규칙 파일 폴더")
	out := fl.String("out", "", "출력 폴더")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	// --analysis-digest는 분석이 실패하면 빈 값으로 온다.
	if fl.NArg() > 0 || a.prDir == "" || a.pr < 1 || a.baseRef == "" || !shaRe.MatchString(a.base) ||
		!shaRe.MatchString(a.head) || a.analysisDir == "" || *rulesDir == "" || *out == "" {
		say(stderr, usage)
		return exitUsage
	}

	// 규칙은 다른 입력보다 먼저 읽는다. 규칙이 틀리면 PR 상태와 관계없이 실패한다.
	rules, err := policy.Load(*rulesDir)
	if err != nil {
		say(stderr, err)
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return exitUsage
		}
		return exitInput
	}
	a.rules = rules

	res, rv, judged, code, err := decide(a)
	if err != nil {
		say(stderr, err)
		return code
	}
	files := map[string][]byte{"summary.md": []byte(summary(res))}
	docs := map[string]any{"plan.json": res}
	if res.Post {
		docs["review.json"] = rv
	}
	if res.Result {
		docs["result.json"] = judged
	}
	if (res.Action == actionFindings || res.Action == actionRefutedOnly) && res.Audience == policy.AudienceAuthor {
		files["author.md"] = []byte(authorSummary(judged.Accepted, countLine(res), a.pr))
	}
	for name, v := range docs {
		if files[name], err = encodeJSON(v); err != nil {
			say(stderr, err)
			return exitUsage
		}
	}
	if err := writeDirAtomic(*out, files); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// decide는 판정 표를 위에서부터 보고 처음 맞는 줄을 고른다. 오류일 때만 code가 의미를 갖는다.
func decide(a planArgs) (res planResult, rv review, judged findingResult, code int, err error) {
	res = planResult{Version: 1, Action: actionNone, Audience: a.rules.Audience(), Rejected: map[finding.Reason]int{}}
	rv = review{CommitID: a.head, Event: reviewEvent}

	var pull apiPull
	if code, err = readAPI(a.prDir, "pull.json", &pull); err != nil {
		return res, rv, judged, code, err
	}
	if pull.State == "" || pull.ChangedFiles == nil {
		return res, rv, judged, exitInput, errors.New("pull.json에 state나 changed_files가 없다")
	}
	if pull.State != "open" {
		res.Reason = reasonClosed
		return res, rv, judged, exitOK, nil
	}
	if pull.Head.SHA != a.head || pull.Base.Ref != a.baseRef {
		res.Reason = reasonStale
		return res, rv, judged, exitOK, nil
	}

	var pages [][]apiFile
	if code, err = readAPI(a.prDir, "files.json", &pages); err != nil {
		return res, rv, judged, code, err
	}
	files := slices.Concat(pages...)
	var reviewPages [][]apiReview
	if code, err = readAPI(a.prDir, "reviews.json", &reviewPages); err != nil {
		return res, rv, judged, code, err
	}
	reviews := slices.Concat(reviewPages...)
	var commentPages [][]apiComment
	if code, err = readAPI(a.prDir, "comments.json", &commentPages); err != nil {
		return res, rv, judged, code, err
	}

	diffPath := filepath.Join(a.prDir, "pr.diff")
	_, diffErr := os.Stat(diffPath)
	if diffErr != nil && !errors.Is(diffErr, fs.ErrNotExist) {
		return res, rv, judged, exitUsage, diffErr
	}

	changed := changedRuleFiles(files)
	switch {
	case len(changed) > 0:
		res.Action, res.Reason = actionHumanReview, reasonRuleFiles
	case len(files) < *pull.ChangedFiles:
		res.Action, res.Reason = actionHumanReview, reasonFilesTruncated
	case diffErr != nil:
		res.Action, res.Reason = actionHumanReview, reasonDiffUnavailable
	}
	analyzed, err := exists(a.analysisDir)
	if err != nil {
		return res, rv, judged, exitUsage, err
	}
	if res.Action == actionHumanReview {
		// 분석 artifact는 열지 않는다. 분석이 깨져도 사람 검토 표시는 붙는다.
		rv.Body = humanReviewBody(a, res.Reason, changed, analyzed)
		markPosted(&res, reviews, marker(res.Action, a.head))
		return res, rv, judged, exitOK, nil
	}

	if !analyzed {
		res.Reason = reasonNoAnalysis
		return res, rv, judged, exitOK, nil
	}
	result, verdicts, code, err := validateAnalysis(a, diffPath)
	if err != nil {
		return res, rv, judged, code, err
	}
	for _, r := range result.Rejected {
		for _, reason := range r.Reasons {
			res.Rejected[reason]++
		}
	}
	items, refuted := grade(a.rules, result.Accepted, verdicts)
	sortItems(items)
	items, withheld := dropDuplicates(a.rules, items, commentTargets(slices.Concat(commentPages...), a.head))
	withheld = append(refuted, withheld...)
	for _, w := range withheld {
		if res.Withheld == nil {
			res.Withheld = map[string]int{}
		}
		res.Withheld[w.Reason]++
	}
	for _, it := range items {
		if it.Form == policy.Question {
			res.Questions++
		}
		if res.Grades == nil {
			res.Grades = map[verify.Grade]int{}
		}
		res.Grades[it.Grade]++
	}
	res.Accepted, res.Result = len(items), true
	judged = findingResult{
		Version: 1, ReviewSHA: a.head, RuleVersion: a.rules.Version(),
		Accepted: items, Withheld: withheld, Rejected: result.Rejected,
	}
	switch {
	case len(items) > 0:
		res.Action, res.Reason = actionFindings, reasonOK
	case len(refuted) > 0:
		res.Action, res.Reason = actionRefutedOnly, reasonRefuted
	default:
		res.Reason = reasonNoFindings
		return res, rv, judged, exitOK, nil
	}
	// 작성자용 표시는 PR에 아무것도 남기지 않는다. 지적과 개수는 author.md로만 나간다.
	if res.Audience == policy.AudienceAuthor {
		return res, rv, judged, exitOK, nil
	}
	rv.Body = marker(res.Action, a.head) + "\n" + countLine(res)
	rv.Comments = comments(items)
	markPosted(&res, reviews, marker(res.Action, a.head))
	return res, rv, judged, exitOK, nil
}

// countLine은 지적과 제외의 개수를 적은 한 줄이다.
func countLine(res planResult) string {
	count := fmt.Sprintf("자동 리뷰 지적 %d건", res.Accepted)
	if res.Questions > 0 {
		count += fmt.Sprintf("(질문 %d건 포함)", res.Questions)
	}
	var excluded []string
	if n := res.Withheld[policy.ReasonDuplicate]; n > 0 {
		excluded = append(excluded, fmt.Sprintf("중복 %d건", n))
	}
	if n := res.Withheld[policy.ReasonRefutedByTest]; n > 0 {
		excluded = append(excluded, fmt.Sprintf("테스트로 반증 %d건", n))
	}
	if len(excluded) > 0 {
		count += ". 제외: " + strings.Join(excluded, ", ")
	}
	return count
}

// grade는 지적에 규칙과 등급을 적용한다. 반증된 지적은 따로 돌려주고, 판정이 없는 지적은 미검증이다.
// verdicts.json의 반례는 모델이 쓴 글이라 다시 무력화한다. 미검증 질문과 반증 기록에만 싣는다.
func grade(r policy.Rules, found []finding.Finding, verdicts map[string]verify.Verdict) ([]policy.Item, []policy.Withheld) {
	items, refuted := make([]policy.Item, 0, len(found)), []policy.Withheld{}
	for _, f := range found {
		v, ok := verdicts[f.ID]
		if !ok {
			v = verify.Skip(f.ID, verify.ReasonNoVerdict)
		}
		reason := v.Reason
		if v.Grade != verify.Unverified {
			reason = ""
		}
		it := r.Apply(f).Graded(v.Grade, reason)
		if v.Grade == verify.Unverified || v.Grade == verify.RefutedByTest {
			if c, _ := finding.Sanitize(v.Counterexample); c != "" && len(c) <= verify.MaxCounterexampleBytes {
				it.Counterexample = c
			}
		}
		if v.Grade == verify.RefutedByTest {
			refuted = append(refuted, policy.Withheld{Item: it, Reason: policy.ReasonRefutedByTest})
			continue
		}
		items = append(items, it)
	}
	return items, refuted
}

// dropDuplicates는 기존 댓글이나 앞서 남긴 지적과 겹치는 지적을 뺀다.
// items가 표시 순서라 한 실행 안에서는 앞의 것이 남는다.
func dropDuplicates(r policy.Rules, items []policy.Item, targets []policy.Target) ([]policy.Item, []policy.Withheld) {
	kept, withheld := []policy.Item{}, []policy.Withheld{}
	for _, it := range items {
		if ref, similarity, dup := r.DuplicateOf(it, targets); dup {
			withheld = append(withheld, policy.Withheld{
				Item: it, Reason: policy.ReasonDuplicate, DuplicateOf: ref, Similarity: similarity,
			})
			continue
		}
		kept = append(kept, it)
		targets = append(targets, policy.Target{
			Ref: "finding:" + it.ID, Path: it.Path, Start: it.StartLine, End: it.EndLine, Body: it.Body,
		})
	}
	return kept, withheld
}

// validateAnalysis는 digest와 meta.json을 대조하고 지적을 GitHub의 diff로 다시 검사한다.
// analyze가 만든 diff는 믿지 않는다.
func validateAnalysis(a planArgs, diffPath string) (finding.Result, map[string]verify.Verdict, int, error) {
	var none finding.Result
	files, digest, err := readArtifact(a.analysisDir, []string{"meta.json", "findings.json", "verdicts.json"}, maxFindingsBytes)
	if err != nil {
		return none, nil, exitInput, fmt.Errorf("분석 artifact: %w", err)
	}
	if digest != a.digest {
		return none, nil, exitInput, errors.New("분석 artifact의 digest가 analyze job의 출력과 다르다")
	}
	var meta contextMeta
	if err := decodeStrict(files["meta.json"], &meta); err != nil {
		return none, nil, exitInput, errors.New("meta.json을 해석할 수 없다")
	}
	if meta.PR != a.pr || meta.BaseSHA != a.base || meta.HeadSHA != a.head {
		return none, nil, exitInput, errors.New("meta.json의 PR·커밋이 이 실행과 다르다")
	}
	verdicts, err := decodeVerdicts(files["verdicts.json"], a.head)
	if err != nil {
		return none, nil, exitInput, err
	}
	diffData, code, err := readLimited(diffPath, maxDiffBytes)
	if err != nil {
		return none, nil, code, err
	}
	d, err := finding.ParseDiff(bytes.NewReader(diffData))
	if err != nil {
		return none, nil, exitInput, errors.New("pr.diff를 해석할 수 없다")
	}
	f, err := finding.DecodeFile(bytes.NewReader(files["findings.json"]))
	if err != nil {
		return none, nil, exitInput, errors.New("findings.json을 해석할 수 없다")
	}
	return finding.Validate(d, f), verdicts, exitOK, nil
}

// decodeVerdicts는 verdicts.json을 id별 판정으로 읽는다. 지적 하나에 판정이 둘이면 거부한다.
// 여러 판정을 합치거나 표를 세지 않는다.
func decodeVerdicts(data []byte, head string) (map[string]verify.Verdict, error) {
	var file verdictsFile
	if err := decodeStrict(data, &file); err != nil || file.Version != 1 {
		return nil, errors.New("verdicts.json을 해석할 수 없다")
	}
	if file.HeadSHA != head {
		return nil, errors.New("verdicts.json의 커밋이 이 실행과 다르다")
	}
	out := make(map[string]verify.Verdict, len(file.Verdicts))
	for _, v := range file.Verdicts {
		if !slices.Contains(verify.Grades, v.Grade) {
			return nil, errors.New("verdicts.json에 모르는 등급이 있다")
		}
		if _, dup := out[v.ID]; dup {
			return nil, errors.New("verdicts.json에 같은 id가 둘이다")
		}
		out[v.ID] = v
	}
	return out, nil
}

func readAPI(dir, name string, v any) (int, error) {
	data, code, err := readLimited(filepath.Join(dir, name), maxAPIBytes)
	if err != nil {
		return code, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return exitInput, fmt.Errorf("%s을 해석할 수 없다", name)
	}
	return exitOK, nil
}

func exists(p string) (bool, error) {
	_, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// changedRuleFiles는 바뀐 규칙 파일의 경로를 정렬해 돌려준다. 이름을 바꿔 목록에서 빼는 것도 잡는다.
func changedRuleFiles(files []apiFile) []string {
	var out []string
	for _, f := range files {
		for _, p := range []string{f.Filename, f.PreviousFilename} {
			if p != "" && isRuleFile(p) {
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func marker(kind, head string) string {
	return fmt.Sprintf("<!-- reviewbot:v1 kind=%s head=%s -->", kind, head)
}

// markPosted는 이 워크플로의 계정이 같은 표식의 리뷰를 이미 남겼는지 본다.
// 다른 사람이 표식을 베껴 써도 게시가 막히지 않는다.
func markPosted(res *planResult, reviews []apiReview, mark string) {
	res.AlreadyPosted = slices.ContainsFunc(reviews, func(r apiReview) bool {
		first, _, _ := strings.Cut(r.Body, "\n")
		return r.User.Login == botLogin && r.User.Type == "Bot" && strings.TrimSuffix(first, "\r") == mark
	})
	res.Post = !res.AlreadyPosted
}

func humanReviewBody(a planArgs, reason string, changed []string, analyzed bool) string {
	var b strings.Builder
	b.WriteString(marker(actionHumanReview, a.head) + "\n")
	b.WriteString("사람 검토 필요: 이 PR의 자동 리뷰 지적은 게시하지 않음\n\n")
	why := map[string]string{
		reasonRuleFiles:       "리뷰 규칙 파일 변경",
		reasonFilesTruncated:  "바뀐 파일이 많아 목록 전체를 확인할 수 없음",
		reasonDiffUnavailable: "diff가 GitHub 한도를 넘음",
	}
	b.WriteString("- 이유: " + why[reason])
	if reason == reasonRuleFiles {
		var shown []string
		for _, p := range changed[:min(len(changed), maxListedPaths)] {
			shown = append(shown, "`"+displayPath(p)+"`")
		}
		b.WriteString("\n- 바뀐 규칙 파일: " + strings.Join(shown, ", "))
		if n := len(changed) - len(shown); n > 0 {
			fmt.Fprintf(&b, " 외 %d개", n)
		}
	}
	if analyzed {
		fmt.Fprintf(&b, "\n- 분석에 쓴 규칙은 기준 커밋 %s의 내용. 결과는 이 실행의 artifact에 있음", a.base[:12])
	}
	return b.String()
}

// displayPath는 PR 작성자가 정한 경로를 코드 표시 안에 넣을 수 있게 바꾼다.
// 긴 경로가 리뷰 본문 한도를 넘겨 게시를 막지 못하게 자른다.
func displayPath(p string) string {
	p = strings.Map(func(r rune) rune {
		if r == '`' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, p)
	if len(p) > maxPathShown {
		cut := maxPathShown
		for cut > 0 && !utf8.RuneStart(p[cut]) {
			cut--
		}
		p = p[:cut] + "…"
	}
	out, _ := finding.Sanitize(p)
	return out
}

// sortItems는 표시 순서로 정렬한다. 지적이 질문보다 먼저이고, 그 안에서는 심각도 높은 순, 경로, 시작 줄이다.
func sortItems(items []policy.Item) {
	slices.SortStableFunc(items, func(a, b policy.Item) int {
		if a.Form != b.Form {
			if a.Form == policy.Statement {
				return -1
			}
			return 1
		}
		if d := b.Severity.Rank() - a.Severity.Rank(); d != 0 {
			return d
		}
		if d := strings.Compare(a.Path, b.Path); d != 0 {
			return d
		}
		return a.StartLine - b.StartLine
	})
}

// comments는 items 순서의 줄 댓글이다.
func comments(items []policy.Item) []reviewComment {
	out := make([]reviewComment, 0, len(items))
	for _, it := range items {
		c := reviewComment{Path: it.Path, Line: it.EndLine, Side: "RIGHT", Body: commentBody(it)}
		if it.StartLine != it.EndLine {
			c.StartLine, c.StartSide = it.StartLine, "RIGHT"
		}
		out = append(out, c)
	}
	return out
}

// commentBody는 지적 댓글 본문이다. 질문형은 심각도를 적지 않는다.
// 본문 표식은 Sanitize가 '<'를 바꾸므로 모델이 흉내 낼 수 없다.
func commentBody(it policy.Item) string {
	label, lead := labelAndLead(it)
	if lead != "" {
		lead += "\n\n"
	}
	body := fmt.Sprintf("<!-- reviewbot:finding id=%s -->\n**[%s] %s** (확신 %.2f)\n\n%s%s\n%s\n%s\n\n근거 줄: %s",
		it.ID, label, it.Category, it.Confidence, lead, bodyStart, it.Body, bodyEnd, evidenceList(it))
	body += "\n확인: " + gradeNames[it.Grade]
	if it.Counterexample != "" {
		body += "\n반례: " + it.Counterexample
	}
	return body
}

// labelAndLead는 지적 머리에 적는 이름과, 질문형이면 본문 앞에 두는 질문 문구다.
func labelAndLead(it policy.Item) (label, lead string) {
	if it.Form != policy.Question {
		return string(it.Severity), ""
	}
	if it.Grade == verify.Unverified {
		return "질문", unverifiedLead
	}
	return "질문", questionLead
}

func evidenceList(it policy.Item) string {
	lines := make([]string, len(it.EvidenceLines))
	for i, n := range it.EvidenceLines {
		lines[i] = fmt.Sprint(n)
	}
	return strings.Join(lines, ", ")
}

// summary는 실행 요약이다. 숫자와 코드만 담고 모델이나 PR이 쓴 글은 넣지 않는다.
func summary(r planResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### reviewbot\n\n- action: `%s`\n- reason: `%s`\n- post: %t\n- already_posted: %t\n- accepted: %d\n- questions: %d\n",
		r.Action, r.Reason, r.Post, r.AlreadyPosted, r.Accepted, r.Questions)
	for _, reason := range []string{policy.ReasonDuplicate, policy.ReasonRefutedByTest} {
		if n := r.Withheld[reason]; n > 0 {
			fmt.Fprintf(&b, "- withheld `%s`: %d\n", reason, n)
		}
	}
	for _, g := range verify.Grades {
		if n := r.Grades[g]; n > 0 {
			fmt.Fprintf(&b, "- grade `%s`: %d\n", g, n)
		}
	}
	reasons := make([]finding.Reason, 0, len(r.Rejected))
	for reason := range r.Rejected {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	for _, reason := range reasons {
		fmt.Fprintf(&b, "- rejected `%s`: %d\n", reason, r.Rejected[reason])
	}
	return b.String()
}
