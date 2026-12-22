package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/bot-loop/review-bot/weekly"
)

const reportUsage = `       reviewbot report --week <주> --records <폴더> --labels <폴더> --out <docs/reports/주.md>`

// runReport는 주간 기록과 라벨로 보고 문서를 만든다. 라벨 파일은 없어도 된다.
func runReport(args []string, now time.Time, stderr io.Writer) int {
	fl := flag.NewFlagSet("report", flag.ContinueOnError)
	fl.SetOutput(stderr)
	weekArg := fl.String("week", "", "ISO 주(2026-W52)")
	recordsDir := fl.String("records", "", "주간 기록 폴더")
	labelsDir := fl.String("labels", "", "라벨 폴더")
	outPath := fl.String("out", "", "만들 보고 파일")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *weekArg == "" || *recordsDir == "" || *labelsDir == "" || *outPath == "" {
		say(stderr, usage)
		return exitUsage
	}
	week, code, err := endedWeek(*weekArg, now)
	if err != nil {
		say(stderr, err)
		return code
	}
	rec, code, err := readRecord(*recordsDir, week)
	if err != nil {
		say(stderr, oneLine(err))
		return code
	}
	labels, code, err := readWeekLabels(*labelsDir, week, rec)
	if err != nil {
		say(stderr, oneLine(err))
		return code
	}
	if err := writeFileAtomic(*outPath, []byte(weekly.Tally(rec, labels).Markdown())); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// readWeekLabels는 dir의 <주>.yaml을 읽는다. 파일이 없으면 nil이고, 폴더가 없으면 오류다.
func readWeekLabels(dir string, week weekly.Week, rec weekly.Record) ([]weekly.Label, int, error) {
	if _, err := os.ReadDir(dir); err != nil {
		return nil, exitUsage, err
	}
	name := week.String() + ".yaml"
	data, code, err := readLimited(filepath.Join(dir, name), maxLabelsBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, exitOK, nil
	}
	if err != nil {
		return nil, code, err
	}
	file, err := weekly.DecodeLabels(data, week, rec)
	if err != nil {
		return nil, exitInput, fmt.Errorf("%s: %w", name, err)
	}
	return file.Labels, exitOK, nil
}
