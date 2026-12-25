// Package weekly는 주간 기록, 사람의 라벨, 라벨링 표본을 다루는 규칙 코드다. 파일·git·모델에 접근하지 않는다.
package weekly

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"
)

var weekRe = regexp.MustCompile(`^([0-9]{4})-W([0-9]{2})$`)

// Week는 ISO 8601 주다. 경계는 UTC 월요일 00:00이고 시작은 포함, 끝은 제외한다.
type Week struct{ Year, Num int }

// ParseWeek는 "2026-W52" 꼴을 읽는다. 그 해에 없는 주는 오류다. 오류에 s를 적지 않는다.
func ParseWeek(s string) (Week, error) {
	m := weekRe.FindStringSubmatch(s)
	if m == nil {
		return Week{}, errors.New("주는 2026-W52 꼴이어야 한다")
	}
	// 정규식이 숫자만 통과시켜 Atoi는 실패하지 않는다.
	year, _ := strconv.Atoi(m[1])
	num, _ := strconv.Atoi(m[2])
	w := Week{Year: year, Num: num}
	if WeekOf(w.Start()) != w {
		return Week{}, errors.New("그 해에 없는 주다")
	}
	return w, nil
}

// WeekOf는 t가 속한 주다. t의 시간대와 관계없이 UTC로 본다.
func WeekOf(t time.Time) Week {
	year, num := t.UTC().ISOWeek()
	return Week{Year: year, Num: num}
}

func (w Week) String() string { return fmt.Sprintf("%04d-W%02d", w.Year, w.Num) }

// Start는 이 주 월요일 00:00 UTC다.
func (w Week) Start() time.Time {
	// 1월 4일은 언제나 1주에 든다.
	jan4 := time.Date(w.Year, time.January, 4, 0, 0, 0, 0, time.UTC)
	sinceMonday := (int(jan4.Weekday()) + 6) % 7
	return jan4.AddDate(0, 0, 7*(w.Num-1)-sinceMonday)
}

// End는 다음 주의 Start다.
func (w Week) End() time.Time { return w.Start().AddDate(0, 0, 7) }

// Add는 n주 뒤(음수면 앞)의 주다.
func (w Week) Add(n int) Week { return WeekOf(w.Start().AddDate(0, 0, 7*n)) }
