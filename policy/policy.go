// Package policy는 rules/의 규칙 파일을 읽어 지적의 심각도, 표현, 중복을 정한다. 판정 함수는 순수 함수다.
package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/internal/strictyaml"
)

// 규칙 파일 이름.
const (
	severityFile = "severity.yaml"
	reviewFile   = "review.yaml"
)

// Rules는 검사를 통과한 규칙 한 벌이다. Load로만 만든다.
type Rules struct {
	version           string
	severity          []severityRule
	confidenceBelow   float64
	similarityAtLeast float64
	finder            Finder
	verifier          Verifier
	audience          Audience
	maxRunsPerPR      int
}

// Audience는 지적을 먼저 보여 줄 대상이다.
type Audience string

const (
	AudienceAuthor   Audience = "author"   // 작성자용 실행 요약
	AudienceEveryone Audience = "everyone" // PR 리뷰와 줄 댓글
)

// Finder는 지적 모델 호출의 한도다.
type Finder struct {
	MaxInputBytes   int // 시스템 지시와 입력을 합친 바이트
	MaxOutputTokens int
	TimeoutSeconds  int
}

// Verifier는 검증 모델 호출의 한도다.
type Verifier struct {
	MaxFindings     int // 한 실행에서 검증하는 지적 수
	MaxFileBytes    int
	MaxOutputTokens int
	TimeoutSeconds  int // 모든 호출에 함께 건다
}

type severityRule struct {
	paths    [][]string // '/'로 나눈 glob
	max, min finding.Severity
}

// 규칙 파일의 모양. 빠진 키를 구분하려고 포인터로 받는다.
type severityDoc struct {
	Version *int `yaml:"version"`
	Rules   *[]struct {
		Paths []string          `yaml:"paths"`
		Max   *finding.Severity `yaml:"max"`
		Min   *finding.Severity `yaml:"min"`
	} `yaml:"rules"`
}

type reviewDoc struct {
	Version  *int `yaml:"version"`
	Question *struct {
		ConfidenceBelow *float64 `yaml:"confidence_below"`
	} `yaml:"question"`
	Duplicate *struct {
		SimilarityAtLeast *float64 `yaml:"similarity_at_least"`
	} `yaml:"duplicate"`
	Finder *struct {
		MaxInputBytes   *int `yaml:"max_input_bytes"`
		MaxOutputTokens *int `yaml:"max_output_tokens"`
		TimeoutSeconds  *int `yaml:"timeout_seconds"`
	} `yaml:"finder"`
	Verifier *struct {
		MaxFindings     *int `yaml:"max_findings"`
		MaxFileBytes    *int `yaml:"max_file_bytes"`
		MaxOutputTokens *int `yaml:"max_output_tokens"`
		TimeoutSeconds  *int `yaml:"timeout_seconds"`
	} `yaml:"verifier"`
	Publish *struct {
		Audience *Audience `yaml:"audience"`
	} `yaml:"publish"`
	Rerun *struct {
		MaxRunsPerPR *int `yaml:"max_runs_per_pr"`
	} `yaml:"rerun"`
}

// maxTimeoutSeconds는 모델 호출 시간 제한의 상한이다.
const maxTimeoutSeconds = 900

// MaxVerifierFindings는 verifier.max_findings의 상한이다. 응답 한도까지 채운 판정이 이 수만큼 있어도 verdicts.json이
// 분석 artifact의 항목 한도 1MiB를 넘지 않는 가장 큰 값이다. 판정의 길이 한도나 지적 수 한도를 바꾸면 다시 잰다.
const MaxVerifierFindings = 23

