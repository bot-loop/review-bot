# 지적 판정 라벨

`<주>.yaml`(예: `2026-W52.yaml`)만 둔다. 주는 `records/<주>.json`과 같다. 계약은 [v0.2.md](../docs/design/v0.2.md)의 #12 절이다.

```sh
reviewbot sample --week 2026-W52 --records records --rules rules --out labels/2026-W52.yaml
reviewbot labels --labels labels --records records
```

```yaml
version: 1
week: 2026-W52
sample: {seed: 1, percent: 30, min_per_rule: 5}
labels:
  # correctness high "pkg/a.go":10-12
  - pr: example/repo#7
    finding: "0123456789abcdef"
    label: true_positive
    by: reviewer-login
  # 놓침 후보 fix 9f1c2a7b4d3e
  - pr: example/repo#7
    finding: "miss-0123456789abcdef"
    label: missed
    severity: high
    by: reviewer-login
  # style low "pkg/b.go":3-3
  - pr: example/repo#8
    finding: "1234567890123456"
    label: null
    by: ""
```

| 대상 | 쓸 수 있는 라벨 |
|---|---|
| 지적 | `true_positive`, `severity_overrated`, `false_positive`, `duplicate`, `insufficient_evidence` |
| 놓침 후보(`miss-…`) | `missed`(`severity` 필수), `false_positive`(놓침이 아님) |

- 라벨을 아직 달지 않은 항목은 `label: null`, `by: ""`로 둔다
- `by`는 라벨을 단 사람의 GitHub 계정 이름이다. 봇 계정은 쓰지 못한다
- 라벨은 사람 계정의 PR로만 바꾼다
- 지적 본문은 `result.json`에서 본다: `jq -r '.accepted[] | select(.id == "<id>") | .body' result.json`
- 이 저장소는 공개다. 비공개 저장소의 PR 라벨은 비공개 사본에서 단다
