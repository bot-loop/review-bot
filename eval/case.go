// Package eval은 정답 PR 세트를 읽고 지적을 기대 지적과 대조해 두 설정을 짝지어 비교한다.
// 판정 함수는 순수 함수다. 파일은 Load만 읽는다.
package eval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/internal/strictyaml"
)

// 사례 폴더의 파일 이름.
const (
	caseFile     = "case.yaml"
	patchFile    = "change.patch"
	expectedFile = "expected.yaml"
)

const (
	maxPatchBytes = 20 << 20
	maxYAMLBytes  = 1 << 20
)

var (
	// 사례 이름과 기대 지적 id에 함께 쓴다.
	nameRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	repositoryRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	shaRe        = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	// GitHub 계정 이름. 대괄호가 없어 "이름[bot]" 꼴의 봇 계정은 통과하지 못한다.
	accountRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
)

// Case는 정답 PR 하나다. ApprovedBy가 비면 초안이다.
type Case struct {
	Name, Repository, BaseSHA, HeadSHA, Origin, License string
	ApprovedBy                                          []string
	Patch                                               []byte
	Expected                                            []Expected
}

// Expected는 사람이 정한 기대 지적 하나다.
type Expected struct {
	ID, Path           string
	StartLine, EndLine int
	Category, Note     string
}

type caseDoc struct {
	Version    int    `yaml:"version"`
	Repository string `yaml:"repository"`
	BaseSHA    string `yaml:"base_sha"`
	HeadSHA    string `yaml:"head_sha"`
	Origin     string `yaml:"origin"`
	License    string `yaml:"license"`
}

// 빠진 키와 빈 목록을 구분하려고 포인터로 받는다.
type expectedDoc struct {
	Version    int       `yaml:"version"`
	ApprovedBy *[]string `yaml:"approved_by"`
	Findings   *[]struct {
		ID        string `yaml:"id"`
		Path      string `yaml:"path"`
		StartLine *int   `yaml:"start_line"`
		EndLine   *int   `yaml:"end_line"`
		Category  string `yaml:"category"`
		Note      string `yaml:"note"`
	} `yaml:"findings"`
}

// Load는 dir의 사례를 이름 순으로 읽는다. 하나라도 틀리면 오류다.
// 읽기 실패는 *fs.PathError를 감싸고, 그 밖의 오류는 내용이 틀린 것이다.
func Load(dir string) ([]Case, error) {
	entries, err := os.ReadDir(dir) // 이름 순
	if err != nil {
		return nil, err
	}
	var out []Case
	for i, e := range entries {
		name := e.Name()
		if name == "README.md" && !e.IsDir() {
			continue
		}
		if !e.IsDir() || !nameRe.MatchString(name) {
			// 이름은 PR 작성자가 쓴 값이라 옮기지 않는다.
			return nil, fmt.Errorf("이름 순 %d번째 항목: 정답 폴더에는 README.md와 사례 폴더만 둔다. 사례 이름은 소문자·숫자·-로 64자까지다", i+1)
		}
		c, err := loadCase(filepath.Join(dir, name), name)
		if err != nil {
			return nil, fmt.Errorf("사례 %s: %w", name, err)
		}
		out = append(out, c)
	}
	return out, nil
}

