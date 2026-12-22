package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/verify"
)

func authorItem(path, body string) policy.Item {
	return policy.Item{
		Finding: finding.Finding{
			Path: path, StartLine: 1, EndLine: 1, Severity: finding.SeverityHigh, Category: "correctness",
			Confidence: 0.9, Body: body, EvidenceLines: []int{1},
		},
		Form: policy.Statement, Grade: verify.ConfirmedBySource,
	}
}

func TestAuthorSummaryIsolatesBodies(t *testing.T) {
	// 닫히지 않은 코드 블록, \r과 \r\n 줄 끝, 빈 줄
	first := authorItem("a.go", "```\ncode\r### 가짜 머리\r\n\n끝")
	first.Counterexample = "~~~\n반례 둘째 줄"
	out := authorSummary([]policy.Item{first, authorItem("b.go", "다음")}, "2건", 7)

	_, rest, ok := strings.Cut(out, "### `a.go:1` [high] correctness (확신 0.90)\n")
	block, _, ok2 := strings.Cut(rest, "### `b.go:1`")
	if !ok || !ok2 {
		t.Fatalf("지적 머리가 없다: %q", out)
	}
	want := "\n> ```\n> code\n> ### 가짜 머리\n> \n> 끝\n\n근거 줄: 1\n확인: 소스로만 확인\n\n> 반례: ~~~\n> 반례 둘째 줄\n\n"
	if block != want {
		t.Errorf("block = %q", block)
	}
}

func TestAuthorSummaryEscapesPath(t *testing.T) {
	out := authorSummary([]policy.Item{authorItem("a`\n<b>.go", "본문")}, "1건", 7)
	if !strings.Contains(out, "### `a__&lt;b>.go:1` [high]") {
		t.Errorf("out = %q", out)
	}
}

func TestAuthorSummaryLimit(t *testing.T) {
	// 빈 줄만 있는 본문은 인용 표시로 세 배가 된다.
	body := "x" + strings.Repeat("\n", 3998) + "x"
	items := make([]policy.Item, 100)
	for i := range items {
		items[i] = authorItem("a.go", body)
	}
	out := authorSummary(items, "100건", 7)
	if len(out) > maxAuthorBytes {
		t.Fatalf("len = %d", len(out))
	}
	shown := strings.Count(out, "\n### ")
	want := fmt.Sprintf("\n나머지 %d건은 실행 artifact reviewbot-result-pr7에 있음\n", len(items)-shown)
	if shown == 0 || shown == len(items) || !strings.HasSuffix(out, want) {
		t.Errorf("shown = %d, 끝 = %q", shown, out[len(out)-100:])
	}
	// 지적은 통째로 넣거나 뺀다.
	if maxAuthorBytes-len(out) > len(authorEntry(items[0])) {
		t.Errorf("한도보다 훨씬 앞에서 멈췄다: %d", len(out))
	}
	if short := authorSummary(items[:2], "2건", 7); strings.Contains(short, "나머지") {
		t.Error("한도 안인데 안내 줄이 있다")
	}
}

// 안내 줄의 자리를 남기지 않아도 되는 마지막 지적은 한도까지 채운다.
func TestAuthorSummaryLimitBoundary(t *testing.T) {
	size := func(n int) policy.Item { return authorItem("a.go", strings.Repeat("x", n)) }
	base := len(authorSummary([]policy.Item{size(0)}, "1건", 7))
	exact := authorSummary([]policy.Item{size(maxAuthorBytes - base)}, "1건", 7)
	if len(exact) != maxAuthorBytes || strings.Contains(exact, "나머지") {
		t.Errorf("한도와 같은 길이는 넣어야 한다: len=%d", len(exact))
	}
	over := authorSummary([]policy.Item{size(maxAuthorBytes - base + 1)}, "1건", 7)
	if !strings.Contains(over, "나머지 1건") || strings.Contains(over, "### ") {
		t.Errorf("한도를 넘는 지적은 빼야 한다: len=%d", len(over))
	}
	// 뒤에 지적이 남으면 안내 줄까지 한도 안이어야 한다.
	two := authorSummary([]policy.Item{size(maxAuthorBytes - base), size(1)}, "1건", 7)
	if len(two) > maxAuthorBytes || !strings.Contains(two, "나머지 2건") {
		t.Errorf("len=%d", len(two))
	}
}
