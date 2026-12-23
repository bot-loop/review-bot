package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"time"

	"github.com/bot-loop/bot-record/record"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/score"
)

const maxPullsBytes = 50 << 20

// followupWindows는 --days가 받는 값이다.
var followupWindows = map[int]time.Duration{14: score.FollowupWindow, 30: record.Window30d, 90: record.Window90d}

// runFollowup은 머지 뒤 --days일 안의 되돌림·후속 수정 후보를 채점한다.
func runFollowup(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("score followup", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var t score.Target
	var in score.FollowupInput
	fl.StringVar(&t.Dir, "repo", ".", "git 저장소 경로")
	fl.StringVar(&t.Repository, "repository", "", "owner/name")
	fl.IntVar(&t.PRNumber, "pr", 0, "PR 번호")
	fl.StringVar(&t.MergeSHA, "merge-sha", "", "머지 커밋")
	fl.StringVar(&in.Ref, "ref", "", "머지한 브랜치")
	fl.StringVar(&in.Before, "before", "", "머지 직전 커밋(기본값: 머지 커밋의 첫째 부모)")
	days := fl.Int("days", 14, "머지 뒤 창의 일수(14, 30, 90)")
	rulesDir := fl.String("rules", "", "규칙 폴더(measure.yaml)")
	pullsPath := fl.String("pulls", "", "PR 목록 JSON(gh api --paginate --slurp)")
	findingsPath := fl.String("findings", "", "validate 결과 JSON(봇 지적)")
	reviewSHA := fl.String("review-sha", "", "봇이 리뷰한 커밋")
	outPath := fl.String("out", "", "결과 JSON 파일(없으면 stdout)")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	window, ok := followupWindows[*days]
	if !ok || fl.NArg() > 0 || t.Repository == "" || t.PRNumber <= 0 || t.MergeSHA == "" || in.Ref == "" ||
		*rulesDir == "" || (*findingsPath == "") != (*reviewSHA == "") {
		say(stderr, usage)
		return exitUsage
	}

	measure, err := policy.LoadMeasure(*rulesDir)
	if err != nil {
		say(stderr, err)
		if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
			return exitUsage
		}
		return exitInput
	}
	in.FixTitles, in.FixLabels = measure.Followup.FixTitles, measure.Followup.FixLabels

	if *pullsPath != "" {
		data, code, err := readLimited(*pullsPath, maxPullsBytes)
		if err != nil {
			say(stderr, err)
			return code
		}
		if in.Pulls, err = score.Pulls(bytes.NewReader(data)); err != nil {
			say(stderr, err)
			return exitInput
		}
	}
	if *findingsPath != "" {
		data, code, err := readLimited(*findingsPath, maxResultBytes)
		if err != nil {
			say(stderr, err)
			return code
		}
		items, err := score.BotItems(bytes.NewReader(data), *reviewSHA)
		if err != nil {
			say(stderr, err)
			return exitInput
		}
		// 지적이 0건이어도 입력은 있었으므로 covered_by는 null이 아니라 []이다.
		in.Items = append([]score.Item{}, items...)
	}

	rep, err := score.FollowUps(context.Background(), t, in, time.Now(), window)
	if err != nil {
		say(stderr, err)
		return exitInput
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		say(stderr, err)
		return exitUsage
	}
	if *outPath == "" {
		_, err = stdout.Write(buf.Bytes())
	} else {
		err = writeFileAtomic(*outPath, buf.Bytes())
	}
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}
