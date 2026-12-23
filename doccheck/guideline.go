// Package doccheck은 설계서와 사고 보고서를 지침과 대조한 모델의 답을 검사한다.
// 모든 함수는 파일·git·모델에 접근하지 않는다.
package doccheck

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"

	"github.com/bot-loop/review-bot/policy"
)

const (
	maxTextBytes = 300 // 지침 문장. Clean 뒤의 바이트
	// 한 종류에 해당하는 항목 수. 결과 본문이 실행 요약에 들어가는 크기를 정한다.
	maxItemsPerKind = 50
)

var idRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}-[0-9]{2,4}$`)

// Guideline은 지침 항목 하나다.
type Guideline struct {
	ID    string
	Kinds []policy.DocumentKind
	Text  string
}

type guidelineDoc struct {
	Version *int `yaml:"version"`
	Items   []struct {
		ID        string                `yaml:"id"`
		AppliesTo []policy.DocumentKind `yaml:"applies_to"`
		Text      string                `yaml:"text"`
	} `yaml:"items"`
}

// ParseGuidelines는 지침 파일들을 준 순서대로 읽는다. 번호는 준 파일 전체에서 유일해야 한다.
// 오류 문구에는 순번과 고정 문구만 적는다. 쓰는 쪽의 내부 지침이 공개 로그에 나오지 않게 한다.
func ParseGuidelines(files [][]byte) ([]Guideline, error) {
	var out []Guideline
	seen := map[string]bool{}
	perKind := map[policy.DocumentKind]int{}
	for i, data := range files {
		fail := func(msg string) ([]Guideline, error) {
			return nil, fmt.Errorf("지침 파일 %d: %s", i+1, msg)
		}
		var doc guidelineDoc
		if err := yaml.Load(data, &doc, yaml.WithKnownFields()); err != nil {
			// 라이브러리의 문구에는 틀린 키와 값이 들어 있다.
			return fail("YAML을 해석할 수 없다(모르는 키나 형식 오류)")
		}
		if doc.Version == nil || *doc.Version != 1 {
			return fail("version은 1이어야 한다")
		}
		if len(doc.Items) == 0 {
			return fail("items가 비었다")
		}
		for j, in := range doc.Items {
			g := Guideline{ID: in.ID, Kinds: in.AppliesTo, Text: in.Text}
			err := checkGuideline(g)
			if err == nil && seen[g.ID] {
				err = errors.New("앞에 나온 id다")
			}
			if err != nil {
				return fail(fmt.Sprintf("항목 %d: %v", j+1, err))
			}
			seen[g.ID] = true
			for _, k := range g.Kinds {
				if perKind[k]++; perKind[k] > maxItemsPerKind {
					return fail(fmt.Sprintf("항목 %d: 한 종류에 해당하는 항목이 %d개를 넘었다", j+1, maxItemsPerKind))
				}
			}
			out = append(out, g)
		}
	}
	return out, nil
}

func checkGuideline(g Guideline) error {
	if !idRe.MatchString(g.ID) {
		return errors.New("id의 형식이 틀렸다(예: SEC-01)")
	}
	if len(g.Kinds) == 0 {
		return errors.New("applies_to가 비었다")
	}
	for i, k := range g.Kinds {
		if !k.Valid() || slices.Contains(g.Kinds[:i], k) {
			return errors.New("applies_to에 모르는 종류나 같은 종류 두 번이 있다")
		}
	}
	if g.Text != strings.TrimSpace(g.Text) || strings.ContainsFunc(g.Text, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) {
		return errors.New("text는 앞뒤 공백과 제어 문자가 없는 한 줄이어야 한다")
	}
	if clean := Clean(g.Text); clean == "" || len(clean) > maxTextBytes {
		return fmt.Errorf("text는 가린 뒤 1바이트 이상 %d바이트 이하여야 한다", maxTextBytes)
	}
	return nil
}

// For는 kind에 해당하는 항목만 남긴다.
func For(all []Guideline, kind policy.DocumentKind) []Guideline {
	var out []Guideline
	for _, g := range all {
		if slices.Contains(g.Kinds, kind) {
			out = append(out, g)
		}
	}
	return out
}

// RuleVersion은 documents.yaml의 판과 지침 파일 내용을 NUL로 이은 것의 SHA-256 앞 12자다.
func RuleVersion(documents string, files [][]byte) string {
	h := sha256.New()
	h.Write([]byte(documents)) // hash.Hash의 Write는 오류를 돌려주지 않는다
	for _, data := range files {
		h.Write([]byte{0})
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}
