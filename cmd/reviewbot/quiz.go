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
	"slices"
	"time"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/model"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/quiz"
)

const quizUsage = `       MODEL_API_KEY=<키> reviewbot quiz generate --context <폴더> --repo-dir <폴더> --provider <이름> --model <이름>
                        --rules <폴더> --prompt <파일> --out <폴더> --run-out <파일>
       reviewbot quiz score --quiz <quiz.json> --pull <pull.json> --comments <issue-comments.json> [--out <파일>]`

const (
	stageQuiz = "quiz"
	// 근거 줄을 읽을 파일의 크기 한도. 넘는 파일을 근거로 든 문항은 버린다.
	maxQuizSourceBytes = 1 << 20
	// quiz.json, pull.json, 댓글 목록의 크기 한도.
	maxQuizInputBytes = 20 << 20
)

type quizArgs struct {
	contextDir, repoDir, rulesDir, promptPath, provider, model string
}

func runQuiz(args []string, newClient clientFunc, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "generate":
			return runQuizGenerate(args[1:], newClient, stderr)
		case "score":
			return runQuizScore(args[1:], stdout, stderr)
		}
	}
	say(stderr, usage)
	return exitUsage
}

// runQuizGenerate는 모델을 한 번 불러 문항을 만든다. 종료 코드가 2가 아니면 run 파일을 남긴다.
func runQuizGenerate(args []string, newClient clientFunc, stderr io.Writer) int {
	fl := flag.NewFlagSet("quiz generate", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var a quizArgs
	fl.StringVar(&a.contextDir, "context", "", "context 명령의 출력 폴더")
	fl.StringVar(&a.repoDir, "repo-dir", "", "호출 저장소 clone")
	fl.StringVar(&a.provider, "provider", "", "모델 제공자")
	fl.StringVar(&a.model, "model", "", "모델 이름")
	fl.StringVar(&a.rulesDir, "rules", "", "규칙 파일 폴더")
	fl.StringVar(&a.promptPath, "prompt", "", "프롬프트 파일")
	out := fl.String("out", "", "만들 결과 폴더")
	runOut := fl.String("run-out", "", "run 파일")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || a.contextDir == "" || a.repoDir == "" || a.provider == "" || a.model == "" ||
		a.rulesDir == "" || a.promptPath == "" || *out == "" || *runOut == "" {
		say(stderr, usage)
		return exitUsage
	}
	// 모델을 부른 뒤에 쓰지 못하는 일이 없게 먼저 본다.
	outDir := filepath.Clean(*out)
	if _, err := os.Lstat(outDir); err == nil {
		say(stderr, filepath.Base(outDir)+": 출력 폴더가 이미 있다")
		return exitUsage
	} else if !errors.Is(err, fs.ErrNotExist) {
		say(stderr, err)
		return exitUsage
	}

	run := model.Run{
		Version: 1, Stage: stageQuiz, Status: statusSuccess,
		Provider: a.provider, RequestModel: a.model, StartedAt: time.Now().UTC(),
	}
	result, failure, err := makeQuiz(a, newClient, &run)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	run.EndedAt = time.Now().UTC()
	if failure != nil {
		run.Status, run.Reason = failure.status, failure.reason
	} else if err := writeQuiz(outDir, result); err != nil {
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
			_ = os.RemoveAll(outDir) // 이미 실패로 끝내는 중이라 정리 실패는 덧붙이지 않는다
		}
		return exitUsage
	}
	if failure != nil {
		say(stderr, "quiz generate 실패("+failure.reason+"): "+failure.message)
		return exitInput
	}
	return exitOK
}

