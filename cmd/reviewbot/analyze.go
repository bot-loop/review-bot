package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/policy"
)

const analyzeUsage = `       MODEL_API_KEY=<키> reviewbot analyze --context <폴더> --provider <이름> --model <이름>
                        --rules <폴더> --prompt <파일> --out <파일> --run-out <파일>`

const (
	stageFinder    = "finder"
	modelKeyEnv    = "MODEL_API_KEY"
	maxPromptBytes = 1 << 20
	// JSON 이스케이프로 원문보다 길어진다.
	maxRulesFileBytes = 8 * maxRulesBytes
	maxMetaBytes      = 1 << 20
)

// bot.execution_status 값.
const (
	statusSuccess     = "success"
	statusFailure     = "failure"
	statusTimeout     = "timeout"
	statusUndecidable = "undecidable"
)

// run 파일의 reason 값.
const (
	runBadInput        = "bad_input"
	runDataScope       = "data_scope"
	runInputTooLarge   = "input_too_large"
	runNoAPIKey        = "no_api_key"
	runUnknownProvider = "unknown_provider"
	runCallFailed      = "call_failed"
	runTimeout         = "timeout"
	runTruncated       = "truncated"
	runOutputTooLarge  = "output_too_large"
	runNotJSON         = "not_json"
)

type analyzeArgs struct {
	contextDir, rulesDir, promptPath, provider, model string
}

// stageFailure는 모델 단계가 성공하지 못한 까닭이다. message는 stderr에 쓰는 글이라
// 모델·PR·제공자가 쓴 글을 넣지 않는다.
type stageFailure struct {
	status, reason string
	message        any // 고정 문구나 오류. 오류의 경로는 say가 뺀다
}

// runAnalyze는 모델을 한 번 불러 지적 파일을 만든다. 종료 코드가 2가 아니면 run 파일을 남긴다.
func runAnalyze(args []string, newClient clientFunc, stderr io.Writer) int {
	fl := flag.NewFlagSet("analyze", flag.ContinueOnError)
	var a analyzeArgs
	fl.StringVar(&a.contextDir, "context", "", "context 명령의 출력 폴더")
	fl.StringVar(&a.provider, "provider", "", "모델 제공자")
	fl.StringVar(&a.model, "model", "", "모델 이름")
	fl.StringVar(&a.rulesDir, "rules", "", "규칙 파일 폴더")
	fl.StringVar(&a.promptPath, "prompt", "", "프롬프트 파일")
	out := fl.String("out", "", "지적 JSON 파일")
	runOut := fl.String("run-out", "", "run 파일")
	stderr, ok := parseArgs(fl, args, stderr)
	if !ok {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || a.contextDir == "" || a.provider == "" || a.model == "" || a.rulesDir == "" ||
		a.promptPath == "" || *out == "" || *runOut == "" {
		say(stderr, usage)
		return exitUsage
	}

	run := model.Run{
		Version: 1, Stage: stageFinder, Status: statusSuccess,
		Provider: a.provider, RequestModel: a.model, StartedAt: time.Now().UTC(),
	}
	findings, failure, err := find(a, newClient, &run)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	run.EndedAt = time.Now().UTC()
	if failure != nil {
		run.Status, run.Reason = failure.status, failure.reason
	} else if err := writeFileAtomic(*out, findings); err != nil {
		say(stderr, err)
		return exitUsage
	}
	data, err := encodeJSON(run)
	if err == nil {
		err = writeFileAtomic(*runOut, data)
	}
	if err != nil {
		say(stderr, err)
		if failure == nil {
			_ = os.Remove(*out) // 이미 실패로 끝내는 중이라 정리 실패는 덧붙이지 않는다
		}
		return exitUsage
	}
	if failure != nil {
		say(stderr, "analyze 실패("+failure.reason+"):", failure.message)
		return exitInput
	}
	return exitOK
}

// find는 입력을 읽고 모델을 부른다. err는 종료 코드 2로 끝낼 파일 입출력 오류다.
func find(a analyzeArgs, newClient clientFunc, run *model.Run) ([]byte, *stageFailure, error) {
	stop := func(status, reason string, message any) ([]byte, *stageFailure, error) {
		return nil, &stageFailure{status: status, reason: reason, message: message}, nil
	}
	// badInput은 읽었지만 해석할 수 없는 입력이다.
	badInput := func(message any) ([]byte, *stageFailure, error) {
		return stop(statusFailure, runBadInput, message)
	}

	prompt, code, err := readLimited(a.promptPath, maxPromptBytes)
	if err != nil {
		if code == exitUsage {
			return nil, nil, err
		}
		return badInput(err)
	}
	run.PromptVersion = model.PromptVersion(prompt)
	rules, err := policy.Load(a.rulesDir)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return nil, nil, err
		}
		return badInput(err)
	}
	run.RuleVersion = rules.Version()
	limits := rules.Finder()

	// test.json은 읽지 않는다. 지적 모델은 규칙과 diff만 본다.
	files := map[string][]byte{}
	for name, limit := range map[string]int64{
		"meta.json": maxMetaBytes, "rules.json": maxRulesFileBytes, "review.diff": maxDiffBytes,
	} {
		data, code, err := readLimited(filepath.Join(a.contextDir, name), limit)
		if err != nil {
			if code == exitUsage {
				return nil, nil, err
			}
			return badInput(err)
		}
		files[name] = data
	}
	var meta contextMeta
	if err := decodeStrict(files["meta.json"], &meta); err != nil {
		return badInput("meta.json을 해석할 수 없다")
	}
	if meta.DataScope != "internal" {
		return stop(statusFailure, runDataScope, "data_scope가 internal이 아니라 모델을 부르지 않는다")
	}
	var base rulesFile
	if err := decodeStrict(files["rules.json"], &base); err != nil {
		return badInput("rules.json을 해석할 수 없다")
	}

	req := model.Request{
		Model: a.model, System: string(prompt), User: modelInput(base.Rules, files["review.diff"]),
		MaxOutputTokens: limits.MaxOutputTokens,
	}
	if failure := inputLimit(req, limits); failure != nil {
		return nil, failure, nil
	}
	key := os.Getenv(modelKeyEnv)
	if key == "" {
		return stop(statusFailure, runNoAPIKey, modelKeyEnv+"가 비어 있다")
	}
	client, err := newClient(a.provider, key)
	if err != nil {
		return stop(statusFailure, runUnknownProvider, "모델 제공자를 쓸 수 없다")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(limits.TimeoutSeconds)*time.Second)
	defer cancel()
	reply, failure := callModel(ctx, client, req, maxFindingsBytes, run)
	if failure != nil {
		return nil, failure, nil
	}
	text, _, failure := parseReply(reply)
	if failure != nil {
		return nil, failure, nil
	}
	return []byte(text), nil, nil
}

