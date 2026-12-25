package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/runrecord"
)

const recordUsage = `       reviewbot record --bot-version <판> --trigger <human|schedule|interject|bot>
                        --status <success|failure|timeout|undecidable> --data-scope <internal|customer>
                        --repository <owner/name> --pr <번호> --review-sha <커밋>
                        --prompt-version <판> --rule-version <판>
                        [--provider <이름>] [--internal-providers <이름,...>] [--out <파일>]
       reviewbot record --model-runs <폴더> (--status, --prompt-version, --rule-version, --provider 없이 나머지는 위와 같음)`

// maxRunBytes는 run 파일 하나의 크기 한도다.
const maxRunBytes = 1 << 20

// runRecord는 실행 기록 한 줄을 남긴다. 검사에 실패하면 아무것도 쓰지 않고 실패로 끝낸다.
func runRecord(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("record", flag.ContinueOnError)
	var r runrecord.Run
	fl.StringVar(&r.BotVersion, "bot-version", "", "봇 배포판")
	fl.StringVar(&r.Trigger, "trigger", "", "호출 방식")
	fl.StringVar(&r.Status, "status", "", "실행 결과")
	fl.StringVar(&r.DataScope, "data-scope", "", "데이터 범위")
	fl.StringVar(&r.Repository, "repository", "", "리뷰한 저장소")
	fl.IntVar(&r.PRNumber, "pr", 0, "PR 번호")
	fl.StringVar(&r.ReviewSHA, "review-sha", "", "리뷰한 커밋")
	fl.StringVar(&r.PromptVersion, "prompt-version", "", "프롬프트 판")
	fl.StringVar(&r.RuleVersion, "rule-version", "", "규칙 판")
	fl.StringVar(&r.Provider, "provider", "", "모델 제공자(모델을 부르지 않았으면 생략)")
	internal := fl.String("internal-providers", "", "사내 모델 제공자(쉼표로 구분)")
	runsDir := fl.String("model-runs", "", "run 파일 폴더")
	outPath := fl.String("out", "out/spans.jsonl", "span JSON Lines 파일")
	stderr, ok := parseArgs(fl, args, stderr)
	if !ok {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *outPath == "" {
		say(stderr, usage)
		return exitUsage
	}
	if *internal != "" {
		r.InternalProviders = strings.Split(*internal, ",")
	}

	var line any
	var err error
	if *runsDir == "" {
		line, err = runrecord.Span(r)
	} else {
		// 같은 값을 두 군데서 받지 않는다.
		if r.Status != "" || r.PromptVersion != "" || r.RuleVersion != "" || r.Provider != "" {
			say(stderr, usage)
			return exitUsage
		}
		stages, code, readErr := readModelRuns(*runsDir)
		if readErr != nil {
			say(stderr, readErr)
			return code
		}
		line, err = runrecord.ModelRun(r, stages...)
	}
	if err != nil {
		say(stderr, "실행 기록 검사 실패:", err)
		return exitInput
	}
	if err := runrecord.Append(*outPath, line); err != nil {
		say(stderr, writeFailure(*outPath, err))
		return exitUsage
	}
	return exitOK
}

// readModelRuns는 finder.json과, 있으면 verifier.json을 읽는다.
func readModelRuns(dir string) ([]model.Run, int, error) {
	var out []model.Run
	for _, stage := range []string{stageFinder, stageVerifier} {
		name := stage + ".json"
		data, code, err := readLimited(filepath.Join(dir, name), maxRunBytes)
		if stage != stageFinder && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, code, err
		}
		var run model.Run
		if err := decodeStrict(data, &run); err != nil || run.Version != 1 {
			return nil, exitInput, fmt.Errorf("%s을 해석할 수 없다", name)
		}
		out = append(out, run)
	}
	return out, exitOK, nil
}
