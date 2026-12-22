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
}

// Followup은 머지 뒤 후속 변경을 수정으로 보는 신호다.
type Followup struct {
	FixTitles []*regexp.Regexp
	FixLabels []string
}

type measureDoc struct {
	Version  *int `yaml:"version"`
	Followup *struct {
		FixTitles []string `yaml:"fix_titles"`
		FixLabels []string `yaml:"fix_labels"`
	} `yaml:"followup"`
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
	m := Measure{Followup: Followup{FixLabels: in.FixLabels}}
	for i, pattern := range in.FixTitles {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return Measure{}, fmt.Errorf("followup.fix_titles[%d]: %w", i, err)
		}
		m.Followup.FixTitles = append(m.Followup.FixTitles, re)
	}
	return m, nil
}
