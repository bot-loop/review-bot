# 주간 보고

`<연도>-W<주>.md`(예: `2026-W52.md`)를 둔다. `reviewbot report`가 `records/<주>.json`과 `labels/<주>.yaml`로 만든다. 계약은 [v0.2.md](../design/v0.2.md)의 #17 절이다.

## 매주 하는 순서

사람이 자기 권한으로 실행한다. 아래는 2026-W52(12월 21일 ~ 27일)의 예다.

```sh
# 1. GitHub에서 받기. 네트워크는 이 단계만 쓴다. GH_TOKEN에는 actions 읽기 권한이 필요하다
bash scripts/fetch-week.sh <owner/repo> main 2026-12-21 2026-12-28 <새 폴더>

# 2. 기록 만들기. clone에는 머지한 브랜치와 PR head가 있어야 한다
git -C <clone> fetch origin '+refs/heads/*:refs/remotes/origin/*' '+refs/pull/*/head:refs/remotes/pull/*'
reviewbot collect --week 2026-W52 --repository <owner/name> --repo <clone> --ref origin/main \
  --in <새 폴더> --rules rules --out records/2026-W52.json

# 3. 표본 뽑기
reviewbot sample --week 2026-W52 --records records --rules rules --out labels/2026-W52.yaml

# 4. 사람이 라벨을 단다(labels/README.md)

# 5. 보고 만들기
reviewbot report --week 2026-W52 --records records --labels labels --out docs/reports/2026-W52.md
```

- `collect`와 `report`는 끝난 주만 받는다
- `collect`는 7일 뒤, 14일 뒤에 다시 실행해 `null`로 남은 채점을 채운다. 기존 기록의 지적은 artifact가 만료돼도(30일) 남는다
- clone에 리뷰한 커밋이 없으면 기존 채점을 그대로 둔다. 처음 채점하는 지적은 `commit_missing`이 되고 놓침 후보의 `covered_unknown`에 남는다. 후보에 라벨을 달기 전에 PR head를 fetch한 clone으로 `collect`를 다시 실행해 채운다
- 채점이 덜 끝난 기존 PR이 `pulls.json`에 없다는 오류가 나면 같은 base 브랜치로 `fetch-week.sh`를 다시 실행한다
- PR head를 fetch하지 않으면 squash 머지한 PR의 `applied_before_merge`가 `commit_missing`(판정 불가)이 된다
- 놓침 후보의 라벨은 14일 창이 닫힌 뒤에 생긴다. 창이 닫히기 전에 `sample`을 실행했으면 후보 항목을 손으로 더한다
- 공식 보고는 주의 끝 + 14일 뒤에 만든다. 그 전에 만들면 「창 진행 중」에 개수가 나온다
- 이 저장소는 공개다. 비공개 저장소의 보고는 비공개 사본에서 만든다

## 지표

| 지표 | 뜻 |
|---|---|
| 정밀도 | (`true_positive` + `severity_overrated`) / (앞의 둘 + `false_positive` + `insufficient_evidence`). 표본에 단 라벨로 계산 |
| 등급 과대 | `severity_overrated` / (`true_positive` + `severity_overrated`) |
| 중복 | `duplicate` 라벨 수. 정밀도에 넣지 않음 |
| 라벨 | 라벨을 단 표본 / 표본 |
| 반영 | 머지 전에 지적 줄이 바뀐 비율(`applied_before_merge`) |
| Outdated | 머지 뒤 7일 안에 지적 줄이 바뀐 비율(`outdated_7d`) |
| 제외 | 판정 불가와 채점 전. 분모에서 뺌 |
| 확정된 놓침 | 놓침 후보 가운데 `missed` 라벨. 심각도는 라벨의 `severity` |
| 첫 사람 리뷰까지 시간 | 마지막 `ready_for_review`(없으면 PR 생성)부터 작성자가 아닌 사람의 머지 전 첫 리뷰까지 |

- 분모가 0이면 0%가 아니라 `0/0 (표본 없음)`으로 적는다
- 심각도별·검증 등급별 표에는 정밀도가 없다. 규칙마다 표본 비율이 달라 합계가 치우친다
- 놓침 후보는 `revert`, `fix`와 라벨 파일에 더한 `same_lines`만 센다
- 사람 계정으로 리뷰하는 에이전트는 첫 사람 리뷰까지 시간에 섞인다
