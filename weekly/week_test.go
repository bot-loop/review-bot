package weekly

import (
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestWeekBoundary(t *testing.T) {
	for at, want := range map[string]string{
		"2026-12-28T00:00:00Z": "2026-W53",
		"2027-01-03T23:59:59Z": "2026-W53",
		"2027-01-04T00:00:00Z": "2027-W01",
		// UTC로는 일요일 15시다.
		"2027-01-04T00:00:00+09:00": "2026-W53",
	} {
		if got := WeekOf(day(at)).String(); got != want {
			t.Errorf("WeekOf(%s) = %s, want %s", at, got, want)
		}
	}
	w, err := ParseWeek("2026-W53")
	if err != nil {
		t.Fatal(err)
	}
	if !w.Start().Equal(day("2026-12-28T00:00:00Z")) || !w.End().Equal(day("2027-01-04T00:00:00Z")) {
		t.Errorf("2026-W53 = [%s, %s)", w.Start(), w.End())
	}
	if got := w.Add(1); got != (Week{2027, 1}) {
		t.Errorf("Add(1) = %s", got)
	}
	if got := w.Add(-53); got != (Week{2025, 52}) {
		t.Errorf("Add(-53) = %s", got)
	}
}

func TestParseWeekRejects(t *testing.T) {
	for _, s := range []string{"2027-W53", "2026-W00", "2026-W54", "2026-W5", "2026-52", "2026-W52.yaml", ""} {
		if w, err := ParseWeek(s); err == nil {
			t.Errorf("ParseWeek(%q) = %s, 오류여야 한다", s, w)
		}
	}
}

// 주 이름은 라벨 파일 이름이나 명령줄에서 온다. 오류에 옮기지 않는다.
func TestParseWeekErrorOmitsInput(t *testing.T) {
	for in, want := range map[string]string{
		"sk-fake-1\x1b[31m\n": "주는 2026-W52 꼴이어야 한다",
		"2027-W53":            "그 해에 없는 주다",
	} {
		if _, err := ParseWeek(in); err == nil || err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
	}
}
