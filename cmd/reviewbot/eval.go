package main

import (
	"bytes"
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
	"runtime/debug"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v4"

	"github.com/bot-loop/review-bot/eval"
	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/runrecord"
)

const evalUsage = `       <키 환경 변수>=<키> reviewbot eval --goldset <폴더> --config <a.yaml> --config <b.yaml>
                        --runs <2 이상> [--include-drafts] --out <폴더>`

const (
	maxConfigBytes = 1 << 20
	minEvalRuns    = 2
	skippedDraft   = "draft"
)

// 환경 변수 이름. 키 값을 잘못 적은 설정은 대부분 여기서 걸린다.
var envNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

type configDoc struct {
	Version   int    `yaml:"version"`
	Name      string `yaml:"name"`
	Provider  string `yaml:"provider"`
	Model     string `yaml:"model"`
	Prompt    string `yaml:"prompt"` // 설정 파일이 있는 폴더 기준
	Rules     string `yaml:"rules"`
	APIKeyEnv string `yaml:"api_key_env"`
}

type evalConfig struct {
	info   eval.Config
	keyEnv string
	system []byte
	limits policy.Finder
	client model.Client
}

type evalArgs struct {
	goldset, out  string
	configs       []string
	runs          int
	includeDrafts bool
}

// runEval은 사례 × 회차 × 설정마다 지적 모델을 한 번 부르고 결과 폴더를 만든다.
// 모델을 부르기 전에 명령줄, 정답 사례, 설정, 제공자·키를 모두 확인한다.
func runEval(args []string, newClient clientFunc, stderr io.Writer) int {
	a, stderr, ok := parseEvalArgs(args, stderr)
	if !ok {
		return exitUsage
	}
	// fail은 읽기 실패(*fs.PathError)를 종료 코드 2, 내용 오류를 1로 끝낸다.
	fail := func(err error) int {
		say(stderr, err)
		if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
			return exitUsage
		}
		return exitInput
	}

	cases, err := eval.Load(a.goldset)
	if err != nil {
		return fail(err)
	}
	result := eval.Result{Version: eval.ResultVersion, Runs: a.runs, Cases: []eval.CaseResult{}, Skipped: []eval.Skipped{}}
	var usable []eval.Case
	for _, c := range cases {
		if len(c.ApprovedBy) == 0 && !a.includeDrafts {
			result.Skipped = append(result.Skipped, eval.Skipped{Case: c.Name, Reason: skippedDraft})
			continue
		}
		usable = append(usable, c)
	}
	if len(usable) == 0 {
		say(stderr, fmt.Sprintf("쓸 수 있는 사례가 없다(초안 %d건)", len(result.Skipped)))
		return exitInput
	}

	configs := make([]evalConfig, len(a.configs))
	for i, path := range a.configs {
		cfg, err := loadEvalConfig(path)
		if err != nil {
			return fail(fmt.Errorf("--config %d번째: %w", i+1, err))
		}
		cfg.info.Key = []string{"A", "B"}[i]
		configs[i] = cfg
	}
	for i := range configs {
		cfg := &configs[i]
		key := os.Getenv(cfg.keyEnv)
		if key == "" {
			say(stderr, fmt.Sprintf("설정 %s: api_key_env의 환경 변수가 비어 있다", cfg.info.Key))
			return exitInput
		}
		if cfg.client, err = newClient(cfg.info.Provider, key); err != nil {
			say(stderr, fmt.Sprintf("설정 %s: 모델 제공자를 쓸 수 없다", cfg.info.Key))
			return exitInput
		}
		result.Configs = append(result.Configs, cfg.info)
	}

	var records bytes.Buffer
	succeeded := 0
	for _, c := range usable {
		diff, err := finding.ParseDiff(bytes.NewReader(c.Patch))
		if err != nil {
			return fail(err)
		}
		cr := eval.CaseResult{
			Case: c.Name, Draft: len(c.ApprovedBy) == 0, Origin: c.Origin, Expected: len(c.Expected),
		}
		for n := 1; n <= a.runs; n++ {
			for _, cfg := range configs {
				rr, st := evalOnce(cfg, c, diff, n)
				cr.Runs = append(cr.Runs, rr)
				if rr.Status == eval.StatusSuccess {
					succeeded++
				}
				if st.Calls == 0 {
					continue
				}
				if err := appendEvalRecord(&records, c, st); err != nil {
					say(stderr, "실행 기록 검사 실패:", err)
					return exitInput
				}
			}
		}
		cr.Compare()
		result.Cases = append(result.Cases, cr)
	}

	data, err := encodeJSON(result)
	if err == nil {
		err = writeDirAtomic(a.out, map[string][]byte{
			"eval.json": data, "eval.md": []byte(result.Markdown()), "runs.jsonl": records.Bytes(),
		})
	}
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	if succeeded == 0 {
		say(stderr, "eval 실패: 모든 회차가 실패했다. 회차별 reason은 eval.json에 있다")
		return exitInput
	}
	return exitOK
}

