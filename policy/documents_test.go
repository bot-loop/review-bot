package policy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testDocuments = `version: 1
kinds:
  - kind: design
    paths: ["**/docs/design/**/*.md"]
  - kind: incident
    paths: ["**/docs/incidents/**/*.md", "**/docs/design/incident-*.md"]
max_documents: 5
max_document_bytes: 200
max_input_bytes: 100
max_output_tokens: 50
timeout_seconds: 900
`

func loadDocumentsText(t *testing.T, text string) (Documents, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "documents.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadDocuments(dir)
}

func TestLoadDocuments(t *testing.T) {
	d, err := loadDocumentsText(t, testDocuments)
	if err != nil || len(d.Version) != 12 || d.MaxDocuments != 5 || d.MaxDocumentBytes != 200 ||
		d.Limits != (Finder{MaxInputBytes: 100, MaxOutputTokens: 50, TimeoutSeconds: 900}) {
		t.Fatalf("documents=%+v err=%v", d, err)
	}
	other, err := loadDocumentsText(t, testDocuments+"# 주석\n")
	if err != nil || other.Version == d.Version {
		t.Errorf("내용이 달라도 버전이 같다: %q %v", other.Version, err)
	}
	if shipped, err := LoadDocuments("../rules"); err != nil || shipped.MaxDocuments != 5 {
		t.Errorf("rules/documents.yaml: %+v %v", shipped, err)
	}
	var pathErr *fs.PathError
	if _, err := LoadDocuments(t.TempDir()); !errors.As(err, &pathErr) {
		t.Errorf("파일 없음: %v", err)
	}
}

func TestLoadDocumentsRejects(t *testing.T) {
	replace := func(old, new string) string {
		if !strings.Contains(testDocuments, old) {
			t.Fatalf("기준 파일에 %q가 없다", old)
		}
		return strings.Replace(testDocuments, old, new, 1)
	}
	for name, text := range map[string]string{
		"version":                 replace("version: 1", "version: 2"),
		"no_version":              replace("version: 1\n", ""),
		"unknown_key":             testDocuments + "extra: 1\n",
		"unknown_rule_key":        replace("  - kind: design", "  - kind: design\n    title: x"),
		"no_kinds":                "version: 1\n" + testDocuments[strings.Index(testDocuments, "max_documents"):],
		"empty_paths":             replace(`["**/docs/design/**/*.md"]`, "[]"),
		"no_paths":                replace("    paths: [\"**/docs/design/**/*.md\"]\n", ""),
		"bad_glob":                replace(`["**/docs/design/**/*.md"]`, `["docs/[a"]`),
		"unknown_kind":            replace("kind: design", "kind: memo"),
		"no_kind":                 replace("- kind: design\n    paths", "- paths"),
		"same_kind_twice":         replace("kind: incident", "kind: design"),
		"no_max_documents":        replace("max_documents: 5\n", ""),
		"six_documents":           replace("max_documents: 5", "max_documents: 6"),
		"zero_documents":          replace("max_documents: 5", "max_documents: 0"),
		"no_max_document_bytes":   replace("max_document_bytes: 200\n", ""),
		"zero_max_document_bytes": replace("max_document_bytes: 200", "max_document_bytes: 0"),
		"no_max_input_bytes":      replace("max_input_bytes: 100\n", ""),
		"zero_max_input_bytes":    replace("max_input_bytes: 100", "max_input_bytes: 0"),
		"no_max_output_tokens":    replace("max_output_tokens: 50\n", ""),
		"zero_max_output_tokens":  replace("max_output_tokens: 50", "max_output_tokens: 0"),
		"no_timeout":              replace("timeout_seconds: 900\n", ""),
		"zero_timeout":            replace("timeout_seconds: 900", "timeout_seconds: 0"),
		"long_timeout":            replace("timeout_seconds: 900", "timeout_seconds: 901"),
	} {
		t.Run(name, func(t *testing.T) {
			if d, err := loadDocumentsText(t, text); err == nil {
				t.Errorf("오류가 없다: %+v", d)
			}
		})
	}
}

// 문구 전체를 비교해 값이 나오지 않는지 본다.
func TestLoadDocumentsValueErrorHidesInput(t *testing.T) {
	const secret = `\eghp_FAKESECRETVALUE`
	for _, c := range []struct{ name, old, new, want string }{
		{"glob", `"**/docs/design/incident-*.md"`, `"` + secret + `["`, "documents.yaml: kinds[1]: paths[1]: glob: syntax error in pattern"},
		{"kind", "kind: design", `kind: "` + secret + `"`, "documents.yaml: kinds[0]: kind는 design나 incident여야 한다"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := loadDocumentsText(t, strings.Replace(testDocuments, c.old, c.new, 1)); err == nil || err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
}

func TestDocumentKind(t *testing.T) {
	shipped, err := LoadDocuments("../rules")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]DocumentKind{
		"docs/design/a.md":              DocumentDesign,
		"docs/design/README.md":         DocumentDesign,
		"services/pay/docs/design/a.md": DocumentDesign,
		"docs/design/결제.md":             DocumentDesign,
		"docs/designs/a.md":             DocumentDesign,
		"docs/rfc/x/a.md":               DocumentDesign,
		"docs/decisions/0001.md":        DocumentDesign,
		"docs/incidents/2026/12/a.md":   DocumentIncident,
		"docs/postmortems/a.md":         DocumentIncident,
		"docs/design.md":                "",
		"docs/design/a.png":             "",
		"README.md":                     "",
	} {
		if kind, ok := shipped.Kind(path); kind != want || ok != (want != "") {
			t.Errorf("Kind(%q) = %q %v, want %q", path, kind, ok, want)
		}
	}
	both, err := loadDocumentsText(t, testDocuments)
	if err != nil {
		t.Fatal(err)
	}
	if kind, _ := both.Kind("docs/design/incident-1.md"); kind != DocumentDesign {
		t.Errorf("두 규칙에 맞으면 위의 것이어야 한다: %q", kind)
	}
}