// Load는 dir의 severity.yaml과 review.yaml을 읽는다. 읽기 실패는 *fs.PathError를 감싸고,
// 그 밖의 오류는 내용이 틀린 것이다. 내용 오류는 위치와 종류만 적고 값을 옮기지 않는다.
// 모든 키가 필수이고 기본값은 없다.
func Load(dir string) (Rules, error) {
	var none Rules
	var sev severityDoc
	sevData, err := loadFile(dir, severityFile, &sev)
	if err != nil {
		return none, err
	}
	var rev reviewDoc
	revData, err := loadFile(dir, reviewFile, &rev)
	if err != nil {
		return none, err
	}

	var r Rules
	if r.severity, err = severityRules(sev); err != nil {
		return none, fmt.Errorf("%s: %w", severityFile, err)
	}
	if r.confidenceBelow, err = confidenceBelow(rev); err != nil {
		return none, fmt.Errorf("%s: %w", reviewFile, err)
	}
	if r.similarityAtLeast, err = similarityAtLeast(rev); err != nil {
		return none, fmt.Errorf("%s: %w", reviewFile, err)
	}
	if r.finder, err = finderLimits(rev); err != nil {
		return none, fmt.Errorf("%s: %w", reviewFile, err)
	}
	if r.verifier, err = verifierLimits(rev); err != nil {
		return none, fmt.Errorf("%s: %w", reviewFile, err)
	}
	if r.audience, err = publishAudience(rev); err != nil {
		return none, fmt.Errorf("%s: %w", reviewFile, err)
	}
	if r.maxRunsPerPR, err = maxRunsPerPR(rev); err != nil {
		return none, fmt.Errorf("%s: %w", reviewFile, err)
	}
	sum := sha256.Sum256([]byte(string(sevData) + "\x00" + string(revData)))
	r.version = hex.EncodeToString(sum[:])[:12]
	return r, nil
}

// Version은 규칙 판(두 파일 내용의 SHA-256 앞 12자)이다.
func (r Rules) Version() string { return r.version }

// Finder는 지적 모델 호출의 한도다.
func (r Rules) Finder() Finder { return r.finder }

// Verifier는 검증 모델의 한도다.
func (r Rules) Verifier() Verifier { return r.verifier }

// Audience는 지적의 표시 대상이다.
func (r Rules) Audience() Audience { return r.audience }

// MaxRunsPerPR은 PR 하나에서 모델 단계까지 가는 실행의 상한이다.
func (r Rules) MaxRunsPerPR() int { return r.maxRunsPerPR }

func loadFile(dir, name string, v any) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	if err := strictyaml.Load(data, v); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return data, nil
}

func checkVersion(v *int) error {
	if v == nil || *v != 1 {
		return errors.New("version은 1이어야 한다")
	}
	return nil
}

func severityRules(doc severityDoc) ([]severityRule, error) {
	if err := checkVersion(doc.Version); err != nil {
		return nil, err
	}
	if doc.Rules == nil {
		return nil, errors.New("rules가 없다")
	}
	var out []severityRule
	for i, in := range *doc.Rules {
		fail := func(msg string) ([]severityRule, error) {
			return nil, fmt.Errorf("rules[%d]: %s", i, msg)
		}
		if len(in.Paths) == 0 {
			return fail("paths가 비었다")
		}
		if in.Max == nil && in.Min == nil {
			return fail("max와 min이 모두 없다")
		}
		var rule severityRule
		for j, pattern := range in.Paths {
			segs, err := compileGlob(pattern)
			if err != nil {
				return fail(fmt.Sprintf("paths[%d]: glob: %v", j, err))
			}
			rule.paths = append(rule.paths, segs)
		}
		for _, b := range []struct {
			key string
			in  *finding.Severity
			out *finding.Severity
		}{{"max", in.Max, &rule.max}, {"min", in.Min, &rule.min}} {
			if b.in == nil {
				continue
			}
			if b.in.Rank() == 0 {
				return fail(b.key + ": 모르는 심각도")
			}
			*b.out = *b.in
		}
		if in.Max != nil && in.Min != nil && rule.min.Rank() > rule.max.Rank() {
			return fail("min이 max보다 높다")
		}
		out = append(out, rule)
	}
	return out, nil
}

func confidenceBelow(doc reviewDoc) (float64, error) {
	if err := checkVersion(doc.Version); err != nil {
		return 0, err
	}
	if doc.Question == nil || doc.Question.ConfidenceBelow == nil {
		return 0, errors.New("question.confidence_below가 없다")
	}
	// !(0 <= v <= 1) 꼴이라 NaN도 걸린다.
	v := *doc.Question.ConfidenceBelow
	if !(v >= 0 && v <= 1) {
		return 0, errors.New("question.confidence_below는 0~1이어야 한다")
	}
	return v, nil
}

