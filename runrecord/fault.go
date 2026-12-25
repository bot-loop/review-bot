package runrecord

import (
	"errors"
	"regexp"
	"strings"
)

var (
	// plainFault는 값을 인용하지 않는 검사 오류의 앞머리다. 속성 이름은 이 저장소와 bot-record의 코드가 정한다.
	plainFault = regexp.MustCompile(`^(리뷰 )?필수 속성 없음: |^허용 밖 속성 이름: |^원문 속성은 |^단계 이름 없음$|^단계 시각이 |^(실행|단계) (시작|끝)|^(도구|모델) 단계에 `)
	// valueFault는 "<속성> 값이 …: <값>" 꼴이다. 첫째 묶음까지만 남긴다.
	valueFault = regexp.MustCompile(`^([a-z0-9_.]+ 값[^:]*)`)
	// customerFault는 고객 데이터 오류다. 뒤에 제공자 이름이 온다.
	customerFault = regexp.MustCompile(`^(단계 \d+: )?고객 데이터를 외부 모델 제공자 `)
	// stepFault는 단계 오류의 앞머리다. 괄호 안은 run 파일에 적힌 단계 이름이다.
	stepFault = regexp.MustCompile(`^단계 \d+`)
)

// withoutValues는 bot-record의 검사 오류에서 값을 뺀다. 속성 이름, 단계 번호, 종류만 남는다.
func withoutValues(err error) error {
	var out []string
	var walk func(prefix string, err error)
	walk = func(prefix string, err error) {
		switch e := err.(type) {
		case interface{ Unwrap() []error }:
			for _, next := range e.Unwrap() {
				walk(prefix, next)
			}
		case interface{ Unwrap() error }:
			if next := e.Unwrap(); next != nil {
				if step := stepFault.FindString(err.Error()); step != "" {
					prefix += step + ": "
				}
				walk(prefix, next)
			}
		default:
			out = append(out, prefix+faultKind(err.Error()))
		}
	}
	walk("", err)
	return errors.New(strings.Join(out, "; "))
}

// faultKind는 값이 없는 문구다. 모르는 문구는 값이 섞였을 수 있어 옮기지 않는다.
func faultKind(msg string) string {
	if plainFault.MatchString(msg) {
		return msg
	}
	if m := valueFault.FindString(msg); m != "" {
		return m
	}
	if m := customerFault.FindStringSubmatch(msg); m != nil {
		return m[1] + "고객 데이터를 외부 모델 제공자로 보낸 기록"
	}
	return "bot-record 검사를 통과하지 못했다"
}
