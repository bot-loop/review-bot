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
	"time"
	"unicode"

	"github.com/bot-loop/review-bot/eval"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/weekly"
)

const proposeUsage = `       reviewbot propose --week <주> --records <폴더> --labels <폴더> --rejected <파일> --eval <폴더> --rules <폴더> --out <폴더>`

const (
	maxRejectedBytes = 1 << 20
	maxEvalBytes     = 5 << 20
)

// outdatedWindow는 창의 마지막 PR까지 Outdated 판정이 끝나는 데 드는 시간이다.
const outdatedWindow = 7 * 24 * time.Hour

type proposeArgs struct {
	week, records, labels, rejected, eval, rules, out string
}

// runPropose는 두 주의 기록과 라벨로 개선안을 만든다. 저장소의 파일은 바꾸지 않는다.
func runPropose(args []string, now time.Time, stderr io.Writer) int {
	var a proposeArgs
	fl := flag.NewFlagSet("propose", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.StringVar(&a.week, "week", "", "14일 창의 마지막 ISO 주(2026-W52)")
	fl.StringVar(&a.records, "records", "", "주간 기록 폴더")
	fl.StringVar(&a.labels, "labels", "", "라벨 폴더")
	fl.StringVar(&a.rejected, "rejected", "", "거절 기록 파일")
	fl.StringVar(&a.eval, "eval", "", "회귀 결과 폴더")
	fl.StringVar(&a.rules, "rules", "", "규칙 폴더(measure.yaml)")
	fl.StringVar(&a.out, "out", "", "만들 출력 폴더")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || slices.Contains([]string{a.week, a.records, a.labels, a.rejected, a.eval, a.rules, a.out}, "") {
		say(stderr, usage)
		return exitUsage
	}
	week, err := weekly.ParseWeek(a.week)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	if ready := week.End().Add(outdatedWindow); now.Before(ready) {
		say(stderr, fmt.Sprintf("%s 주의 Outdated 창이 끝나지 않았다(%s 이후에 실행)", week, ready.Format(time.RFC3339)))
		return exitInput
	}
	files, code, err := propose(a, week)
	if err != nil {
		say(stderr, oneLine(err))
		return code
	}
	if err := writeDirAtomic(a.out, files); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// propose는 입력을 모두 읽어 검사한 뒤 출력 파일의 내용을 만든다.
func propose(a proposeArgs, week weekly.Week) (map[string][]byte, int, error) {
	measure, err := policy.LoadMeasure(a.rules)
	if err != nil {
		if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
			return nil, exitUsage, err
		}
		return nil, exitInput, err
	}
	// 거절 파일이 없으면 거절한 안을 다시 올리게 되므로 빈 목록으로 보지 않는다.
	data, code, err := readLimited(a.rejected, maxRejectedBytes)
	if err != nil {
		return nil, code, err
	}
	rejected, err := weekly.DecodeRejections(data)
	if err != nil {
		return nil, exitInput, fmt.Errorf("%s: %w", filepath.Base(a.rejected), err)
	}
	result, evalName, code, err := latestEval(a.eval)
	if err != nil {
		return nil, code, err
	}
	for _, dir := range []string{a.records, a.labels} {
		if _, err := os.ReadDir(dir); err != nil {
			return nil, exitUsage, err
		}
	}
	var records []weekly.Record
	var labels []weekly.LabelFile
	for _, w := range []weekly.Week{week.Add(-1), week} {
		rec, code, err := readRecord(a.records, w)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, code, err
		}
		list, code, err := readWeekLabels(a.labels, w, rec)
		if err != nil {
			return nil, code, err
		}
		records = append(records, rec)
		labels = append(labels, weekly.LabelFile{Week: w, Labels: list})
	}

	p := weekly.Propose(week, records, labels, measure.Propose, rejected)
	p.Eval = evalName
	encoded, err := encodeJSON(p)
	if err != nil {
		return nil, exitUsage, err
	}
	files := map[string][]byte{"proposal.json": encoded, "summary.md": []byte(p.Summary())}
	if p.Action == weekly.ActionOpen {
		files["proposal.md"] = []byte(p.Markdown(result, evalName))
	}
	return files, exitOK, nil
}

// latestEval은 dir에서 이름이 가장 뒤인 <YYYY-MM-DD>.json을 읽는다. 그런 파일이 없으면 nil이다.
func latestEval(dir string) (*eval.Result, string, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", exitUsage, err
	}
	name := ""
	// ReadDir은 이름 순이라 마지막으로 맞은 것이 가장 뒤다.
	for _, e := range entries {
		date, isJSON := strings.CutSuffix(e.Name(), ".json")
		if _, err := time.Parse(time.DateOnly, date); isJSON && err == nil {
			name = e.Name()
		}
	}
	if name == "" {
		return nil, "", exitOK, nil
	}
	data, code, err := readLimited(filepath.Join(dir, name), maxEvalBytes)
	if err != nil {
		return nil, "", code, err
	}
	result, err := decodeEval(data)
	if err != nil {
		return nil, "", exitInput, fmt.Errorf("%s: %w", name, err)
	}
	return result, name, exitOK, nil
}

// decodeEval은 eval.json을 읽고 개선 PR 본문에 옮기는 글자를 확인한다.
func decodeEval(data []byte) (*eval.Result, error) {
	var r eval.Result
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, errors.New("eval.json을 해석할 수 없거나 모르는 필드가 있다")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("JSON 값 뒤에 내용이 더 있다")
	}
	if r.Version != eval.ResultVersion || len(r.Configs) != 2 {
		return nil, fmt.Errorf("version은 %d, configs는 둘이어야 한다", eval.ResultVersion)
	}
	var texts []string
	for _, c := range r.Configs {
		if c.Key != "A" && c.Key != "B" {
			return nil, errors.New("configs.key는 A나 B여야 한다")
		}
		texts = append(texts, c.Name, c.PromptVersion, c.RuleVersion)
	}
	for _, c := range r.Cases {
		texts = append(texts, c.Case)
		for _, run := range c.Runs {
			if run.Config != "A" && run.Config != "B" {
				return nil, errors.New("runs.config는 A나 B여야 한다")
			}
		}
	}
	// 코드 표시와 표의 칸을 벗어나는 글자는 받지 않는다.
	breaks := func(c rune) bool { return c == '`' || c == '|' || unicode.IsControl(c) }
	for _, s := range texts {
		if s == "" || strings.ContainsFunc(s, breaks) {
			return nil, errors.New("이름과 버전은 비거나 `, |, 제어 문자를 담을 수 없다")
		}
	}
	return &r, nil
}
