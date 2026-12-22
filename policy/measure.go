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

type measureDoc struct {
	Version  *int `yaml:"version"`
	Followup *struct {
		FixTitles []string `yaml:"fix_titles"`
		FixLabels []string `yaml:"fix_labels"`
	} `yaml:"followup"`
	Sample *SampleDoc `yaml:"sample"`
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
	m := Measure{Followup: Followup{FixLabels: in.FixLabels}, Sample: sample}
	for i, pattern := range in.FixTitles {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return Measure{}, fmt.Errorf("followup.fix_titles[%d]: %w", i, err)
		}
		m.Followup.FixTitles = append(m.Followup.FixTitles, re)
	}
	return m, nil
}
