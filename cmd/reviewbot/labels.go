package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/weekly"
)

const labelsUsage = `       reviewbot sample --week <주> --records <폴더> --rules <폴더> --out <labels/주.yaml>
       reviewbot labels --labels <폴더> --records <폴더> [--changed-by <GitHub 계정 종류>]`

const (
	maxRecordBytes = 20 << 20
	maxLabelsBytes = 1 << 20
)

// humanAccount는 GitHub user.type 가운데 사람 계정이다.
const humanAccount = "User"

// runSample은 주간 기록에서 표본을 뽑아 빈 라벨 파일을 만든다. 이미 있는 파일은 덮어쓰지 않는다.
func runSample(args []string, stderr io.Writer) int {
	fl := flag.NewFlagSet("sample", flag.ContinueOnError)
	fl.SetOutput(stderr)
	weekArg := fl.String("week", "", "ISO 주(2026-W52)")
	recordsDir := fl.String("records", "", "주간 기록 폴더")
	rulesDir := fl.String("rules", "", "규칙 폴더(measure.yaml)")
	outPath := fl.String("out", "", "만들 라벨 파일")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *weekArg == "" || *recordsDir == "" || *rulesDir == "" || *outPath == "" {
		say(stderr, usage)
		return exitUsage
	}
	week, err := weekly.ParseWeek(*weekArg)
	if err != nil {
		say(stderr, err)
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
	rec, code, err := readRecord(*recordsDir, week)
	if err != nil {
		say(stderr, err)
		return code
	}

	if _, err := os.Lstat(*outPath); err == nil {
		say(stderr, fmt.Sprintf("%s: 라벨 파일이 이미 있다", *outPath))
		return exitInput
	} else if !errors.Is(err, fs.ErrNotExist) {
		say(stderr, err)
		return exitUsage
	}
	labels := weekly.Draw(rec, measure.Sample)
	if err := writeFileAtomic(*outPath, weekly.EncodeTemplate(rec, measure.Sample, labels)); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// runLabels는 라벨 폴더의 모든 파일을 그 주의 기록과 대조한다.
func runLabels(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("labels", flag.ContinueOnError)
	fl.SetOutput(stderr)
	labelsDir := fl.String("labels", "", "라벨 폴더")
	recordsDir := fl.String("records", "", "주간 기록 폴더")
	changedBy := fl.String("changed-by", "", "라벨 폴더를 바꾼 PR 작성자의 user.type(바뀌지 않았으면 빈 값)")
	if err := fl.Parse(args); err != nil {
		say(stderr, usage)
		return exitUsage
	}
	if fl.NArg() > 0 || *labelsDir == "" || *recordsDir == "" {
		say(stderr, usage)
		return exitUsage
	}

	entries, err := os.ReadDir(*labelsDir)
	if err != nil {
		say(stderr, err)
		return exitUsage
	}
	// 라벨 파일이 없어도 기록 폴더의 경로가 틀린 것은 알린다.
	if _, err := os.ReadDir(*recordsDir); err != nil {
		say(stderr, err)
		return exitUsage
	}
	if *changedBy != "" && *changedBy != humanAccount {
		say(stderr, "라벨 폴더는 사람 계정의 PR에서만 바꾼다")
		return exitInput
	}

	files, labeled, pending := 0, 0, 0
	for _, e := range entries {
		name := e.Name()
		if name == "README.md" {
			continue
		}
		// 파일 이름은 PR 작성자가 정하는 글자라 %q로 적는다.
		base, isYAML := strings.CutSuffix(name, ".yaml")
		week, err := weekly.ParseWeek(base)
		if !isYAML || err != nil {
			say(stderr, fmt.Sprintf("%q: 라벨 폴더에는 <주>.yaml과 README.md만 둔다", name))
			return exitInput
		}
		data, code, err := readLimited(filepath.Join(*labelsDir, name), maxLabelsBytes)
		if err != nil {
			say(stderr, err)
			return code
		}
		rec, code, err := readRecord(*recordsDir, week)
		if err != nil {
			say(stderr, fmt.Sprintf("%s: %v", name, err))
			// 라벨 파일이 있는데 그 주의 기록이 없는 것은 입력 오류다.
			if errors.Is(err, fs.ErrNotExist) {
				return exitInput
			}
			return code
		}
		file, err := weekly.DecodeLabels(data, week, rec)
		if err != nil {
			say(stderr, fmt.Sprintf("%s %v", name, err))
			return exitInput
		}
		files++
		for _, l := range file.Labels {
			if l.Label == "" {
				pending++
			} else {
				labeled++
			}
		}
	}
	if _, err := fmt.Fprintf(stdout, "라벨 파일 %d개, 라벨 %d건, 라벨 전 %d건\n", files, labeled, pending); err != nil {
		say(stderr, err)
		return exitUsage
	}
	return exitOK
}

// readRecord는 dir의 <주>.json을 읽는다.
func readRecord(dir string, week weekly.Week) (weekly.Record, int, error) {
	name := week.String() + ".json"
	data, code, err := readLimited(filepath.Join(dir, name), maxRecordBytes)
	if err != nil {
		return weekly.Record{}, code, err
	}
	rec, err := weekly.DecodeRecord(data, week)
	if err != nil {
		return weekly.Record{}, exitInput, fmt.Errorf("%s: %w", name, err)
	}
	return rec, exitOK, nil
}