// similarityAtLeast는 checkVersion을 지난 문서에서 중복 문턱을 읽는다.
func similarityAtLeast(doc reviewDoc) (float64, error) {
	if doc.Duplicate == nil || doc.Duplicate.SimilarityAtLeast == nil {
		return 0, errors.New("duplicate.similarity_at_least가 없다")
	}
	// 0이면 줄만 겹쳐도 중복이 된다. !(0 < v <= 1) 꼴이라 NaN도 걸린다.
	v := *doc.Duplicate.SimilarityAtLeast
	if !(v > 0 && v <= 1) {
		return 0, errors.New("duplicate.similarity_at_least는 0보다 크고 1 이하여야 한다")
	}
	return v, nil
}

// finderLimits는 checkVersion을 지난 문서에서 지적 모델의 한도를 읽는다.
func finderLimits(doc reviewDoc) (Finder, error) {
	in := doc.Finder
	if in == nil || in.MaxInputBytes == nil || in.MaxOutputTokens == nil || in.TimeoutSeconds == nil {
		return Finder{}, errors.New("finder의 max_input_bytes, max_output_tokens, timeout_seconds가 모두 있어야 한다")
	}
	f := Finder{MaxInputBytes: *in.MaxInputBytes, MaxOutputTokens: *in.MaxOutputTokens, TimeoutSeconds: *in.TimeoutSeconds}
	if f.MaxInputBytes < 1 || f.MaxOutputTokens < 1 || f.TimeoutSeconds < 1 || f.TimeoutSeconds > maxTimeoutSeconds {
		return Finder{}, fmt.Errorf("finder의 값은 1 이상이고 timeout_seconds는 %d 이하여야 한다", maxTimeoutSeconds)
	}
	return f, nil
}

// verifierLimits는 checkVersion을 지난 문서에서 검증 모델의 한도를 읽는다.
func verifierLimits(doc reviewDoc) (Verifier, error) {
	in := doc.Verifier
	if in == nil || in.MaxFindings == nil || in.MaxFileBytes == nil || in.MaxOutputTokens == nil || in.TimeoutSeconds == nil {
		return Verifier{}, errors.New("verifier의 max_findings, max_file_bytes, max_output_tokens, timeout_seconds가 모두 있어야 한다")
	}
	v := Verifier{
		MaxFindings: *in.MaxFindings, MaxFileBytes: *in.MaxFileBytes,
		MaxOutputTokens: *in.MaxOutputTokens, TimeoutSeconds: *in.TimeoutSeconds,
	}
	if v.MaxFindings < 1 || v.MaxFileBytes < 1 || v.MaxOutputTokens < 1 || v.TimeoutSeconds < 1 || v.TimeoutSeconds > maxTimeoutSeconds {
		return Verifier{}, fmt.Errorf("verifier의 값은 1 이상이고 timeout_seconds는 %d 이하여야 한다", maxTimeoutSeconds)
	}
	if v.MaxFindings > MaxVerifierFindings {
		return Verifier{}, fmt.Errorf("verifier.max_findings는 %d 이하여야 한다", MaxVerifierFindings)
	}
	return v, nil
}

// publishAudience는 checkVersion을 지난 문서에서 표시 대상을 읽는다.
func publishAudience(doc reviewDoc) (Audience, error) {
	if doc.Publish == nil || doc.Publish.Audience == nil {
		return "", errors.New("publish.audience가 없다")
	}
	v := *doc.Publish.Audience
	if v != AudienceAuthor && v != AudienceEveryone {
		return "", fmt.Errorf("publish.audience는 %s나 %s여야 한다", AudienceAuthor, AudienceEveryone)
	}
	return v, nil
}

// maxRunsPerPR은 checkVersion을 지난 문서에서 재리뷰 상한을 읽는다.
func maxRunsPerPR(doc reviewDoc) (int, error) {
	if doc.Rerun == nil || doc.Rerun.MaxRunsPerPR == nil {
		return 0, errors.New("rerun.max_runs_per_pr이 없다")
	}
	v := *doc.Rerun.MaxRunsPerPR
	if v < 1 {
		return 0, errors.New("rerun.max_runs_per_pr은 1 이상이어야 한다")
	}
	return v, nil
}