// makeQuiz는 입력을 읽고 모델을 부른 뒤 문항을 검사한다. err는 종료 코드 2로 끝낼 파일 입출력 오류다.
func makeQuiz(a quizArgs, newClient clientFunc, run *model.Run) (quiz.Quiz, *stageFailure, error) {
	var none quiz.Quiz
	stop := func(status, reason, message string) (quiz.Quiz, *stageFailure, error) {
		return none, &stageFailure{status: status, reason: reason, message: message}, nil
	}
	badInput := func(message string) (quiz.Quiz, *stageFailure, error) {
		return stop(statusFailure, runBadInput, message)
	}
	badRead := func(code int, err error) (quiz.Quiz, *stageFailure, error) {
		if code == exitUsage {
			return none, nil, err
		}
		return badInput(err.Error())
	}

	prompt, code, err := readLimited(a.promptPath, maxPromptBytes)
	if err != nil {
		return badRead(code, err)
	}
	run.PromptVersion = model.PromptVersion(prompt)
	rules, err := policy.LoadQuiz(a.rulesDir)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return none, nil, err
		}
		return badInput(err.Error())
	}
	run.RuleVersion = rules.Version

	metaData, code, err := readLimited(filepath.Join(a.contextDir, "meta.json"), maxMetaBytes)
	if err != nil {
		return badRead(code, err)
	}
	patch, code, err := readLimited(filepath.Join(a.contextDir, "review.diff"), maxDiffBytes)
	if err != nil {
		return badRead(code, err)
	}
	var meta contextMeta
	if err := decodeStrict(metaData, &meta); err != nil || !shaRe.MatchString(meta.HeadSHA) {
		return badInput("meta.json을 해석할 수 없다")
	}
	if meta.DataScope != "internal" {
		return stop(statusFailure, runDataScope, "data_scope가 internal이 아니라 모델을 부르지 않는다")
	}
	diff, err := finding.ParseDiff(bytes.NewReader(patch))
	if err != nil {
		return badInput("review.diff를 해석할 수 없다")
	}

	req := model.Request{
		Model: a.model, System: string(prompt), User: modelInput(nil, patch),
		MaxOutputTokens: rules.Limits.MaxOutputTokens,
	}
	if failure := inputLimit(req, rules.Limits); failure != nil {
		return none, failure, nil
	}
	key := os.Getenv(modelKeyEnv)
	if key == "" {
		return stop(statusFailure, runNoAPIKey, modelKeyEnv+"가 비어 있다")
	}
	client, err := newClient(a.provider, key)
	if err != nil {
		return stop(statusFailure, runUnknownProvider, "모델 제공자를 쓸 수 없다")
	}
	repo := gitRepo(a.repoDir)
	if _, err := repo.run("cat-file", "-e", meta.HeadSHA+"^{commit}"); err != nil {
		return badInput("저장소에 head 커밋이 없다")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(rules.Limits.TimeoutSeconds)*time.Second)
	defer cancel()
	reply, failure := callModel(ctx, client, req, maxFindingsBytes, run)
	if failure != nil {
		return none, failure, nil
	}
	questions, err := quiz.Decode(reply)
	if err != nil {
		// 해석 오류에는 모델이 쓴 글이 섞일 수 있어 옮기지 않는다.
		return stop(statusUndecidable, runNotJSON, `응답이 {"questions":[…]} JSON이 아니다`)
	}

	files := map[string][]string{}
	var readErr error
	line := func(path string, n int) (string, bool) {
		lines, ok := files[path]
		if !ok {
			var err error
			// 쓰지 않는 파일(reason)은 줄이 없어 그 근거가 버려진다.
			if lines, _, err = repo.headLines(meta.HeadSHA, path, maxQuizSourceBytes); err != nil {
				readErr = err
			}
			files[path] = lines
		}
		if n < 1 || n > len(lines) {
			return "", false
		}
		return lines[n-1], true
	}
	kept, dropped := quiz.Check(questions, diff, line, rules.MaxQuestions)
	if readErr != nil {
		return badInput("head의 파일을 읽을 수 없다")
	}
	return quiz.Quiz{Version: quiz.Version, HeadSHA: meta.HeadSHA, Questions: kept, Dropped: dropped}, nil, nil
}

// writeQuiz는 quiz.json과, 남은 문항이 있으면 댓글 본문 quiz.md를 쓴다.
func writeQuiz(out string, q quiz.Quiz) error {
	data, err := encodeJSON(q)
	if err != nil {
		return err
	}
	files := map[string][]byte{"quiz.json": data}
	if len(q.Questions) > 0 {
		files["quiz.md"] = []byte(displayed(q).Markdown())
	}
	return writeDirAtomic(out, files)
}

