package policy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodSample = `sample: {seed: 1, percent: 30, min_per_rule: 5}
`

const goodPropose = `propose: {min_labels: 10, min_outcomes: 20, precision_below: 0.65, outdated_below: 0.25, overrated_at_least: 0.3}
`

const goodMeasure = `version: 1
` + goodSample + goodPropose + `followup:
  fix_titles: ['^fix:']
  fix_labels: [bug]
`

func writeRules(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func withSample(sample string) string {
	return strings.Replace(goodMeasure, goodSample, "sample: "+sample+"\n", 1)
}

func withPropose(old, new string) string {
	return strings.Replace(goodMeasure, old, new, 1)
}

func TestShippedMeasure(t *testing.T) {
	m, err := LoadMeasure("../rules")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Sample{Seed: 1, Percent: 30, MinPerRule: 5}); m.Sample != want {
		t.Errorf("sample = %+v, want %+v", m.Sample, want)
	}
	wantPropose := Propose{MinLabels: 10, MinOutcomes: 20, PrecisionBelow: 0.65, OutdatedBelow: 0.25, OverratedAtLeast: 0.3}
	if m.Propose != wantPropose {
		t.Errorf("propose = %+v, want %+v", m.Propose, wantPropose)
	}
	signal := func(title string) bool {
		for _, re := range m.Followup.FixTitles {
			if re.MatchString(title) {
				return true
			}
		}
		return false
	}
	for title, want := range map[string]bool{
		"fix: nil 확인":                  true,
		"Hotfix(api)!: timeout":        true,
		"줄 번호 계산을 고칩니다 (#3)":           true,
		"prefix: 이름":                   false,
		"fixture 저장소를 더합니다":            false,
		"Revert \"Add feature\" (#12)": false,
	} {
		if signal(title) != want {
			t.Errorf("%q: %v, want %v", title, !want, want)
		}
	}
}

func TestLoadMeasureRejects(t *testing.T) {
	for name, body := range map[string]string{
		"version 없음":      goodSample + "followup:\n  fix_titles: [a]\n  fix_labels: [b]\n",
		"version 다름":      goodSample + "version: 2\nfollowup:\n  fix_titles: [a]\n  fix_labels: [b]\n",
		"followup 없음":     goodSample + "version: 1\n",
		"fix_titles 없음":   goodSample + "version: 1\nfollowup:\n  fix_labels: [b]\n",
		"fix_labels 없음":   goodSample + "version: 1\nfollowup:\n  fix_titles: [a]\n",
		"빈 정규식":           goodSample + "version: 1\nfollowup:\n  fix_titles: ['']\n  fix_labels: [b]\n",
		"빈 라벨":            goodSample + "version: 1\nfollowup:\n  fix_titles: [a]\n  fix_labels: ['']\n",
		"깨진 정규식":          goodSample + "version: 1\nfollowup:\n  fix_titles: ['(']\n  fix_labels: [b]\n",
		"모르는 키":           goodMeasure + "extra: 1\n",
		"followup 모르는 키":  goodMeasure + "  days: 3\n",
		"sample 없음":       "version: 1\nfollowup:\n  fix_titles: [a]\n  fix_labels: [b]\n",
		"seed 없음":         withSample("{percent: 30, min_per_rule: 5}"),
		"percent 없음":      withSample("{seed: 1, min_per_rule: 5}"),
		"percent 0":       withSample("{seed: 1, percent: 0, min_per_rule: 5}"),
		"percent 101":     withSample("{seed: 1, percent: 101, min_per_rule: 5}"),
		"min_per_rule 없음": withSample("{seed: 1, percent: 30}"),
		"min_per_rule 0":  withSample("{seed: 1, percent: 30, min_per_rule: 0}"),
		"sample 모르는 키":    withSample("{seed: 1, percent: 30, min_per_rule: 5, max: 1}"),
		"propose 없음":      withPropose(goodPropose, ""),
		"min_labels 없음":   withPropose("min_labels: 10, ", ""),
		"min_outcomes 0":  withPropose("min_outcomes: 20", "min_outcomes: 0"),
		"min_labels 0":    withPropose("min_labels: 10", "min_labels: 0"),
		"precision 0":     withPropose("precision_below: 0.65", "precision_below: 0"),
		"outdated 1 초과":   withPropose("outdated_below: 0.25", "outdated_below: 1.01"),
		"overrated NaN":   withPropose("overrated_at_least: 0.3", "overrated_at_least: .nan"),
		"propose 모르는 키":   withPropose("min_labels: 10", "max: 1, min_labels: 10"),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeRules(t, dir, measureFile, body)
			_, err := LoadMeasure(dir)
			var pathErr *fs.PathError
			if err == nil || errors.As(err, &pathErr) {
				t.Errorf("err = %v, 내용 오류여야 한다", err)
			}
		})
	}
	var pathErr *fs.PathError
	if _, err := LoadMeasure(t.TempDir()); !errors.As(err, &pathErr) {
		t.Errorf("파일 없음: %v", err)
	}
}

// 정규식 라이브러리의 오류는 패턴을 인용한다. 문구 전체를 비교해 값이 나오지 않는지 본다.
func TestLoadMeasureValueErrorHidesInput(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, measureFile, strings.Replace(goodMeasure, "['^fix:']", `["^fix:", "[\eghp_FAKESECRETVALUE"]`, 1))
	const want = "measure.yaml: followup.fix_titles[1]: 정규식 문법이 맞지 않는다"
	if _, err := LoadMeasure(dir); err == nil || err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestMeasureDoesNotChangeRuleVersion(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{severityFile, reviewFile} {
		data, err := os.ReadFile(filepath.Join("../rules", name))
		if err != nil {
			t.Fatal(err)
		}
		writeRules(t, dir, name, string(data))
	}
	version := func() string {
		r, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return r.Version()
	}
	before := version()
	writeRules(t, dir, measureFile, goodMeasure)
	if got := version(); got != before {
		t.Errorf("measure.yaml이 규칙 판을 바꿨다: %s -> %s", before, got)
	}
}
