package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/bot-loop/review-bot/policy"
)

const gateUsage = `       reviewbot gate --history <폴더> --run-id <실행 ID> --repo-dir <폴더> --pr <번호>
                     --base <SHA> --head <SHA> --rules <폴더> --out <폴더>`

// 재리뷰 판정 이유.
const (
	gateAlreadyReviewed = "already_reviewed"
	gateBaseMergeOnly   = "base_merge_only"
	gateRunLimit        = "run_limit"
	gateChanged         = "changed"
	gateFirstReview     = "first_review"
)

// maxBaseMerges는 리뷰한 커밋을 찾아 거슬러 가는 base 병합의 최대 수다.
const maxBaseMerges = 20

type gateResult struct {
	Version   int    `json:"version"`
	Run       bool   `json:"run"`
	Reason    string `json:"reason"`
	Runs      int    `json:"runs"`
	MaxRuns   int    `json:"max_runs"`
	CoveredBy string `json:"covered_by"`
}

// gh api --paginate --slurp로 받은 artifact 목록에서 쓰는 필드.
type apiArtifactPage struct {
	Artifacts *[]apiArtifact `json:"artifacts"`
}

type apiArtifact struct {
	Name        string `json:"name"`
	WorkflowRun *struct {
		ID               int64  `json:"id"`
		RepositoryID     int64  `json:"repository_id"`
		HeadRepositoryID int64  `json:"head_repository_id"`
		HeadSHA          string `json:"head_sha"`
	} `json:"workflow_run"`
}

// runGate는 이 head를 모델에게 다시 보낼지 정한다. 네트워크를 쓰지 않는다.
func runGate(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("gate", flag.ContinueOnError)
	history := fl.String("history", "", "record.json과 result.json이 든 폴더")
	runID := fl.Int64("run-id", 0, "지금 실행의 ID")
	repoDir := fl.String("repo-dir", "", "호출 저장소 clone")
	pr := fl.Int("pr", 0, "PR 번호")
	base := fl.String("base", "", "기준 커밋")
	head := fl.String("head", "", "PR head 커밋")
	rulesDir := fl.String("rules", "", "규칙 파일 폴더")
	out := fl.String("out", "", "출력 폴더")
	stderr, ok := parseArgs(fl, args, stderr)
	if !ok {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *history == "" || *runID < 1 || *repoDir == "" || *pr < 1 || !shaRe.MatchString(*base) ||
		!shaRe.MatchString(*head) || *rulesDir == "" || *out == "" {
		say(stderr, usage)
		return exitUsage
	}

	rules, err := policy.Load(*rulesDir)
	if err != nil {
		say(stderr, err)
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return exitUsage
		}
		return exitInput
	}
	records, code, err := readHistory(*history, "record.json", fmt.Sprintf("reviewbot-record-pr%d", *pr), *runID)
	if err != nil {
		say(stderr, err)
		return code
	}
	results, code, err := readHistory(*history, "result.json", fmt.Sprintf("reviewbot-result-pr%d", *pr), *runID)
	if err != nil {
		say(stderr, err)
		return code
	}
	runs := map[int64]bool{}
	for _, a := range records {
		runs[a.WorkflowRun.ID] = true
	}
	reviewed := map[string]bool{}
	for _, a := range results {
		reviewed[a.WorkflowRun.HeadSHA] = true
	}

	repo := gitRepo(*repoDir)
	for i, sha := range []string{*base, *head} {
		if _, err := repo.run("cat-file", "-e", sha+"^{commit}"); err != nil {
			say(stderr, "저장소에 커밋이 없다:", []string{"--base", "--head"}[i])
			return exitInput
		}
	}
	res, err := judge(repo, *base, *head, reviewed, len(runs), rules.MaxRunsPerPR())
	if err != nil {
		say(stderr, err)
		return exitInput
	}

	doc, err := encodeJSON(res)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	if err := writeDirAtomic(*out, map[string][]byte{"gate.json": doc, "summary.md": []byte(gateSummary(res))}); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// readHistory는 목록에서 이름이 같고 같은 저장소에서 올라온, 지금 실행이 아닌 artifact를 고른다.
func readHistory(dir, file, name string, runID int64) ([]apiArtifact, int, error) {
	var pages []apiArtifactPage
	if code, err := readAPI(dir, file, &pages); err != nil {
		return nil, code, err
	}
	var out []apiArtifact
	for _, p := range pages {
		if p.Artifacts == nil {
			return nil, exitInput, fmt.Errorf("%s에 artifacts가 없다", file)
		}
		out = append(out, *p.Artifacts...)
	}
	return slices.DeleteFunc(out, func(a apiArtifact) bool {
		r := a.WorkflowRun
		return a.Name != name || r == nil || r.RepositoryID != r.HeadRepositoryID || r.ID == runID
	}), exitOK, nil
}

// judge는 판정 표를 위에서부터 보고 처음 맞는 줄을 고른다.
func judge(repo gitRepo, base, head string, reviewed map[string]bool, runs, maxRuns int) (gateResult, error) {
	res := gateResult{Version: 1, Runs: runs, MaxRuns: maxRuns}
	if reviewed[head] {
		res.Reason, res.CoveredBy = gateAlreadyReviewed, head
		return res, nil
	}
	if len(reviewed) > 0 {
		covered, err := coveredByReviewed(repo, base, head, reviewed)
		if err != nil {
			return res, err
		}
		if covered != "" {
			res.Reason, res.CoveredBy = gateBaseMergeOnly, covered
			return res, nil
		}
	}
	if runs >= maxRuns {
		res.Reason = gateRunLimit
		return res, nil
	}
	res.Run, res.Reason = true, gateChanged
	if len(reviewed) == 0 {
		res.Reason = gateFirstReview
	}
	return res, nil
}

// coveredByReviewed는 head에서 첫째 부모를 따라 base 병합뿐인 커밋만 지나 리뷰한 커밋에 닿으면
// 그 커밋을, 아니면 빈 문자열을 돌려준다. push 하나만 보지 않는 이유는 앞 실행이 취소됐을 수 있어서다.
func coveredByReviewed(repo gitRepo, base, head string, reviewed map[string]bool) (string, error) {
	c := head
	for range maxBaseMerges {
		first, ok, err := repo.baseMergeOnly(base, c)
		if err != nil || !ok {
			return "", err
		}
		if reviewed[first] {
			return first, nil
		}
		c = first
	}
	return "", nil
}

// gateSummary는 실행 요약이다. 숫자와 코드만 담는다.
func gateSummary(r gateResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### reviewbot gate\n\n- run: %t\n- reason: `%s`\n- runs: %d\n- max_runs: %d\n", r.Run, r.Reason, r.Runs, r.MaxRuns)
	if r.CoveredBy != "" {
		fmt.Fprintf(&b, "- covered_by: `%.12s`\n", r.CoveredBy)
	}
	return b.String()
}