func parseEvalArgs(args []string, stderr io.Writer) (evalArgs, io.Writer, bool) {
	var a evalArgs
	fl := flag.NewFlagSet("eval", flag.ContinueOnError)
	fl.StringVar(&a.goldset, "goldset", "", "정답 PR 세트 폴더")
	fl.Func("config", "설정 파일(두 번: 기존, 새것)", func(v string) error {
		a.configs = append(a.configs, v)
		return nil
	})
	fl.IntVar(&a.runs, "runs", 0, "설정마다 반복 횟수(2 이상)")
	fl.BoolVar(&a.includeDrafts, "include-drafts", false, "사람이 확정하지 않은 사례도 돌린다")
	fl.StringVar(&a.out, "out", "", "만들 결과 폴더")
	stderr, ok := parseArgs(fl, args, stderr)
	if !ok {
		say(stderr, usage)
		return a, stderr, false
	}
	if fl.NArg() > 0 || a.goldset == "" || len(a.configs) != 2 || a.runs < minEvalRuns || a.out == "" {
		say(stderr, usage)
		return a, stderr, false
	}
	// 모델을 다 부른 뒤에 쓰지 못하는 일이 없게 먼저 본다.
	a.out = filepath.Clean(a.out)
	if _, err := os.Lstat(a.out); err == nil {
		say(stderr, "--out: 출력 폴더가 이미 있다")
		return a, stderr, false
	} else if !errors.Is(err, fs.ErrNotExist) {
		say(stderr, err)
		return a, stderr, false
	}
	if _, err := os.Stat(filepath.Dir(a.out)); err != nil {
		say(stderr, writeFailure(a.out, err))
		return a, stderr, false
	}
	return a, stderr, true
}

// loadEvalConfig는 설정과 그 프롬프트·규칙을 읽는다. 읽기 실패는 *fs.PathError를 감싼다.
// 설정의 값은 오류 문구에 옮기지 않는다. 키를 잘못 적었을 수 있다.
func loadEvalConfig(path string) (evalConfig, error) {
	var none evalConfig
	data, _, err := readLimited(path, maxConfigBytes)
	if err != nil {
		return none, &placedError{"설정 파일", err}
	}
	var doc configDoc
	if err := yaml.Load(data, &doc, yaml.WithKnownFields()); err != nil {
		return none, errors.New("설정을 해석할 수 없다(모르는 키나 형식 오류)")
	}
	if doc.Version != 1 || doc.Name == "" || doc.Provider == "" || doc.Model == "" || doc.Prompt == "" ||
		doc.Rules == "" || !envNameRe.MatchString(doc.APIKeyEnv) {
		return none, errors.New("version(1), name, provider, model, prompt, rules, api_key_env(환경 변수 이름)가 모두 있어야 한다")
	}
	// name은 eval.md 표의 칸에 들어간다.
	if strings.ContainsFunc(doc.Name, func(r rune) bool { return r == '|' || unicode.IsControl(r) }) {
		return none, errors.New("name에는 |와 제어 문자를 쓰지 않는다")
	}
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(filepath.Dir(path), p)
	}
	system, _, err := readLimited(resolve(doc.Prompt), maxPromptBytes)
	if err != nil {
		return none, &placedError{"prompt", err}
	}
	rules, err := policy.Load(resolve(doc.Rules))
	if err != nil {
		return none, &placedError{"rules", err}
	}
	return evalConfig{
		info: eval.Config{
			Name: doc.Name, Provider: doc.Provider, Model: doc.Model,
			PromptVersion: model.PromptVersion(system), RuleVersion: rules.Version(),
		},
		keyEnv: doc.APIKeyEnv, system: system, limits: rules.Finder(),
	}, nil
}

// evalOnce는 사례 하나를 설정 하나로 한 번 돌린다. 입력은 analyze와 같고 저장소 규칙 구간은 비운다.
// 게시되지 않을 지적은 탐지로 세지 않는다. policy의 상한과 질문 전환은 탐지와 관계없어 적용하지 않는다.
func evalOnce(cfg evalConfig, c eval.Case, diff finding.Diff, n int) (eval.RunResult, model.Run) {
	st := model.Run{
		Version: 1, Stage: stageFinder, Status: statusSuccess,
		Provider: cfg.info.Provider, RequestModel: cfg.info.Model,
		PromptVersion: cfg.info.PromptVersion, RuleVersion: cfg.info.RuleVersion, StartedAt: time.Now().UTC(),
	}
	file, failure := askFinder(cfg, c.Patch, &st)
	st.EndedAt = time.Now().UTC()
	if failure != nil {
		st.Status, st.Reason = failure.status, failure.reason
		return eval.Failed(cfg.info.Key, n, st.Status, st.Reason, st.CostUSD), st
	}
	checked := finding.Validate(diff, file)
	return eval.Succeeded(cfg.info.Key, n, eval.Match(c.Expected, checked.Accepted), len(checked.Rejected), st.CostUSD), st
}

func askFinder(cfg evalConfig, patch []byte, st *model.Run) (finding.File, *stageFailure) {
	req := model.Request{
		Model: cfg.info.Model, System: string(cfg.system), User: modelInput(nil, patch),
		MaxOutputTokens: cfg.limits.MaxOutputTokens,
	}
	if failure := inputLimit(req, cfg.limits); failure != nil {
		return finding.File{}, failure
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.limits.TimeoutSeconds)*time.Second)
	defer cancel()
	text, failure := callModel(ctx, cfg.client, req, maxFindingsBytes, st)
	if failure != nil {
		return finding.File{}, failure
	}
	_, file, failure := parseReply(text)
	return file, failure
}

// appendEvalRecord는 모델 호출 하나를 runs.jsonl 한 줄로 더한다.
func appendEvalRecord(w *bytes.Buffer, c eval.Case, st model.Run) error {
	rec, err := runrecord.EvalRun(runrecord.Run{
		BotVersion: buildVersion(), DataScope: "internal", Repository: c.Repository, ReviewSHA: c.HeadSHA,
	}, c.Name, st)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(rec)
}

// buildVersion은 이 실행 파일을 만든 커밋이다. 빌드 정보에 없으면 unknown이다.
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return "unknown"
}
