package policy

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// measureFile은 측정 값 파일이다. 리뷰 규칙 판(Rules.Version)에 들어가지 않는다.
const measureFile = "measure.yaml"

// Measure는 measure.yaml이다. LoadMeasure로만 만든다.
type Measure struct {
	Followup Followup
	Sample   Sample
	Propose  Propose
}

// Followup은 머지 뒤 후속 변경을 수정으로 보는 신호다.
type Followup struct {
	FixTitles []*regexp.Regexp
	FixLabels []string
}

// Sample은 지난주 지적에서 라벨링할 표본을 뽑는 값이다.
type Sample struct {
	Seed       int64
	Percent    int // 1~100
	MinPerRule int // 1 이상
}

// SampleDoc은 measure.yaml과 라벨 파일의 sample 절이다. 빠진 키를 알 수 있게 포인터로 받는다.
type SampleDoc struct {
	Seed       *int64 `yaml:"seed"`
	Percent    *int   `yaml:"percent"`
	MinPerRule *int   `yaml:"min_per_rule"`
}

// Sample은 세 키가 모두 있고 범위 안인지 확인한다. d가 nil이면 절이 없는 것이다.
func (d *SampleDoc) Sample() (Sample, error) {
	if d == nil || d.Seed == nil || d.Percent == nil || d.MinPerRule == nil {
		return Sample{}, errors.New("sample의 seed, percent, min_per_rule이 모두 있어야 한다")
	}
	if *d.Percent < 1 || *d.Percent > 100 {
		return Sample{}, errors.New("sample.percent는 1 이상 100 이하여야 한다")
	}
	if *d.MinPerRule < 1 {
		return Sample{}, errors.New("sample.min_per_rule은 1 이상이어야 한다")
	}
	return Sample{Seed: *d.Seed, Percent: *d.Percent, MinPerRule: *d.MinPerRule}, nil
}

// Propose는 개선안을 낼 문턱이다. 분모가 모자라면 판정하지 않는다.
type Propose struct {
	MinLabels, MinOutcomes                          int     // 1 이상
	PrecisionBelow, OutdatedBelow, OverratedAtLeast float64 // 0 초과 1 이하
}

type proposeDoc struct {
	MinLabels        *int     `yaml:"min_labels"`
	MinOutcomes      *int     `yaml:"min_outcomes"`
	PrecisionBelow   *float64 `yaml:"precision_below"`
	OutdatedBelow    *float64 `yaml:"outdated_below"`
	OverratedAtLeast *float64 `yaml:"overrated_at_least"`
}

func (d *proposeDoc) propose() (Propose, error) {
	if d == nil || d.MinLabels == nil || d.MinOutcomes == nil || d.PrecisionBelow == nil ||
		d.OutdatedBelow == nil || d.OverratedAtLeast == nil {
		return Propose{}, errors.New("propose의 min_labels, min_outcomes, precision_below, outdated_below, overrated_at_least가 모두 있어야 한다")
	}
	if *d.MinLabels < 1 || *d.MinOutcomes < 1 {
		return Propose{}, errors.New("propose의 min_labels, min_outcomes는 1 이상이어야 한다")
	}
	for _, v := range []float64{*d.PrecisionBelow, *d.OutdatedBelow, *d.OverratedAtLeast} {
		// NaN도 걸러지도록 범위 안인 조건을 뒤집는다.
		if !(v > 0 && v <= 1) {
			return Propose{}, errors.New("propose의 문턱은 0 초과 1 이하여야 한다")
		}
	}
	return Propose{MinLabels: *d.MinLabels, MinOutcomes: *d.MinOutcomes, PrecisionBelow: *d.PrecisionBelow,
		OutdatedBelow: *d.OutdatedBelow, OverratedAtLeast: *d.OverratedAtLeast}, nil
}

type measureDoc struct {
	Version  *int `yaml:"version"`
	Followup *struct {
		FixTitles []string `yaml:"fix_titles"`
		FixLabels []string `yaml:"fix_labels"`
	} `yaml:"followup"`
	Sample  *SampleDoc  `yaml:"sample"`
	Propose *proposeDoc `yaml:"propose"`
}

// LoadMeasure는 dir의 measure.yaml을 읽는다. 오류의 모양은 Load와 같다.
func LoadMeasure(dir string) (Measure, error) {
	var doc measureDoc
	if _, err := loadFile(dir, measureFile, &doc); err != nil {
		return Measure{}, err
	}
	m, err := measure(doc)
	if err != nil {
		return Measure{}, fmt.Errorf("%s: %w", measureFile, err)
	}
	return m, nil
}

func measure(doc measureDoc) (Measure, error) {
	if err := checkVersion(doc.Version); err != nil {
		return Measure{}, err
	}
	in := doc.Followup
	if in == nil || len(in.FixTitles) == 0 || len(in.FixLabels) == 0 {
		return Measure{}, errors.New("followup의 fix_titles, fix_labels가 모두 있어야 한다")
	}
	// 빈 정규식은 모든 제목에 맞는다.
	if slices.Contains(in.FixTitles, "") || slices.Contains(in.FixLabels, "") {
		return Measure{}, errors.New("followup의 값은 빈 문자열일 수 없다")
	}
	sample, err := doc.Sample.Sample()
	if err != nil {
		return Measure{}, err
	}
	propose, err := doc.Propose.propose()
	if err != nil {
		return Measure{}, err
	}
	m := Measure{Followup: Followup{FixLabels: in.FixLabels}, Sample: sample, Propose: propose}
	for i, pattern := range in.FixTitles {
		re, err := regexp.Compile(pattern)
		if err != nil {
			// regexp의 오류는 패턴을 인용하므로 감싸지 않는다.
			return Measure{}, fmt.Errorf("followup.fix_titles[%d]: 정규식 문법이 맞지 않는다", i)
		}
		m.Followup.FixTitles = append(m.Followup.FixTitles, re)
	}
	return m, nil
}
