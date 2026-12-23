// Command reviewbot는 리뷰 봇의 CLI다. analyze, verify, eval, quiz generate, doccheck만 모델을 부르고, 나머지 명령은 모델도 네트워크도 쓰지 않는 규칙 코드다.
// score와 collect 명령은 로컬 git만 읽는다.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/bot-loop/review-bot/finding"
)

// 입력 크기 한도(바이트).
const (
	maxDiffBytes     = 20 << 20
	maxFindingsBytes = 1 << 20
)

// 종료 코드.
const (
	exitOK    = 0
	exitInput = 1 // 입력 해석 불가, 실행 기록 검사 실패, 채점 불가
	exitUsage = 2 // 사용법·파일 입출력
)

const usage = `사용법: reviewbot validate --diff <파일> --findings <파일> [--out <파일>]
` + recordUsage + "\n" + contextUsage + "\n" + planUsage + "\n" + scoreUsage + "\n" + analyzeUsage + "\n" + verifyUsage + "\n" + labelsUsage + "\n" + evalUsage + "\n" + collectUsage + "\n" + reportUsage + "\n" + proposeUsage + "\n" + quizUsage + "\n" + doccheckUsage + "\n" + gateUsage

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "validate":
			return runValidate(args[1:], stdout, stderr)
		case "record":
			return runRecord(args[1:], stderr)
		case "score":
			return runScore(args[1:], stdout, stderr)
		case "context":
			return runContext(args[1:], stderr)
		case "analyze":
			return runAnalyze(args[1:], newClient, stderr)
		case "verify":
			return runVerify(args[1:], newClient, stderr)
		case "plan":
			return runPlan(args[1:], stderr)
		case "gate":
			return runGate(args[1:], stderr)
		case "sample":
			return runSample(args[1:], stderr)
		case "eval":
			return runEval(args[1:], newClient, stderr)
		case "collect":
			return runCollect(args[1:], time.Now(), stderr)
		case "report":
			return runReport(args[1:], time.Now(), stderr)
		case "propose":
			return runPropose(args[1:], time.Now(), stderr)
		case "labels":
			return runLabels(args[1:], stdout, stderr)
		case "quiz":
			return runQuiz(args[1:], newClient, stdout, stderr)
		case "doccheck":
			return runDoccheck(args[1:], newClient, stderr)
		}
	}
	say(stderr, usage)
	return exitUsage
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	diffPath := fs.String("diff", "", "unified git diff 파일")
	findingsPath := fs.String("findings", "", "지적 JSON 파일")
	outPath := fs.String("out", "", "결과 JSON 파일(없으면 stdout)")
	if err := fs.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fs.NArg() > 0 || *diffPath == "" || *findingsPath == "" {
		say(stderr, usage)
		return exitUsage
	}

	diffData, code, err := readLimited(*diffPath, maxDiffBytes)
	if err != nil {
		say(stderr, err)
		return code
	}
	findingsData, code, err := readLimited(*findingsPath, maxFindingsBytes)
	if err != nil {
		say(stderr, err)
		return code
	}

	d, err := finding.ParseDiff(bytes.NewReader(diffData))
	if err != nil {
		say(stderr, err)
		return exitInput
	}
	f, err := finding.DecodeFile(bytes.NewReader(findingsData))
	if err != nil {
		say(stderr, err)
		return exitInput
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(finding.Validate(d, f)); err != nil {
		say(stderr, err)
		return exitUsage
	}

	if *outPath == "" {
		if _, err := stdout.Write(buf.Bytes()); err != nil {
			say(stderr, err)
			return exitUsage
		}
		return exitOK
	}
	if err := writeFileAtomic(*outPath, buf.Bytes()); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// say는 stderr에 한 줄 쓴다. stderr 쓰기 실패는 보고할 곳이 없어 버린다.
func say(w io.Writer, a ...any) { _, _ = fmt.Fprintln(w, a...) }

// readLimited는 파일을 limit 바이트까지만 읽는다. 열기·읽기 실패는 종료 코드 2, 넘치면 1이다.
func readLimited(path string, limit int64) ([]byte, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, exitUsage, err
	}
	defer func() { _ = f.Close() }() // 읽기 전용이라 닫기 실패는 결과에 영향이 없다
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, exitUsage, err
	}
	if int64(len(data)) > limit {
		return nil, exitInput, fmt.Errorf("%s: 입력이 크기 한도(%d바이트)를 넘었다", filepath.Base(path), limit)
	}
	return data, exitOK, nil
}

// writeFileAtomic은 같은 폴더의 임시 파일에 쓰고 rename한다. 반쯤 쓴 파일이 남지 않는다.
func writeFileAtomic(path string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".reviewbot-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name()) // 이미 오류를 돌려주는 중이라 정리 실패는 덧붙이지 않는다
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(0o644); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