// displayed는 근거 경로를 표시용으로 바꾼 사본이다. 경로는 PR 작성자가 정한다.
func displayed(q quiz.Quiz) quiz.Quiz {
	q.Questions = slices.Clone(q.Questions)
	for i := range q.Questions {
		q.Questions[i].Evidence = slices.Clone(q.Questions[i].Evidence)
		for j := range q.Questions[i].Evidence {
			e := &q.Questions[i].Evidence[j]
			e.Path = displayPath(e.Path)
		}
	}
	return q
}

// quizPull은 pull.json에서 채점에 쓰는 필드다.
type quizPull struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	User   struct {
		Login string `json:"login"`
	} `json:"user"`
	Base struct {
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
}

type quizIssueComment struct {
	ID   int64 `json:"id"`
	User struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// runQuizScore는 작성자의 답을 채점한다. 틀린 답도 종료 코드는 0이다. 머지 상태는 만들지 않는다.
func runQuizScore(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("quiz score", flag.ContinueOnError)
	fl.SetOutput(stderr)
	quizPath := fl.String("quiz", "", "quiz generate가 쓴 quiz.json")
	pullPath := fl.String("pull", "", "PR API 응답")
	commentsPath := fl.String("comments", "", "이슈 댓글 API 응답(--paginate --slurp)")
	outPath := fl.String("out", "", "결과 JSON 파일(없으면 stdout)")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *quizPath == "" || *pullPath == "" || *commentsPath == "" {
		say(stderr, usage)
		return exitUsage
	}
	var inputs [3][]byte
	for i, path := range []string{*quizPath, *pullPath, *commentsPath} {
		data, code, err := readLimited(path, maxQuizInputBytes)
		if err != nil {
			say(stderr, err)
			return code
		}
		inputs[i] = data
	}
	result, err := scoreQuiz(inputs[0], inputs[1], inputs[2])
	if err != nil {
		say(stderr, err)
		return exitInput
	}
	data, err := encodeJSON(result)
	if err == nil {
		if *outPath == "" {
			_, err = stdout.Write(data)
		} else {
			err = writeFileAtomic(*outPath, data)
		}
	}
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// scoreQuiz의 오류 문구에는 입력의 글을 옮기지 않는다.
func scoreQuiz(quizData, pullData, commentData []byte) (quiz.Result, error) {
	var none quiz.Result
	badQuiz := errors.New("quiz.json을 해석할 수 없다")
	var q quiz.Quiz
	if err := decodeStrict(quizData, &q); err != nil || q.Version != quiz.Version || !shaRe.MatchString(q.HeadSHA) {
		return none, badQuiz
	}
	for _, item := range q.Questions {
		if item.Answer < 1 || item.Answer > len(item.Choices) {
			return none, badQuiz
		}
	}
	var pull quizPull
	if err := json.Unmarshal(pullData, &pull); err != nil || pull.Number < 1 || pull.User.Login == "" ||
		pull.Base.Repo.FullName == "" || (pull.State != "open" && pull.State != "closed") {
		return none, errors.New("pull.json을 해석할 수 없다(number, state, user.login, base.repo.full_name)")
	}
	badComments := errors.New("댓글 목록을 해석할 수 없다(--paginate --slurp 출력)")
	var pages [][]quizIssueComment
	if err := json.Unmarshal(commentData, &pages); err != nil || pages == nil {
		return none, badComments
	}
	var comments []quiz.Comment
	for i, c := range slices.Concat(pages...) {
		// 시각이 빠지면 고친 답을 가릴 수 없다.
		if c.ID < 1 || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
			return none, fmt.Errorf("댓글 목록의 %d번째 항목에 id, created_at, updated_at이 없다", i+1)
		}
		comments = append(comments, quiz.Comment{
			ID: c.ID, Login: c.User.Login, Type: c.User.Type, Body: c.Body,
			CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
		})
	}
	result := quiz.Score(q, pull.User.Login, pull.State == "closed", comments)
	result.Repository, result.PRNumber = pull.Base.Repo.FullName, pull.Number
	return result, nil
}
