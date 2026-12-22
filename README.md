# review-bot

여러 저장소가 함께 쓰는 PR 리뷰 봇이다.

- 호출 저장소에는 진입 워크플로만 둔다
- 프롬프트·규칙·모델 설정은 이 저장소의 재사용 워크플로(`workflow_call`)에서 관리한다
- 리뷰 결과는 머지·revert 같은 사람의 후속 행동으로 다시 채점한다
- `bot-record` 1단계(리뷰 봇 측정 루프)의 구현 저장소다. 설계 원본은 `bot-loop/bot-record`의 `areas/01-review/README.md`

## 하는 일

- 지적 모델이 diff를 읽고 지적(finding)을 낸다
- 검증 모델은 다른 입력(해당 커밋의 파일 전체, 테스트 결과)으로 지적마다 근거 줄과 반례만 확인한다
- 규칙 코드가 지적 형식, 줄 범위, 심각도 상한, 중복을 검사한다
- 확신 문턱 미만 지적은 질문형으로 바꿔 게시한다
- 머지 뒤 지적별 머지 전 반영, 7일 Outdated, 14일 안 revert·후속 수정을 계산해 Score로 기록한다
- 정답 PR 세트로 프롬프트·모델 교체 전후를 짝지어 비교한다
- 매주 규칙 개선 PR 초안을 연다. 머지는 사람이 한다
- 리뷰 끝에 이해 확인 문제를 단다. 머지는 막지 않는다

## 하지 않는 일

- 머지 차단, 코드 push, 승인(approve). 봇은 댓글만 단다
- `pull_request_target` 사용. 호출 저장소는 `pull_request`로만 부른다
- 판정을 모델에 맡기는 일. 반영 여부, Outdated, 정밀도 계산은 규칙 코드가 한다
- 두 모델이 합의했다는 사실을 정답의 증거로 쓰는 일

## 폴더

| 경로 | 내용 | 상태 |
|---|---|---|
| `.github/workflows/ci.yml` | 이 저장소 CI | 있음 |
| `.github/workflows/review.yml` | 재사용 리뷰 워크플로(분석 job, 게시 job 분리) | 계획 |
| `cmd/reviewbot/` | 검사·게시·채점·평가 CLI | 계획 |
| `finding/` | 지적 형식과 검사 | 계획 |
| `rules/` | 심각도 상한, 질문형 문턱, 중복 규칙 설정 | 계획 |
| `prompts/` | 지적·검증·퀴즈 프롬프트(버전은 내용 해시) | 계획 |
| `score/` | 반영·Outdated·놓침 계산 | 계획 |
| `goldset/` | 정답 PR 세트 | 계획 |
| `examples/caller.yml` | 호출 저장소용 진입 워크플로 예시 | 계획 |
| `docs/` | 설계 메모, 측정 결과 | 계획 |

## 권한 경계

원칙:

- 모델(LLM)을 부르는 프로세스는 변경 권한 토큰을 갖지 않는다
- 신뢰할 수 없는 입력, 비밀값, 쓰기 권한을 한 job이 함께 갖지 않는다

| 프로세스 | 모델 | 갖는 토큰 | 들어오는 신뢰할 수 없는 입력 |
|---|---|---|---|
| test job | 없음 | `contents: read` GITHUB_TOKEN만. 비밀값 없음 | PR 코드(실행함) |
| analyze job (지적·검증) | 있음 | 모델 API 키, `contents: read` | PR diff, PR 본문, 파일 내용, test job 결과 요약 |
| publish job | 없음(규칙 코드) | `pull-requests: write` GITHUB_TOKEN. 모델 키 없음 | analyze가 낸 지적 JSON(검사기 통과분만 사용) |
| 주간 개선 job | 없음(규칙 코드) | 이 저장소 `contents: write`, `pull-requests: write` | 없음(이 저장소 기록만 읽음) |

- 변경 동작은 PR 댓글 게시와 이 저장소 개선 PR 열기 둘뿐이다
- 둘 다 모델 없는 규칙 코드 job이 GITHUB_TOKEN 범위 안에서 실행한다
- 머지·approve·push는 하지 않는다
- 이 둘을 bot-approval 승인 → bot-guard 실행 경로로 보낼지는 사람이 정한다. 결정 전까지 위 표를 유지한다
- 호출 저장소는 `pull_request`로만 부른다. fork PR은 비밀값을 받지 못하므로 analyze job을 건너뛴다

## 다른 저장소와 연결

- `bot-record`: 모든 실행을 `record.Span`으로 검사해 기록한다. 지적 판정 라벨은 `record.FindingLabel`을 쓴다. 봇 ID를 `reconcile` 기대 목록에 등록한다
- `bot-approval`: 쓰지 않는다. 변경은 PR 댓글과 이 저장소의 개선 PR뿐이고, 개선 PR 머지는 사람이 GitHub 리뷰로 한다
- `bot-guard`: 지금은 쓰지 않는다. 댓글·개선 PR을 실행기로 옮기기로 결정하면 `post_comment`, `open_pr` 동작으로 쓴다

## 검증

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```

## 확인한 것과 못 한 것

- 구현 코드가 없어(`doc.go`뿐) 확인한 동작이 없다
- 리뷰 워크플로, CLI, 채점은 모두 구현 전이다
