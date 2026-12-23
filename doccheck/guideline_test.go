package doccheck

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/policy"
)

const (
	guideA = "version: 1\nitems:\n  - id: SEC-02\n    applies_to: [design]\n    text: 둘\n" +
		"  - id: SEC-01\n    applies_to: [design, incident]\n    text: 하나\n"
	guideB = "version: 1\nitems:\n  - id: ORG-01\n    applies_to: [incident]\n    text: 셋\n"
)

func TestParseGuidelines(t *testing.T) {
	files := [][]byte{[]byte(guideA), []byte(guideB)}
	got, err := ParseGuidelines(files)
	if err != nil {
		t.Fatal(err)
	}
	const design, incident = policy.DocumentDesign, policy.DocumentIncident
	want := []Guideline{
		{ID: "SEC-02", Kinds: []policy.DocumentKind{design}, Text: "둘"},
		{ID: "SEC-01", Kinds: []policy.DocumentKind{design, incident}, Text: "하나"},
		{ID: "ORG-01", Kinds: []policy.DocumentKind{incident}, Text: "셋"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("guidelines = %+v", got)
	}
	if d, i := For(got, design), For(got, incident); !reflect.DeepEqual(d, want[:2]) || !reflect.DeepEqual(i, want[1:]) {
		t.Errorf("design = %+v, incident = %+v", d, i)
	}

	version := RuleVersion("doc", files)
	if len(version) != 12 || version != RuleVersion("doc", files) {
		t.Errorf("version = %q", version)
	}
	for name, other := range map[string]string{
		"documents": RuleVersion("other", files),
		"content":   RuleVersion("doc", [][]byte{[]byte(guideA), []byte(guideB + "#\n")}),
		"order":     RuleVersion("doc", [][]byte{[]byte(guideB), []byte(guideA)}),
		"boundary":  RuleVersion("doc", [][]byte{[]byte(guideA + guideB)}),
	} {
		if other == version {
			t.Errorf("%s가 달라도 버전이 같다", name)
		}
	}
}

// manyItems는 design 항목 n개짜리 지침 파일이다.
func manyItems(prefix string, n int) string {
	var b strings.Builder
	b.WriteString("version: 1\nitems:\n")
	for i := range n {
		fmt.Fprintf(&b, "  - {id: %s-%02d, applies_to: [design], text: 문장}\n", prefix, i)
	}
	return b.String()
}

func TestParseGuidelinesRejects(t *testing.T) {
	replace := func(old, new string) []string {
		if !strings.Contains(guideB, old) {
			t.Fatalf("기준 파일에 %q가 없다", old)
		}
		return []string{strings.Replace(guideB, old, new, 1)}
	}
	for name, files := range map[string][]string{
		"empty":                  {""},
		"not_yaml":               {"{"},
		"two_documents":          {guideB + "---\n" + guideA},
		"version":                replace("version: 1", "version: 2"),
		"no_version":             replace("version: 1\n", ""),
		"no_items":               {"version: 1\n"},
		"empty_items":            {"version: 1\nitems: []\n"},
		"unknown_key":            {guideB + "extra: 1\n"},
		"unknown_item_key":       {guideB + "    severity: high\n"},
		"no_id":                  replace("id: ORG-01\n    ", ""),
		"lowercase_id":           replace("ORG-01", "org-01"),
		"one_digit_id":           replace("ORG-01", "ORG-1"),
		"five_digit_id":          replace("ORG-01", "ORG-00001"),
		"long_id":                replace("ORG-01", strings.Repeat("A", 17)+"-01"),
		"id_with_newline":        replace("ORG-01", `"ORG-01\n"`),
		"no_applies_to":          replace("    applies_to: [incident]\n", ""),
		"empty_applies_to":       replace("[incident]", "[]"),
		"unknown_kind":           replace("[incident]", "[memo]"),
		"same_kind_twice":        replace("[incident]", "[incident, incident]"),
		"no_text":                replace("    text: 셋\n", ""),
		"space_text":             replace("text: 셋", `text: " 셋"`),
		"two_line_text":          replace("text: 셋", `text: "셋\n넷"`),
		"line_separator_text":    replace("text: 셋", `text: "셋\u2028넷"`),
		"control_text":           replace("text: 셋", `text: "셋\u0007"`),
		"text_empty_after_clean": replace("text: 셋", `text: "[x]: y"`),
		"long_text":              replace("text: 셋", "text: "+strings.Repeat("a", 301)),
		"same_id_twice":          {guideA + "  - id: SEC-02\n    applies_to: [incident]\n    text: 넷\n"},
		"same_id_across_files":   {guideB, guideB},
		"51_items":               {manyItems("A", 51)},
		"51_items_across_files":  {manyItems("A", 50), manyItems("B", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			var data [][]byte
			for _, f := range files {
				data = append(data, []byte(f))
			}
			if got, err := ParseGuidelines(data); err == nil {
				t.Errorf("오류가 없다: %+v", got)
			}
		})
	}
	// 한도에 딱 맞는 값은 받는다.
	for name, text := range map[string]string{
		"300_bytes": replace("text: 셋", "text: "+strings.Repeat("a", 300))[0],
		"50_items":  manyItems("A", 50),
		"long_id":   replace("ORG-01", strings.Repeat("A", 16)+"-0001")[0],
	} {
		if _, err := ParseGuidelines([][]byte{[]byte(text)}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseGuidelinesHidesContent(t *testing.T) {
	const secret = "INTERNAL"
	for name, text := range map[string]string{
		"key":        guideB + "INTERNAL_KEY: 1\n",
		"item_key":   guideB + "    INTERNAL: 1\n",
		"type":       strings.Replace(guideB, "version: 1", "version: INTERNAL", 1),
		"syntax":     "INTERNAL: [\n",
		"id":         strings.Replace(guideB, "ORG-01", "INTERNAL", 1),
		"kind":       strings.Replace(guideB, "[incident]", "[INTERNAL]", 1),
		"text":       strings.Replace(guideB, "셋", `"INTERNAL\n"`, 1),
		"repeated":   guideB + "  - {id: INTERNAL-01, applies_to: [design], text: a}\n  - {id: INTERNAL-01, applies_to: [design], text: a}\n",
		"over_limit": manyItems(secret, 51),
	} {
		_, err := ParseGuidelines([][]byte{[]byte(guideA), []byte(text)})
		if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "\n") ||
			!strings.HasPrefix(err.Error(), "지침 파일 2: ") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestShippedSecurityGuidelines(t *testing.T) {
	data, err := os.ReadFile("../rules/guidelines/security.yaml")
	if err != nil {
		t.Fatal(err)
	}
	all, err := ParseGuidelines([][]byte{data})
	if err != nil {
		t.Fatal(err)
	}
	ids := func(kind policy.DocumentKind) string {
		var out []string
		for _, g := range For(all, kind) {
			out = append(out, strings.TrimPrefix(g.ID, "SEC-"))
		}
		return strings.Join(out, " ")
	}
	if d, i := ids(policy.DocumentDesign), ids(policy.DocumentIncident); d != "01 02 03 04 05 06 07 08 09 10" || i != "21 22 23 24 25 26 27" {
		t.Errorf("design = %s, incident = %s", d, i)
	}
}