// inputLimit은 입력이 한도를 넘으면 실패다. 일부만 보내지 않는다. 앞부분만 본 결과를 전체 리뷰로 읽게 된다.
func inputLimit(req model.Request, limits policy.Finder) *stageFailure {
	if len(req.System)+len(req.User) <= limits.MaxInputBytes {
		return nil
	}
	return &stageFailure{
		status: statusFailure, reason: runInputTooLarge,
		message: fmt.Sprintf("입력이 한도(%d바이트)를 넘었다", limits.MaxInputBytes),
	}
}

// callModel은 모델을 한 번 부르고 run에 토큰, 비용, 응답 모델을 채운다.
// 시간 초과, 호출 오류, 잘림, maxBytes 초과는 stageFailure로 돌려준다.
func callModel(ctx context.Context, client model.Client, req model.Request, maxBytes int, run *model.Run) (string, *stageFailure) {
	stop := func(status, reason string, message any) (string, *stageFailure) {
		return "", &stageFailure{status: status, reason: reason, message: message}
	}
	run.Calls = 1
	resp, err := client.Generate(ctx, req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return stop(statusTimeout, runTimeout, "모델 호출이 시간 제한을 넘었다")
		}
		// 제공자의 오류 글은 옮기지 않는다.
		return stop(statusFailure, runCallFailed, "모델 호출에 실패했다")
	}
	run.ResponseModel, run.InputTokens, run.OutputTokens, run.CostUSD = resp.Model, resp.InputTokens, resp.OutputTokens, resp.CostUSD

	if resp.Truncated {
		return stop(statusUndecidable, runTruncated, "응답이 출력 한도에서 잘렸다")
	}
	if len(resp.Text) > maxBytes {
		return stop(statusUndecidable, runOutputTooLarge, "응답이 크기 한도를 넘었다")
	}
	return resp.Text, nil
}

// parseReply는 지적 모델의 응답에서 앞뒤 공백을 떼고 지적 파일로 해석한다.
func parseReply(reply string) (string, finding.File, *stageFailure) {
	text := strings.TrimSpace(reply)
	file, err := finding.DecodeFile(strings.NewReader(text))
	if err != nil {
		return "", finding.File{}, &stageFailure{
			status: statusUndecidable, reason: runNotJSON, message: `응답이 {"findings":[…]} JSON이 아니다`,
		}
	}
	return text, file, nil
}

// modelInput은 base의 규칙 파일과 diff를 구간으로 나눠 잇는다.
func modelInput(rules []rule, diff []byte) string {
	var b strings.Builder
	for _, r := range rules {
		writeSection(&b, fmt.Sprintf("rules %q", r.Path), []byte(r.Content))
	}
	writeSection(&b, "diff", diff)
	return b.String()
}

// writeSection은 내용의 해시를 담은 표식으로 감싼다. 내용 안에서 끝 표식을 흉내 내려면
// 자기 해시를 담은 내용을 만들어야 해서 구간을 빠져나갈 수 없다.
func writeSection(b *strings.Builder, label string, content []byte) {
	mark := fmt.Sprintf("%s sha256=%x =====\n", label, sha256.Sum256(content))
	b.WriteString("===== BEGIN " + mark)
	b.Write(content)
	if len(content) > 0 && content[len(content)-1] != '\n' {
		b.WriteByte('\n')
	}
	b.WriteString("===== END " + mark)
}
