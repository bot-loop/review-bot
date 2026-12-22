# 개선안

`weekly` 워크플로가 연 PR이 `<주>.md`를 더한다. 계약은 [v0.2.md](../design/v0.2.md)의 #15 절이다.

```sh
reviewbot propose --week 2026-W52 --records records --labels labels \
  --rejected docs/proposals/rejected.yaml --eval docs/eval --rules rules --out <새 폴더>
```

## 채택

- PR을 머지하면 제안 문서만 남는다. `rules/`는 바뀌지 않는다
- 분류별 상한과 비활성화를 담을 규칙 키가 없다. 채택하면 규칙 스키마를 바꾸는 이슈를 연다
- 프롬프트에서 그 분류를 빼는 방법도 있다
- 두 방법 모두 바꾼 설정으로 `reviewbot eval`을 돌린 뒤 머지한다

## 거절

PR을 닫는 것만으로는 기록되지 않는다. 개선 PR의 브랜치에서 `rejected.yaml`에 항목을 더해 머지하거나 별도 PR로 올린다.

```yaml
version: 1
rejected:
  - id: disable:style
    by: reviewer-login
    date: 2026-12-23
    reason: 표본의 절반이 한 PR에서 나옴
```

| 키 | 값 |
|---|---|
| `id` | `disable:<규칙>`, `cap:<규칙>:<심각도>` |
| `by` | 거절한 사람의 GitHub 계정 이름. 봇 계정은 쓰지 못한다 |
| `date` | `YYYY-MM-DD` |
| `reason` | 거절한 이유 |

- 같은 `id`의 안은 숫자가 달라져도 다시 올리지 않고 `suppressed`에 남는다
- 다시 받으려면 항목을 지운다
- `cap`은 심각도가 `id`에 들어간다. 상한 값이 다른 안은 다른 안이다
