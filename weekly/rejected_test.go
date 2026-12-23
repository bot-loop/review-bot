package weekly

import (
	"strings"
	"testing"
)

const goodRejected = `version: 1
rejected:
  - id: disable:style
    by: reviewer-login
    date: 2026-12-23
    reason: 표본이 한 PR에 몰림
`

func TestRejectionsDecode(t *testing.T) {
	got, err := DecodeRejections([]byte(goodRejected + "  - {id: \"cap:security:medium\", by: a, date: \"2026-12-01\", reason: r}\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Rejection{
		{"disable:style", "reviewer-login", "2026-12-23", "표본이 한 PR에 몰림"},
		{"cap:security:medium", "a", "2026-12-01", "r"},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("거절 = %+v", got)
	}
	if got, err := DecodeRejections([]byte(fixture(t, "../../docs/proposals/rejected.yaml"))); err != nil || len(got) != 0 {
		t.Errorf("저장소의 거절 파일: %+v, %v", got, err)
	}
}

func TestRejectionsRejects(t *testing.T) {
	for _, c := range []struct{ name, old, new, want string }{
		{"no_id", "id: disable:style", "id: ''", "모두 있어야"},
		{"no_by", "    by: reviewer-login\n", "", "모두 있어야"},
		{"no_date", "    date: 2026-12-23\n", "", "모두 있어야"},
		{"blank_reason", "표본이 한 PR에 몰림", "'  '", "모두 있어야"},
		{"bot", "reviewer-login", "'dependabot[bot]'", "GitHub 계정"},
		{"bad_id", "disable:style", "style", "꼴"},
		{"bad_date", "2026-12-23", "12/23", "date"},
		{"null_entry", "  - id", "  - null\n  - id", "rejected[0]"},
		{"version", "version: 1", "version: 2", "version"},
		{"unknown_key", "version: 1", "version: 1\nextra: 1", "2번째 줄: 모르는 키"},
		{"no_list", goodRejected[len("version: 1\n"):], "", "rejected가 있어야"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeRejections([]byte(replaceOnce(t, goodRejected, c.old, c.new)))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, %q를 담아야 한다", err, c.want)
			}
		})
	}
}

func TestRejectionsParseErrorHidesInput(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"key", `"\eSECRETKEY": 1`, "1번째 줄: 모르는 키가 있다"},
		{"value", `version: "\eSECRETVALUE"`, "1번째 줄: 값의 형식이 맞지 않는다"},
		{"entry_key", goodRejected + "    \"\\eSECRET\": 1\n", "7번째 줄: 모르는 키가 있다"},
		{"alias", "version: *SECRET\n", "1번째 줄: 앵커나 별칭이 잘못됐다"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DecodeRejections([]byte(c.in)); err == nil || err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
}
