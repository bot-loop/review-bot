package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// documentsFile은 문서 지침 대조의 값 파일이다. 리뷰 규칙 판(Rules.Version)에 들어가지 않는다.
const documentsFile = "documents.yaml"

// maxDocuments는 한 실행에서 대조하는 문서 수의 상한이다. 결과 본문이 실행 요약에 들어가는 크기를 정한다.
const maxDocuments = 5

// DocumentKind는 지침과 대조할 문서의 종류다.
type DocumentKind string

const (
	DocumentDesign   DocumentKind = "design"
	DocumentIncident DocumentKind = "incident"
)

// Valid는 코드가 아는 종류인지 본다.
func (k DocumentKind) Valid() bool { return k == DocumentDesign || k == DocumentIncident }

// Documents는 documents.yaml이다. LoadDocuments로만 만든다.
type Documents struct {
	Version          string // 파일 내용의 SHA-256 앞 12자
	MaxDocuments     int    // 1~5
	MaxDocumentBytes int
	Limits           Finder // 지적 모델과 같은 세 한도
	kinds            []documentRule
}

type documentRule struct {
	kind  DocumentKind
	paths [][]string // '/'로 나눈 glob
}

type documentsDoc struct {
	Version *int `yaml:"version"`
	Kinds   []struct {
		Kind  DocumentKind `yaml:"kind"`
		Paths []string     `yaml:"paths"`
	} `yaml:"kinds"`
	MaxDocuments     *int `yaml:"max_documents"`
	MaxDocumentBytes *int `yaml:"max_document_bytes"`
	MaxInputBytes    *int `yaml:"max_input_bytes"`
	MaxOutputTokens  *int `yaml:"max_output_tokens"`
	TimeoutSeconds   *int `yaml:"timeout_seconds"`
}

// LoadDocuments는 dir의 documents.yaml을 읽는다. 오류의 모양은 Load와 같다.
func LoadDocuments(dir string) (Documents, error) {
	var doc documentsDoc
	data, err := loadFile(dir, documentsFile, &doc)
	if err != nil {
		return Documents{}, err
	}
	d, err := documentRules(doc)
	if err != nil {
		return Documents{}, fmt.Errorf("%s: %w", documentsFile, err)
	}
	sum := sha256.Sum256(data)
	d.Version = hex.EncodeToString(sum[:])[:12]
	return d, nil
}

func documentRules(doc documentsDoc) (Documents, error) {
	if err := checkVersion(doc.Version); err != nil {
		return Documents{}, err
	}
	if doc.MaxDocuments == nil || doc.MaxDocumentBytes == nil || doc.MaxInputBytes == nil ||
		doc.MaxOutputTokens == nil || doc.TimeoutSeconds == nil {
		return Documents{}, errors.New("max_documents, max_document_bytes, max_input_bytes, max_output_tokens, timeout_seconds가 모두 있어야 한다")
	}
	d := Documents{
		MaxDocuments: *doc.MaxDocuments, MaxDocumentBytes: *doc.MaxDocumentBytes,
		Limits: Finder{
			MaxInputBytes: *doc.MaxInputBytes, MaxOutputTokens: *doc.MaxOutputTokens, TimeoutSeconds: *doc.TimeoutSeconds,
		},
	}
	if d.MaxDocuments < 1 || d.MaxDocuments > maxDocuments {
		return Documents{}, fmt.Errorf("max_documents는 1 이상 %d 이하여야 한다", maxDocuments)
	}
	l := d.Limits
	if d.MaxDocumentBytes < 1 || l.MaxInputBytes < 1 || l.MaxOutputTokens < 1 || l.TimeoutSeconds < 1 || l.TimeoutSeconds > maxTimeoutSeconds {
		return Documents{}, fmt.Errorf("값은 1 이상이고 timeout_seconds는 %d 이하여야 한다", maxTimeoutSeconds)
	}

	if len(doc.Kinds) == 0 {
		return Documents{}, errors.New("kinds가 없다")
	}
	seen := map[DocumentKind]bool{}
	for i, in := range doc.Kinds {
		fail := func(msg string) (Documents, error) {
			return Documents{}, fmt.Errorf("kinds[%d]: %s", i, msg)
		}
		if !in.Kind.Valid() {
			return fail(fmt.Sprintf("kind는 %s나 %s여야 한다", DocumentDesign, DocumentIncident))
		}
		if seen[in.Kind] {
			return fail("앞에 나온 kind다")
		}
		seen[in.Kind] = true
		if len(in.Paths) == 0 {
			return fail("paths가 비었다")
		}
		rule := documentRule{kind: in.Kind}
		for j, pattern := range in.Paths {
			segs, err := compileGlob(pattern)
			if err != nil {
				return fail(fmt.Sprintf("paths[%d]: glob: %v", j, err))
			}
			rule.paths = append(rule.paths, segs)
		}
		d.kinds = append(d.kinds, rule)
	}
	return d, nil
}

// Kind는 경로에 처음 맞는 규칙의 종류다. 맞는 규칙이 없으면 대조할 문서가 아니다.
func (d Documents) Kind(path string) (kind DocumentKind, ok bool) {
	for _, rule := range d.kinds {
		for _, pattern := range rule.paths {
			if matchGlob(pattern, path) {
				return rule.kind, true
			}
		}
	}
	return "", false
}
