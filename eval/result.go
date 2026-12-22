package eval

import (
	"fmt"
	"strconv"
	"strings"
)

// ResultVersion은 Result.Version 값이다.
const ResultVersion = 1

// StatusSuccess는 대조까지 끝난 회차의 상태다. bot.execution_status 값이다.
const StatusSuccess = "success"

// Result는 eval.json이다. 문자열은 id, 경로, 분류, 설정 이름뿐이고 모델이 쓴 본문은 없다.
type Result struct {
	Version int          `json:"version"`
	Runs    int          `json:"runs"`
	Configs []Config     `json:"configs"`
	Cases   []CaseResult `json:"cases"`
	Skipped []Skipped    `json:"skipped"`
}

// Config는 비교한 설정 하나다. Key는 A(기존)나 B(새것)다.
type Config struct {
	Key           string `json:"key"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
	RuleVersion   string `json:"rule_version"`
}

// CaseResult는 사례 하나의 회차별 결과와 비교다.
type CaseResult struct {
	Case                    string      `json:"case"`
	Draft                   bool        `json:"draft"`
	Origin                  string      `json:"origin"`
	Expected                int         `json:"expected"`
	Runs                    []RunResult `json:"runs"`
	DetectedComparison      Comparison  `json:"detected_comparison"`
	FalsePositiveComparison Comparison  `json:"false_positive_comparison"`
}

// RunResult는 모델 호출 한 회차다. 근거(matches, unmatched)를 숫자보다 앞에 쓴다.
// 실패한 회차의 개수는 null이다. 0은 못 찾은 것으로 읽힌다.
type RunResult struct {
	Config         string      `json:"config"`
	Run            int         `json:"run"`
	Status         string      `json:"status"`
	Reason         string      `json:"reason"`
	Matches        []Matched   `json:"matches"`
	Unmatched      []Unmatched `json:"unmatched"`
	Detected       *int        `json:"detected"`
	Duplicates     *int        `json:"duplicates"`
	FalsePositives *int        `json:"false_positives"`
	Rejected       int         `json:"rejected"` // finding.Validate가 버린 지적 수
	CostUSD        *float64    `json:"cost_usd"` // 모르면 null
}

// Skipped는 돌리지 않은 사례다.
type Skipped struct {
	Case   string `json:"case"`
	Reason string `json:"reason"`
}

// Succeeded는 대조한 회차의 결과를 만든다.
func Succeeded(config string, run int, o Outcome, rejected int, cost *float64) RunResult {
	return RunResult{
		Config: config, Run: run, Status: StatusSuccess,
		Matches: o.Matches, Unmatched: o.Unmatched,
		Detected: &o.Detected, Duplicates: &o.Duplicates, FalsePositives: &o.FalsePositives,
		Rejected: rejected, CostUSD: cost,
	}
}

// Failed는 실패한 회차의 결과를 만든다.
func Failed(config string, run int, status, reason string, cost *float64) RunResult {
	return RunResult{
		Config: config, Run: run, Status: status, Reason: reason,
		Matches: []Matched{}, Unmatched: []Unmatched{}, CostUSD: cost,
	}
}

// Compare는 Runs에서 두 비교 값을 채운다.
func (c *CaseResult) Compare() {
	var detectedA, detectedB, falseA, falseB []*int
	for _, r := range c.Runs {
		if r.Config == "A" {
			detectedA, falseA = append(detectedA, r.Detected), append(falseA, r.FalsePositives)
		} else {
			detectedB, falseB = append(detectedB, r.Detected), append(falseB, r.FalsePositives)
		}
	}
	c.DetectedComparison = Compare(detectedA, detectedB, true)
	c.FalsePositiveComparison = Compare(falseA, falseB, false)
}

// Markdown은 사례마다 표 하나를 쓰고 끝에 비교 값별 사례 수만 적는다. 전체 평균은 내지 않는다.
func (r Result) Markdown() string {
	var b strings.Builder
	b.WriteString("# 짝 비교\n")
	labels := map[string]string{}
	for _, c := range r.Configs {
		labels[c.Key] = c.Key + " " + c.Name
	}
	detected, falsePositive := map[Comparison]int{}, map[Comparison]int{}
	for _, c := range r.Cases {
		detected[c.DetectedComparison]++
		falsePositive[c.FalsePositiveComparison]++
		note := c.Origin
		if c.Draft {
			note += ", 초안"
		}
		fmt.Fprintf(&b, "\n## 사례 `%s`(%s)\n\n", c.Case, note)
		b.WriteString("| 설정 | 회차 | 탐지 | 오탐 | 중복 | 비용(USD) |\n|---|---|---|---|---|---|\n")
		for _, run := range c.Runs {
			found, falses, duplicates := "실패("+run.Reason+")", "-", "-"
			if run.Status == StatusSuccess {
				found = fmt.Sprintf("%d/%d", *run.Detected, c.Expected)
				if c.Expected == 0 {
					found += " (표본 없음)"
				}
				falses, duplicates = strconv.Itoa(*run.FalsePositives), strconv.Itoa(*run.Duplicates)
			}
			cost := "모름"
			if run.CostUSD != nil {
				cost = strconv.FormatFloat(*run.CostUSD, 'f', -1, 64)
			}
			fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %s |\n", labels[run.Config], run.Run, found, falses, duplicates, cost)
		}
		fmt.Fprintf(&b, "\n탐지 비교: %s, 오탐 비교: %s\n", c.DetectedComparison, c.FalsePositiveComparison)
	}
	b.WriteString("\n## 비교 값별 사례 수\n\n| 비교 값 | 탐지 | 오탐 |\n|---|---|---|\n")
	for _, v := range comparisons {
		fmt.Fprintf(&b, "| %s | %d | %d |\n", v, detected[v], falsePositive[v])
	}
	if len(r.Skipped) > 0 {
		b.WriteString("\n## 건너뛴 사례\n\n")
		for _, s := range r.Skipped {
			fmt.Fprintf(&b, "- `%s`: %s\n", s.Case, s.Reason)
		}
	}
	return b.String()
}
