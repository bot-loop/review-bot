package main

import (
	"flag"
	"io"
	"strings"

	"github.com/bot-loop/review-bot/runrecord"
)

const recordUsage = `       reviewbot record --bot-version <판> --trigger <human|schedule|interject|bot>
                        --status <success|failure|timeout|undecidable> --data-scope <internal|customer>
                        --repository <owner/name> --pr <번호> --review-sha <커밋>
                        --prompt-version <판> --rule-version <판>
                        [--provider <이름>] [--internal-providers <이름,...>] [--out <파일>]`

// runRecord는 실행 기록 한 줄을 남긴다. 검사에 실패하면 아무것도 쓰지 않고 실패로 끝낸다.
func runRecord(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var r runrecord.Run
	fs.StringVar(&r.BotVersion, "bot-version", "", "봇 배포판")
	fs.StringVar(&r.Trigger, "trigger", "", "호출 방식")
	fs.StringVar(&r.Status, "status", "", "실행 결과")
	fs.StringVar(&r.DataScope, "data-scope", "", "데이터 범위")
	fs.StringVar(&r.Repository, "repository", "", "리뷰한 저장소")
	fs.IntVar(&r.PRNumber, "pr", 0, "PR 번호")
	fs.StringVar(&r.ReviewSHA, "review-sha", "", "리뷰한 커밋")
	fs.StringVar(&r.PromptVersion, "prompt-version", "", "프롬프트 판")
	fs.StringVar(&r.RuleVersion, "rule-version", "", "규칙 판")
	fs.StringVar(&r.Provider, "provider", "", "모델 제공자(모델을 부르지 않았으면 생략)")
	internal := fs.String("internal-providers", "", "사내 모델 제공자(쉼표로 구분)")
	outPath := fs.String("out", "out/spans.jsonl", "span JSON Lines 파일")
	if err := fs.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fs.NArg() > 0 || *outPath == "" {
		say(stderr, usage)
		return exitUsage
	}
	if *internal != "" {
		r.InternalProviders = strings.Split(*internal, ",")
	}

	span, err := runrecord.Span(r)
	if err != nil {
		say(stderr, "실행 기록 검사 실패:", err)
		return exitInput
	}
	if err := runrecord.Append(*outPath, span); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}
