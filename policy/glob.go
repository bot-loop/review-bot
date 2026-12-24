package policy

import (
	"errors"
	"path"
	"strings"
)

// compileGlob은 패턴을 '/'로 나누고 조각마다 문법을 확인한다. 오류에 패턴을 넣지 않는다.
func compileGlob(pattern string) ([]string, error) {
	// 빈 패턴은 어떤 경로와도 맞지 않아 규칙이 조용히 빠진다.
	if pattern == "" {
		return nil, errors.New("빈 패턴")
	}
	segs := strings.Split(pattern, "/")
	for _, s := range segs {
		// diff 경로에는 빈 조각이 없다. 받으면 오타 난 규칙이 조용히 빠진다.
		if s == "" {
			return nil, errors.New("빈 조각")
		}
		if _, err := path.Match(s, ""); err != nil {
			return nil, err
		}
	}
	return segs, nil
}

// matchGlob은 조각 단위로 비교한다. "**" 조각은 0개 이상의 조각과 맞는다.
// 마지막 "**" 자리만 기억하고 되돌아가므로 비교 횟수가 (패턴 조각 수)×(경로 조각 수)를 넘지 않는다.
func matchGlob(pattern []string, name string) bool {
	parts := strings.Split(name, "/")
	p, n := 0, 0
	star, resume := -1, 0
	for n < len(parts) {
		switch {
		case p < len(pattern) && pattern[p] == "**":
			star, resume = p, n
			p++
		case p < len(pattern) && matchSegment(pattern[p], parts[n]):
			p++
			n++
		case star >= 0:
			resume++
			p, n = star+1, resume
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == "**" {
		p++
	}
	return p == len(pattern)
}

func matchSegment(pattern, part string) bool {
	ok, err := path.Match(pattern, part)
	return err == nil && ok // 잘못된 패턴은 compileGlob에서 이미 걸렀다
}
