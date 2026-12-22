package main

import (
	"fmt"
	"strings"

	"github.com/bot-loop/review-bot/policy"
)

// maxAuthorBytes는 author.md의 한도다. Actions는 한 단계의 요약이 1MiB를 넘으면 올리지 않는다.
const maxAuthorBytes = 900000

// authorSummary는 작성자용 실행 요약이다. 모델이 쓴 본문과 반례는 인용 블록 안에 둔다.
// 인용 블록이 끝나면 그 안에서 닫히지 않은 코드 블록도 끝나 다음 지적을 가리지 못한다.
// 한도를 넘기 전에 멈추고 남은 건수를 적는다.
func authorSummary(items []policy.Item, count string, pr int) string {
	var b strings.Builder
	b.WriteString("## 작성자용 자동 리뷰\n\nPR 대화에는 올리지 않은 결과입니다.\n\n" + count + "\n")
	rest := func(n int) string {
		return fmt.Sprintf("\n나머지 %d건은 실행 artifact reviewbot-result-pr%d에 있음\n", n, pr)
	}
	for i, it := range items {
		entry := authorEntry(it)
		// 뒤에 남는 지적이 있으면 안내 줄이 들어갈 자리를 남긴다.
		reserve := 0
		if left := len(items) - i - 1; left > 0 {
			reserve = len(rest(left))
		}
		if b.Len()+len(entry)+reserve > maxAuthorBytes {
			b.WriteString(rest(len(items) - i))
			break
		}
		b.WriteString(entry)
	}
	return b.String()
}

func authorEntry(it policy.Item) string {
	lines := fmt.Sprint(it.StartLine)
	if it.EndLine != it.StartLine {
		lines = fmt.Sprintf("%d-%d", it.StartLine, it.EndLine)
	}
	label, lead := labelAndLead(it)
	if lead != "" {
		lead += "\n\n"
	}
	out := fmt.Sprintf("\n### `%s:%s` [%s] %s (확신 %.2f)\n\n%s%s\n\n근거 줄: %s\n확인: %s\n",
		displayPath(it.Path), lines, label, it.Category, it.Confidence, lead, quote(it.Body),
		evidenceList(it), gradeNames[it.Grade])
	if it.Counterexample != "" {
		out += "\n" + quote("반례: "+it.Counterexample) + "\n"
	}
	return out
}

// quote는 모든 줄을 인용 블록에 넣는다. CommonMark는 \r 하나도 줄 끝으로 보므로 먼저 \n으로 바꾼다.
func quote(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return "> " + strings.ReplaceAll(s, "\n", "\n> ")
}