func loadCase(dir, name string) (Case, error) {
	var none Case
	entries, err := os.ReadDir(dir)
	if err != nil {
		return none, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	// ReadDir와 want가 모두 이름 순이다.
	want := []string{caseFile, patchFile, expectedFile}
	if len(entries) != len(want) || !slices.Equal(names, want) {
		return none, fmt.Errorf("파일은 %s 셋이어야 한다", strings.Join(want, ", "))
	}

	var meta caseDoc
	if err := loadYAML(dir, caseFile, &meta); err != nil {
		return none, err
	}
	switch {
	case meta.Version != 1:
		return none, fmt.Errorf("%s: version은 1이어야 한다", caseFile)
	case !repositoryRe.MatchString(meta.Repository):
		return none, fmt.Errorf("%s: repository는 owner/name이어야 한다", caseFile)
	case !shaRe.MatchString(meta.BaseSHA) || !shaRe.MatchString(meta.HeadSHA):
		return none, fmt.Errorf("%s: base_sha와 head_sha는 커밋 해시여야 한다", caseFile)
	case meta.Origin != "synthetic" && meta.Origin != "history":
		return none, fmt.Errorf("%s: origin은 synthetic이나 history여야 한다", caseFile)
	case strings.TrimSpace(meta.License) == "":
		return none, fmt.Errorf("%s: license가 없다", caseFile)
	}

	patch, err := readFile(dir, patchFile, maxPatchBytes)
	if err != nil {
		return none, err
	}
	diff, err := finding.ParseDiff(bytes.NewReader(patch))
	if err != nil {
		return none, fmt.Errorf("%s: %w", patchFile, err)
	}

	var doc expectedDoc
	if err := loadYAML(dir, expectedFile, &doc); err != nil {
		return none, err
	}
	findings, err := expected(diff, doc)
	if err != nil {
		return none, fmt.Errorf("%s: %w", expectedFile, err)
	}
	return Case{
		Name: name, Repository: meta.Repository, BaseSHA: meta.BaseSHA, HeadSHA: meta.HeadSHA,
		Origin: meta.Origin, License: meta.License, ApprovedBy: *doc.ApprovedBy, Patch: patch, Expected: findings,
	}, nil
}

// expected는 기대 지적이 봇 지적과 같은 검사를 통과하는지 본다. 통과하지 못하는 자리는 어떤 모델도 맞힐 수 없다.
func expected(diff finding.Diff, doc expectedDoc) ([]Expected, error) {
	if doc.Version != 1 {
		return nil, errors.New("version은 1이어야 한다")
	}
	if doc.ApprovedBy == nil || doc.Findings == nil {
		return nil, errors.New("approved_by와 findings가 있어야 한다")
	}
	for _, by := range *doc.ApprovedBy {
		if !accountRe.MatchString(by) {
			return nil, errors.New("approved_by는 사람의 GitHub 계정 이름이어야 한다")
		}
	}

	var file finding.File
	seen := map[string]bool{}
	for i, f := range *doc.Findings {
		if !nameRe.MatchString(f.ID) || seen[f.ID] {
			return nil, fmt.Errorf("findings[%d]: id는 겹치지 않는 소문자·숫자·- 이름이어야 한다", i)
		}
		seen[f.ID] = true
		confidence, evidence := 1.0, []int{}
		if f.StartLine != nil {
			evidence = append(evidence, *f.StartLine)
		}
		// 본문은 id다. 기대 지적끼리 같은 지적으로 걸리지 않는다.
		raw, err := json.Marshal(finding.Input{
			Path: f.Path, StartLine: f.StartLine, EndLine: f.EndLine, Severity: string(finding.SeverityLow),
			Category: f.Category, Confidence: &confidence, Body: f.ID, EvidenceLines: evidence,
		})
		if err != nil {
			return nil, err
		}
		file.Findings = append(file.Findings, raw)
	}
	if rejected := finding.Validate(diff, file).Rejected; len(rejected) > 0 {
		r := rejected[0]
		return nil, fmt.Errorf("findings[%d]: 봇 지적이 될 수 없는 자리다 %v", r.Index, r.Reasons)
	}

	out := make([]Expected, 0, len(*doc.Findings))
	for _, f := range *doc.Findings {
		out = append(out, Expected{
			ID: f.ID, Path: f.Path, StartLine: *f.StartLine, EndLine: *f.EndLine, Category: f.Category, Note: f.Note,
		})
	}
	return out, nil
}

func loadYAML(dir, name string, v any) error {
	data, err := readFile(dir, name, maxYAMLBytes)
	if err != nil {
		return err
	}
	if err := strictyaml.Load(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func readFile(dir, name string, limit int64) (data []byte, err error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: 크기 한도(%d바이트)를 넘었다", name, limit)
	}
	return data, nil
}
