package weekly

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"

	"github.com/bot-loop/review-bot/policy"
	"github.com/bot-loop/review-bot/score"
)

// commentCommitLen은 주석에 적는 커밋 앞자리 수다.
const commentCommitLen = 12

// Draw는 라벨링할 표본을 라벨 전 상태로 뽑는다. 저장소, PR 번호, id 순이다.
// 지적은 분류마다 min(전체, max(min_per_rule, 올림(전체×percent/100)))건을
// sha256(시드, 저장소#번호, 지적 id)가 작은 순으로 고른다. 놓침 후보는 revert와 fix 전부다.
func Draw(rec Record, s policy.Sample) []Label {
	type ranked struct {
		label Label
		hash  [sha256.Size]byte
	}
	byCategory := map[string][]ranked{}
	out := []Label{}
	for _, pr := range rec.PRs {
		for _, f := range pr.Findings {
			seed := strconv.FormatInt(s.Seed, 10)
			byCategory[f.Category] = append(byCategory[f.Category], ranked{
				label: Label{Repository: pr.Repository, PRNumber: pr.PRNumber, FindingID: f.ID},
				hash:  sha256.Sum256([]byte(seed + "\n" + prKey(pr.Repository, pr.PRNumber) + "\n" + f.ID)),
			})
		}
		if pr.Followup == nil {
			continue
		}
		for _, c := range pr.Followup.Candidates {
			if c.Kind == score.Revert || c.Kind == score.Fix {
				out = append(out, Label{Repository: pr.Repository, PRNumber: pr.PRNumber, FindingID: c.ID})
			}
		}
	}
	for _, all := range byCategory {
		slices.SortFunc(all, func(a, b ranked) int { return bytes.Compare(a.hash[:], b.hash[:]) })
		n := min(len(all), max(s.MinPerRule, (len(all)*s.Percent+99)/100))
		for _, r := range all[:n] {
			out = append(out, r.label)
		}
	}
	slices.SortFunc(out, func(a, b Label) int {
		return cmp.Or(cmp.Compare(a.Repository, b.Repository), cmp.Compare(a.PRNumber, b.PRNumber),
			cmp.Compare(a.FindingID, b.FindingID))
	})
	return out
}

// EncodeTemplate은 labels를 사람이 채울 빈 라벨 파일로 만든다. labels는 rec에서 Draw로 뽑은 것이다.
// 주석에는 분류·심각도·경로·줄(놓침 후보는 종류와 커밋)만 적는다. 반영 여부와 확신은 라벨을 끌고 갈 수 있다.
func EncodeTemplate(rec Record, s policy.Sample, labels []Label) []byte {
	comments := map[[2]string]string{}
	for _, pr := range rec.PRs {
		key := prKey(pr.Repository, pr.PRNumber)
		for _, f := range pr.Findings {
			// %q가 줄바꿈 문자를 이스케이프해 경로가 주석 밖으로 나가지 않는다.
			comments[[2]string{key, f.ID}] = fmt.Sprintf("%s %s %q:%d-%d",
				f.Category, f.Severity, f.Path, f.StartLine, f.EndLine)
		}
		if pr.Followup == nil {
			continue
		}
		for _, c := range pr.Followup.Candidates {
			comments[[2]string{key, c.ID}] = fmt.Sprintf("놓침 후보 %s %s", c.Kind, c.Commit[:commentCommitLen])
		}
	}

	var b bytes.Buffer
	fmt.Fprintf(&b, "version: %d\nweek: %s\nsample: {seed: %d, percent: %d, min_per_rule: %d}\n",
		LabelVersion, rec.Week, s.Seed, s.Percent, s.MinPerRule)
	if len(labels) == 0 {
		b.WriteString("labels: []\n")
		return b.Bytes()
	}
	b.WriteString("labels:\n")
	for _, l := range labels {
		key := prKey(l.Repository, l.PRNumber)
		fmt.Fprintf(&b, "  # %s\n  - pr: %s\n    finding: %q\n    label: null\n    by: \"\"\n",
			comments[[2]string{key, l.FindingID}], key, l.FindingID)
	}
	return b.Bytes()
}
