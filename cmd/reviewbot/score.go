package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"time"

	"github.com/bot-loop/review-bot/score"
)

const scoreUsage = `       reviewbot score merged --repository <owner/name> --pr <번호> --merge-sha <커밋>
                        [--findings <validate 결과> --review-sha <커밋>] [--comments <리뷰 댓글>]
                        [--repo <clone 경로>] [--out <파일>]
       reviewbot score outdated --ref <머지한 브랜치> (나머지는 score merged와 같음)
       reviewbot score followup --repository <owner/name> --pr <번호> --merge-sha <커밋> --ref <머지한 브랜치>
                        --rules <폴더> [--days <14|30|90>] [--before <커밋>] [--pulls <PR 목록>]
                        [--findings <validate 결과> --review-sha <커밋>] [--repo <clone 경로>] [--out <파일>]`

const (
	maxResultBytes   = 4 << 20
	maxCommentsBytes = 20 << 20
)

// runScore는 지적별 머지 전 반영(merged)이나 7일 Outdated(outdated)를 채점하고, followup은 runFollowup으로 넘긴다.
func runScore(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "followup" {
		return runFollowup(args[1:], stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "merged" && args[0] != "outdated") {
		say(stderr, usage)
		return exitUsage
	}
	mode := args[0]
	fs := flag.NewFlagSet("score "+mode, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var t score.Target
	fs.StringVar(&t.Dir, "repo", ".", "git 저장소 경로")
	fs.StringVar(&t.Repository, "repository", "", "owner/name")
	fs.IntVar(&t.PRNumber, "pr", 0, "PR 번호")
	fs.StringVar(&t.MergeSHA, "merge-sha", "", "머지 커밋")
	findingsPath := fs.String("findings", "", "validate 결과 JSON(봇 지적)")
	reviewSHA := fs.String("review-sha", "", "봇이 리뷰한 커밋")
	commentsPath := fs.String("comments", "", "PR 리뷰 댓글 JSON(사람 댓글)")
	outPath := fs.String("out", "", "결과 JSON 파일(없으면 stdout)")
	var ref string
	if mode == "outdated" {
		fs.StringVar(&ref, "ref", "", "머지한 브랜치")
	}
	if err := fs.Parse(args[1:]); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fs.NArg() > 0 || t.Repository == "" || t.PRNumber <= 0 || t.MergeSHA == "" ||
		(*findingsPath == "" && *commentsPath == "") || (*findingsPath == "") != (*reviewSHA == "") ||
		(mode == "outdated" && ref == "") {
		say(stderr, usage)
		return exitUsage
	}

	var items []score.Item
	if *findingsPath != "" {
		data, code, err := readLimited(*findingsPath, maxResultBytes)
		if err != nil {
			say(stderr, err)
			return code
		}
		bot, err := score.BotItems(bytes.NewReader(data), *reviewSHA)
		if err != nil {
			say(stderr, err)
			return exitInput
		}
		items = append(items, bot...)
	}
	if *commentsPath != "" {
		data, code, err := readLimited(*commentsPath, maxCommentsBytes)
		if err != nil {
			say(stderr, err)
			return code
		}
		human, err := score.HumanItems(bytes.NewReader(data))
		if err != nil {
			say(stderr, err)
			return exitInput
		}
		items = append(items, human...)
	}

	var rep score.Report
	var err error
	if mode == "merged" {
		rep, err = score.Applied(context.Background(), t, items)
	} else {
		rep, err = score.Outdated(context.Background(), t, ref, time.Now(), items)
	}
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
