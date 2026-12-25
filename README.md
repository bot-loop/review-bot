# review-bot

여러 저장소가 함께 쓰는 PR 리뷰 봇이다.

- 호출 저장소에는 진입 워크플로만 둔다
- 프롬프트·규칙·모델 설정은 이 저장소의 재사용 워크플로(`workflow_call`)에서 관리한다
- 리뷰 결과는 머지·revert 같은 사람의 후속 행동으로 다시 채점한다
- `bot-record` 1단계(리뷰 봇 측정 루프)의 구현 저장소다. 설계 원본은 `bot-loop/bot-record`의 `areas/01-review/README.md`

## 하는 일

- 지적 모델이 diff를 읽고 지적(finding)을 낸다
- 검증 모델은 다른 입력(해당 커밋의 파일 전체, 테스트 결과)으로 지적마다 근거 줄과 반례만 확인한다
- 규칙 코드가 검증 모델의 주장을 파일 내용·테스트 로그와 대조해 네 등급을 정한다
- 규칙 코드가 지적 형식, 줄 범위, 심각도 상한, 중복을 검사한다
- 확신 문턱 미만 지적은 질문형으로 바꿔 표시한다
- 지적은 처음에 PR 대화에 올리지 않고 작성자용 실행 요약에 둔다
- 머지 뒤 지적별 머지 전 반영, 7일 Outdated, 14일·30일·90일 안 revert·후속 수정을 계산해 Score로 기록한다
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
| `.github/workflows/weekly.yml` | 주간 개선 PR 워크플로 | 있음. 기록이 없어 지금은 `no_records` |
| `.github/workflows/review.yml` | 재사용 리뷰 워크플로(test·analyze·publish job 분리) | 있음. 연결한 모델 제공자가 없어 analyze job은 실패 |
| `cmd/reviewbot/` | 검사·게시·채점·평가 CLI. 지금은 `validate`, `record`, `context`, `analyze`, `verify`, `plan`, `gate`, `score`, `collect`, `sample`, `labels`, `report`, `propose`, `eval`, `quiz generate`, `quiz score`, `doccheck` | 있음 |
| `finding/` | 지적 형식과 검사, 비밀값 가림 | 있음 |
| `internal/strictyaml/` | 라벨·거절·규칙·정답 사례 파일의 YAML 읽기. 해석 오류는 줄 번호와 종류만 | 있음 |
| `model/` | 모델 호출 인터페이스, 실행 기록 형식, 테스트용 가짜. 제공자 어댑터는 계획 | 있음 |
| `runrecord/` | 실행 한 번의 `record.Span`·`record.Run` 생성과 파일 기록 | 있음 |
| `verify/` | 검증 주장을 네 등급으로 판정 | 있음 |
| `rules/` | 심각도 상한·하한, 질문형 문턱, 중복 유사도, 지적·검증 모델 호출 한도, 후속 변경의 수정 신호, 라벨 표본 설정, 개선안 문턱, 이해 확인 문제의 문항 수와 호출 한도, 표시 대상, 재리뷰 상한, 지침과 대조할 문서의 경로와 한도, 보안 지침(`guidelines/security.yaml`) | 있음 |
| `policy/` | 규칙 파일 읽기, 심각도·표현·중복 판정 | 있음 |
| `prompts/` | 지적·검증·퀴즈·문서 대조 프롬프트(버전은 내용 해시) | `finder.md`, `verifier.md`, `quiz.md`, `doccheck.md` 있음 |
| `score/` | 반영·Outdated 계산, 머지 뒤 14일·30일·90일 되돌림·후속 수정 후보 | 있음 |
| `weekly/` | ISO 주, 주간 기록 형식, 라벨 파일 검사, 라벨링 표본, 주간 보고 집계, 개선안 판정, 거절 기록 | 있음 |
| `records/` | 주간 기록(`<주>.json`) | 폴더만 있음. `collect`가 만든다. 아직 기록 파일 없음 |
| `labels/` | 사람이 단 지적 판정 라벨(`<주>.yaml`) | 있음. 아직 라벨 파일 없음 |
| `eval/` | 정답 사례 읽기, 지적 대조, 짝 비교 | 있음 |
| `quiz/` | 이해 확인 문제의 문항 검사, 댓글 본문, 답 채점 | 있음. 게시와 워크플로 연결은 없음 |
| `doccheck/` | 지침 파일 해석, 문서 지침 대조의 답 검사 | 있음. 워크플로 연결은 없음 |
| `goldset/` | 정답 PR 세트 | 형식 설명만 있음. 사례는 사람이 확정해 추가(#14) |
| `examples/caller.yml` | 호출 저장소용 진입 워크플로 예시 | 있음 |
| `scripts/` | publish job의 PR 읽기, 주간 기록용 PR 읽기, 개선 PR 열기, 워크플로 검사 | 있음 |
| `docs/` | 설계 메모, 측정 결과 | `design/`, `reports/`(순서와 지표 설명만. 아직 보고 없음), `proposals/`(채택·거절 순서와 거절 기록), `eval/`(회귀 결과를 올리는 방법. 아직 결과 없음) |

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
- 호출 저장소는 `pull_request`로만 부른다. fork PR은 비밀값을 받지 못하고 댓글도 쓸 수 없으므로 세 job을 모두 건너뛴다

## 호출 방법

[examples/caller.yml](examples/caller.yml)을 호출 저장소의 `.github/workflows/`에 복사한다. 계약은 [docs/design/tasks/rb-7.md](docs/design/tasks/rb-7.md)와 [docs/design/v0.1-rules.md](docs/design/v0.1-rules.md)에 있다. 두 문서가 다르면 v0.1-rules.md를 따른다.

- `uses:`의 0 40개는 이 저장소 main의 커밋 SHA로 바꾼다. 그대로 두면 실행이 실패한다
- 지금은 연결한 모델 제공자가 없어(#4) 어떤 `model_provider`·`verifier_provider`를 줘도 analyze job이 `unknown_provider`로 실패한다
- 호출 job에는 `contents: read`와 `pull-requests: write`를 준다
- 이벤트는 `pull_request`만 된다. 다른 이벤트로 부르면 test job이 실패한다
- 포크 PR과 Dependabot PR은 자동 리뷰 대상이 아니다. 사람 검토 표시도 붙지 않는다
- 규칙 파일(`AGENTS.md`류, `.github/`, 루트 `rules/` 등)을 바꾼 PR에는 지적 대신 사람 검토 표시가 붙는다

| 이름 | 필수 | 뜻 |
|---|---|---|
| `model_provider` | 예 | 지적 모델 제공자 |
| `model` | 예 | 지적 모델 이름 |
| `verifier_provider` | 예 | 검증 모델 제공자 |
| `verifier_model` | 예 | 검증 모델 이름 |
| `data_scope` | 예 | `internal` 또는 `customer`. `customer`면 모델 호출 전에 실패 |
| `test_command` | 아니요 | test job이 실행할 명령. 비우면 실행하지 않음 |
| `model_api_key`(비밀값) | 아니요 | 지적 모델 키. 비어 있으면 analyze job이 실패 |
| `verifier_api_key`(비밀값) | 아니요 | 검증 모델 키. 비어 있으면 analyze job이 실패 |

이 워크플로 안에서 막을 수 없는 것: 저장소에 쓸 수 있는 사람은 PR에서 호출 파일을 고쳐 리뷰를 없애거나 키를 빼낼 수 있다. 호출 저장소에서 다음을 한다.

- `.github/` 변경에 CODEOWNERS 리뷰를 요구
- 모델 키는 이 용도로만 발급하고 지출 상한을 설정
- 리뷰 실행이 없는 PR은 사람이 확인

공개 저장소에서는 읽기 권한자가 실행 artifact를 받을 수 있다. 게시하지 않은 지적도 여기 남는다. 분석 artifact는 7일, 실행 기록(`reviewbot-record-pr<번호>`)과 판정 결과(`reviewbot-result-pr<번호>`)는 30일 보관한다.

## 다른 저장소와 연결

- `bot-record`: 모든 실행을 `record.Span`으로 검사해 기록한다. 지적 판정 라벨은 `record.FindingLabel`을 쓴다. 봇 ID를 `reconcile` 기대 목록에 등록한다
- `bot-approval`: 쓰지 않는다. 변경은 PR 댓글과 이 저장소의 개선 PR뿐이고, 개선 PR 머지는 사람이 GitHub 리뷰로 한다
- `bot-guard`: 지금은 쓰지 않는다. 댓글·개선 PR을 실행기로 옮기기로 결정하면 `post_comment`, `open_pr` 동작으로 쓴다

## 검사기

`reviewbot validate`는 모델이 낸 지적 JSON을 diff와 대조해 게시해도 되는 지적만 남긴다. 모델도 네트워크도 쓰지 않고 표준 라이브러리만 쓴다. 모델 출력은 신뢰할 수 없는 입력으로 본다.

```sh
reviewbot validate --diff <diff 파일> --findings <지적 JSON> [--out <결과 JSON>]
```

- diff: `git diff` 형식 unified diff. 새 쪽 경로(`+++ b/…`)로 대조한다. 따옴표로 감싼 경로(공백·비 ASCII 파일 이름)는 건너뛰고 그 파일의 지적은 `path_not_in_diff`로 버린다
- 지적 JSON: `{"findings":[{…}]}`. 지적 하나의 필드는 `path`, `start_line`, `end_line`, `severity`, `category`, `confidence`, `body`, `evidence_lines`, `counterexample`(비어도 됨)이다. `id`·`severity_raw`는 받지 않는다(규칙 코드가 정한다)
- 결과 JSON: `{"version":1,"accepted":[…],"rejected":[…]}`. 통과분은 무력화한 본문과 id를, 버린 지적은 입력 위치(`index`)와 걸린 이유 전부를 담는다. `--out`은 임시 파일에 쓴 뒤 rename한다

| 종료 코드 | 경우 |
|---|---|
| 0 | 검사 끝. 버린 지적이 있어도 0 |
| 1 | 입력 해석 불가: diff 형식 오류·잘린 hunk·`diff --git` 없음, 지적 파일 최상위가 `{"findings":[…]}`가 아님, 크기 초과(diff 20MiB, 지적 1MiB). 결과 파일을 만들지 않는다 |
| 2 | 사용법: 하위 명령·필수 플래그 없음, 모르는 플래그, 파일 열기·출력 쓰기 실패 |

이유 코드(지적 하나에 걸린 것을 모두 이 순서로 담는다):

| 순서 | 코드 | 조건 |
|---|---|---|
| 1 | `bad_json` | 지적이 객체가 아니거나 모르는 필드·잘못된 타입이 있음. 나머지 검사는 하지 않음 |
| 2 | `missing_field` | `path`·`start_line`·`end_line`·`severity`·`category`·`confidence`·`body` 중 하나가 없거나 빈 문자열 |
| 3 | `bad_path` | 절대 경로, `..` 조각, `\`, 제어 문자 포함, 512바이트 초과 |
| 4 | `bad_line_range` | `start_line < 1`, `end_line < start_line`, 범위 200줄 초과 |
| 5 | `unknown_severity` | `critical`·`high`·`medium`·`low` 밖(대소문자 구분) |
| 6 | `bad_category` | `^[a-z][a-z0-9_-]{0,31}$` 불일치 |
| 7 | `bad_confidence` | 0 미만 또는 1 초과 |
| 8 | `empty_evidence` | `evidence_lines`가 없거나 빈 배열 |
| 9 | `bad_evidence` | 1 미만 줄 번호, 또는 서로 다른 값 20개 초과 |
| 10 | `path_not_in_diff` | 새 쪽 경로에 없음(삭제 파일 포함) |
| 11 | `no_hunk` | 파일은 있는데 hunk 없음(바이너리, 모드만 바뀜) |
| 12 | `outside_hunk` | `[start_line, end_line]`이 한 hunk 안에 다 들어가지 않음(두 hunk에 걸쳐도 거부) |
| 13 | `no_added_line` | 범위 안에 추가 줄이 없음(문맥 줄에만 단 지적) |
| 14 | `body_too_long` | 무력화 뒤 본문 4000바이트 초과 또는 반례 2000바이트 초과(자르지 않고 버림) |
| 15 | `empty_body` | 무력화·공백 제거 뒤 본문이 빔 |
| 16 | `duplicate_id` | 앞에서 받아들인 지적과 id가 같음 |
| 17 | `too_many` | 이미 100개를 받아들인 뒤 오는 지적 |

- 10~13은 경로(3)와 줄 범위(4)가 멀쩡할 때만 본다. 11에 걸리면 12·13은, 12에 걸리면 13은 보지 않는다
- 증거 줄이 diff 안에 있는지는 보지 않는다. 바뀌지 않은 코드가 근거일 수 있고, 그 확인은 검증 모델이 파일 전체로 한다
- `validate`의 `severity`는 `severity_raw`와 같다. 심각도 상한·하한과 기존 댓글과의 중복 제거는 `plan`에서 적용한다

본문·반례 무력화(`finding.Sanitize`, 코드 블록 안팎을 가리지 않는다):

- `<`는 `&lt;`로 바꾼다. `<https://…>` 자동 링크와 HTML 태그가 글자로 남는다
- 마크다운 이미지는 `[이미지 제거: alt]`로, 링크는 글자만 남기고, 참조 정의 줄은 지운다. `http://`·`https://`·`www.`로 시작하는 토큰은 `[링크 제거]`로 바꾼다
- `]` 바로 뒤의 `(`·`[`·`:`는 전각 `］`로 바꾼다. 중첩·이스케이프·인용 안의 링크·참조 정의가 남지 않게 하려는 것이다. 코드의 `{ [key]: v }`도 `{ [key］: v }`로 보인다
- `&#64;`·`&commat;` 같은 문자 참조는 `&`를 `&amp;`로 바꿔 글자 그대로 보이게 한다(`&lt;`·`&gt;`·`&amp;` 제외)
- 모든 `@`는 전각 `＠`로 바꾼다. 코드의 데코레이터와 이메일도 바뀐다
- 같은 입력에 두 번 돌려도 결과가 같다

지적 id는 `sha256(path \n 시작 \n 끝 \n 정규화한 본문)`의 앞 16자다. 정규화는 소문자로 바꾸고 공백을 하나로 합치는 것까지다(유니코드 정규화는 하지 않는다).

## 규칙

publish job의 `reviewbot plan --rules <폴더>`가 `rules/`를 읽어 적용한다. 워크플로는 호출 저장소가 아니라 이 저장소의 커밋에 든 `rules/`를 쓴다.

| 파일 | 값 |
|---|---|
| `rules/severity.yaml` | 경로 glob별 `max`·`min`. 위에서부터 처음 맞는 규칙 하나만 적용. `**`는 경로 조각 0개 이상. 빈 문자열이나 빈 조각(`a/`, `/a`, `a//b`)이 든 패턴은 오류 |
| `rules/measure.yaml` | `followup.fix_titles`, `followup.fix_labels`. `score followup`이 읽는다. `sample.seed`·`percent`·`min_per_rule`은 `sample`이 읽는다(측정 전 임시값 1, 30, 5). 규칙 판 계산에 넣지 않는다 |
| `rules/review.yaml` | `question.confidence_below`. 확신이 이 값 미만이면 질문형(측정 전 임시값 0.7). `duplicate.similarity_at_least`. 본문 유사도가 이 값 이상이면 중복 후보(임시값 0.6). `finder`, `verifier`는 모델 호출 한도. `publish.audience`는 표시 대상(`author`·`everyone`), `rerun.max_runs_per_pr`은 재리뷰 상한(임시값 5) |
| `rules/documents.yaml` | `kinds`는 문서 종류(`design`, `incident`)별 경로 glob. 위에서부터 처음 맞는 종류 하나만 적용. `max_documents`(1~5), `max_document_bytes`와 모델 호출 한도. `doccheck`이 읽는다(측정 전 임시값). 규칙 판 계산에 넣지 않는다 |

- 상한·하한을 적용한 값은 `severity`, 모델 원값은 `severity_raw`로 `result.json`에 함께 남는다
- 질문형은 버리지 않고 표시한다. 심각도를 적지 않고, 지적 뒤에 놓는다
- 중복: 경로가 같고 줄 범위가 한 줄 이상 겹치고 본문 유사도(토큰 집합의 Jaccard)가 문턱 이상이면 게시하지 않고 `result.json`의 `withheld`에 `duplicate`로 남긴다
- 비교 대상은 이 PR의 기존 봇 댓글과 같은 실행에서 앞서 남긴 지적이다. 줄이 바뀐 댓글(`line`이 null), 답글, 이번 head에 단 댓글, 사람이 고쳐 본문 표식이 깨진 댓글은 뺀다
- 조사나 어미가 바뀐 한국어 문장은 토큰이 달라져 잡지 못한다. 거의 같은 문장만 잡는다
- 규칙 파일이 없으면 종료 코드 2, 모르는 키·빠진 키·잘못된 값은 1. 출력 폴더를 만들지 않는다

## 표시 대상

`rules/review.yaml`의 `publish.audience`가 정한다. 호출 파일은 PR이 바꿀 수 있어 워크플로 입력으로 받지 않는다.

| 값 | 지적이 나가는 곳 | `plan.json`의 `post` |
|---|---|---|
| `author`(처음 값) | `author.md`를 publish job의 실행 요약에 붙임. PR 대화에는 지적 댓글이 없음 | `false` |
| `everyone` | PR 리뷰와 줄 댓글 | 같은 head의 리뷰가 없으면 `true` |

- 표시할 지적이 없어도 테스트로 반증해 뺀 지적이 있으면 개수를 같은 곳에 표시한다(`action`은 `refuted_only`). 줄 댓글은 없다
- 사람 검토 표시는 두 값 모두 PR에 남긴다
- 실행 요약은 작성자에게만 보이는 곳이 아니다. 읽기 권한자는 실행 페이지를 열어 볼 수 있다
- 모델이 쓴 본문과 반례는 인용 블록에 넣는다. 닫히지 않은 코드 블록이 다음 지적을 가리지 못한다
- `author.md`가 900000바이트를 넘게 되면 거기서 멈추고 남은 건수와 artifact 이름을 적는다

## 재리뷰 제한

`reviewbot gate`는 이 head를 모델에게 다시 보낼지 정한다. 네트워크를 쓰지 않는다. **아직 리뷰 워크플로에 연결하지 않아 재리뷰 제한은 동작하지 않는다.**

```sh
reviewbot gate --history <폴더> --run-id <실행 ID> --repo-dir <폴더> --pr <번호> \
  --base <SHA> --head <SHA> --rules <폴더> --out <폴더>
```

- `--history`: `record.json`(`reviewbot-record-pr<번호>` 목록)과 `result.json`(`reviewbot-result-pr<번호>` 목록). `gh api --paginate --slurp`의 출력
- 이름이 같고 같은 저장소에서 올라온 artifact만 센다. 지금 실행은 뺀다
- 출력: `gate.json`(`run`, `reason`, `runs`, `max_runs`, `covered_by`)과 `summary.md`

| 순서 | 조건 | `run` | `reason` |
|---|---|---|---|
| 1 | head를 이미 리뷰함 | `false` | `already_reviewed` |
| 2 | 리뷰한 커밋 뒤가 base 병합과 충돌 해소뿐 | `false` | `base_merge_only` |
| 3 | 실행 수가 상한 이상 | `false` | `run_limit` |
| 4 | 그 밖 | `true` | `changed`, 리뷰한 커밋이 없으면 `first_review` |

- 충돌 해소는 충돌 구간마다 한쪽, 또는 두 쪽을 이어 붙인 것만 인정한다. 새로 쓴 줄이 있으면 리뷰한다
- base 병합은 20개까지만 거슬러 본다
- 종료 코드: 0 판정함, 1 입력 해석 불가·커밋 없음·git 실패, 2 사용법·파일 입출력

## 실행 기록

`reviewbot record`는 실행 한 번을 `bot-record`의 `record.Span`으로 만들어 검사하고 JSON 한 줄로 붙인다. 리뷰 워크플로는 `--model-runs`를 써서 `record.Run` 한 줄(실행 속성과 모델 단계)을 남긴다. OTLP 송신과 정의·예산 등록은 아직 없다(bot-loop/bot-runtime#41).

```sh
reviewbot record --bot-version <판> --trigger <human|schedule|interject|bot> \
  --status <success|failure|timeout|undecidable> --data-scope <internal|customer> \
  --repository <owner/name> --pr <번호> --review-sha <커밋> \
  --prompt-version <판> --rule-version <판> \
  [--provider <이름>] [--internal-providers <이름,...>] [--out <파일>]
```

- `bot.id`는 `review-bot`, `bot.task_key`는 `<저장소>#<PR 번호>`
- `record.Span.Validate`의 필수 속성에 더해 `bot.repository`, `bot.pr_number`, `bot.review_sha`, `bot.prompt_version`, `bot.rule_version`도 필수
- 고객 데이터(`--data-scope customer`)는 `--provider`가 `--internal-providers`에 없으면 검사 실패
- `--out` 기본값은 `out/spans.jsonl`. 폴더가 없으면 만든다
- `--model-runs`의 `verifier.json`에 판정 개수가 있으면 `bot.verified`(테스트로 확인 + 소스로만 확인), `bot.unverified`, `bot.refuted`, `bot.verified_by_test`, `bot.verified_by_source`를 적는다
- `--model-runs <폴더>`: `finder.json`은 필수, `verifier.json`은 있으면 읽는다. `--status`, `--prompt-version`, `--rule-version`, `--provider`는 함께 줄 수 없다(종료 코드 2). 토큰 합계와 지연을 더하고, 비용은 모든 단계가 알 때만 적는다. 모델을 부르지 않은 단계는 `steps`에 넣지 않는다

| 종료 코드 | 경우 |
|---|---|
| 0 | 한 줄 기록 |
| 1 | 검사 실패. stderr에 걸린 항목을 모두 남기고 파일에는 쓰지 않는다 |
| 2 | 사용법, 파일 쓰기 실패 |

## 지적 생성

`reviewbot analyze`는 `context`가 만든 폴더의 base 규칙과 diff로 모델을 한 번 부른다. `test.json`은 읽지 않는다. 프롬프트는 `prompts/finder.md`이고 판은 내용 SHA-256 앞 12자다.

```sh
MODEL_API_KEY=… reviewbot analyze --context <폴더> --provider <이름> --model <이름> \
  --rules <폴더> --prompt <파일> --out <findings.json> --run-out <run.json>
```

- 연결한 제공자가 아직 없어 지금은 모든 호출이 `unknown_provider`로 끝난다(#4 뒤 어댑터 추가)
- 성공이 아니면 `--out`을 만들지 않는다. 종료 코드 2가 아니면 `--run-out`은 항상 쓴다
- 입력(프롬프트와 조립한 입력)이 `finder.max_input_bytes`를 넘으면 일부만 보내지 않고 실패한다

| `status` | `reason` | 조건 | 종료 코드 |
|---|---|---|---|
| `success` | 빈 값 | 지적 파일을 씀(0건 포함) | 0 |
| `undecidable` | `not_json`, `truncated`, `output_too_large` | 응답이 `{"findings":[…]}`가 아님(코드 울타리 포함), 출력 한도에서 잘림, 1MiB 초과 | 1 |
| `timeout` | `timeout` | `finder.timeout_seconds` 초과 | 1 |
| `failure` | `call_failed` | 그 밖의 호출 오류 | 1 |
| `failure` | `unknown_provider`, `no_api_key`, `input_too_large`, `data_scope`, `bad_input` | 호출 전에 멈춤. `bad_input`은 읽은 입력·규칙 파일을 해석할 수 없음 | 1 |

## 지적 검증

`reviewbot verify`는 `validate`를 통과한 지적마다 검증 모델을 한 번 부른다. 모델에게는 지적의 경로·줄·본문·근거 줄·반례, head 커밋의 그 파일 전체, test job의 상태와 로그 끝부분만 준다. 심각도·분류·확신, diff, 저장소 규칙, 다른 지적은 주지 않는다. 프롬프트는 `prompts/verifier.md`다.

```sh
MODEL_API_KEY=… reviewbot verify --context <폴더> --repo-dir <폴더> --findings <findings.json> \
  --provider <이름> --model <이름> --rules <폴더> --prompt <파일> --out <verdicts.json> --run-out <run.json>
```

| 등급 | 댓글의 「확인:」 | 조건(규칙 코드가 판정) | 게시 |
|---|---|---|---|
| `confirmed_by_test` | 테스트로 확인 | `supports`, 소스 근거, 테스트 근거, test job `failed` | 확신 문턱에 따라 지적 또는 질문 |
| `refuted_by_test` | 게시하지 않음 | `contradicts`, 소스 근거, 테스트 근거, test job `passed` | 빼고 `result.json`의 `withheld`에 남김 |
| `confirmed_by_source` | 소스로만 확인 | `supports`, 소스 근거, 테스트 조건 미달 | 확신 문턱에 따라 지적 또는 질문 |
| `unverified` | 미검증 | 그 밖 전부 | 확신과 관계없이 질문 |

- 소스 근거: 모델이 옮긴 줄(1~20개)이 모두 파일의 그 줄과 같고, 한 줄 이상이 지적의 줄 범위나 `evidence_lines` 안
- 테스트 근거: 옮긴 로그 줄이 색상 코드를 지운 뒤 로그의 한 줄과 같고, 3바이트 이상의 테스트 이름이 그 줄의 테스트 식별자 전체와 같고, 그 줄의 결과가 test job 상태와 같음(`failed`면 실패 줄, `passed`면 통과 줄)
- 줄의 결과는 go test, gotestsum, pytest, unittest, cargo test, cargo-nextest, TAP, 체크 표시(`✓`·`✕` 등)의 줄 형식에서 정해진 자리의 표기로만 읽는다. 다른 형식, 제목 줄, 패키지 단위 결과, `# SKIP`·`# TODO`가 붙은 줄은 테스트 근거로 쓰지 않는다. 형식 표는 `docs/design/v0.1-rules.md`의 「판정 함수」에 있다
- 반례는 무력화 뒤 2000바이트를 넘으면 자르지 않고 버린다
- 근거 인용은 길이의 합을 10000바이트까지 남긴다. 합이 한도를 넘게 되는 인용은 자르지 않고 버리며 소스 근거로 세지 않는다. 버린 인용도 파일과 다르면 소스 근거 전체가 실패다
- 테스트 이름과 로그 줄은 합이 2000바이트를 넘으면 버린다. 테스트 등급은 나오지 않는다
- 지적 하나에 판정은 하나다. `verdicts.json`에 같은 id가 둘이면 `plan`이 거부한다. 모델 동의 수는 등급에 쓰지 않는다
- 동시에 4개까지 부른다. `verifier.max_findings`를 넘는 지적(심각도 낮은 쪽)은 부르지 않고 `unverified`다. 시간 제한은 전체에 건다. 32KiB를 넘는 응답은 읽지 않는다
- `verifier.max_findings`는 1~23이다. 24부터는 판정이 모두 가장 클 때 `verdicts.json`이 artifact 항목 한도 1MiB를 넘어 규칙 파일 오류로 거부한다
- 호출 오류·시간 초과·형식 오류는 해당 지적을 `unverified`로 두고 종료 코드 0이다. run 파일의 `status`는 `failure`·`timeout`·`undecidable`
- 키 없음, 모르는 제공자, `customer`, 입력 해석 불가는 `verdicts.json` 없이 종료 코드 1이다

## 채점

`reviewbot score`는 지적 줄 범위가 바뀌었는지 git diff로 판정한다. 봇 지적과 사람 리뷰 댓글을 같은 함수로 채점한다. 모델도 네트워크도 쓰지 않고 로컬 clone만 읽는다.

```sh
gh api --paginate repos/<owner>/<name>/pulls/<번호>/comments > comments.json

reviewbot score merged --repository <owner/name> --pr <번호> --merge-sha <커밋> \
  --findings <validate 결과 JSON> --review-sha <커밋> --comments comments.json \
  [--repo <clone 경로>] [--out <파일>]

# 머지 7일 뒤
reviewbot score outdated --ref origin/main <위와 같은 인자>
```

| 방식 | Score | 비교 |
|---|---|---|
| `merged` | `applied_before_merge` | 리뷰한 커밋 → 머지 커밋 |
| `outdated` | `outdated_7d` | 머지 커밋 → `--ref` first-parent 이력에서 머지 7일 안의 마지막 커밋 |

- 입력: `--findings`(`--review-sha`와 함께), `--comments` 중 하나 이상
- 사람 댓글: `original_commit_id`, `original_line`, `original_start_line`을 쓴다. `subject_type`이 `file`인 파일 단위 댓글은 줄 번호가 와도 `no_line`이다. 답글과 봇 계정 댓글은 뺀다. 작성자 이름은 읽지 않는다
- 결과: `scores`의 한 줄이 `name`, `finding_id`, `author`(`bot`·`human`), `value`(`true`·`false`·`null`), `undecidable`(이유)과 위치를 담는다. `name`은 `bot-record`의 Score 이름이자 온톨로지 Finding 속성 이름이다
- 합계: `summary`에 작성 주체별 `true`·`false`·`undecidable` 개수와 `rate`(`true / (true + false)`, 판정이 없으면 `null`)
- 바뀜: 범위 안 줄의 수정·삭제, 범위 안쪽에 끼워 넣은 줄. 범위 바로 앞뒤에 끼워 넣은 줄은 아니다
- 줄 이동: 위쪽 삽입·삭제로 밀린 줄과 파일 이름 바꿈은 따라간다
- `outdated`는 머지 전에 바뀐 범위면 머지 커밋에서 그 자리를 대신한 hunk 전체를 본다
- 종료 코드: 0 채점 끝(판정 불가 포함), 1 입력 해석 불가·머지 커밋 없음·7일 창이 안 끝남·git 실패, 2 사용법·파일 입출력

판정 불가(`value: null`) 이유:

| 코드 | 조건 |
|---|---|
| `no_line` | 줄이 없는 댓글(파일 단위) |
| `old_side` | 지워진 쪽 줄에 단 댓글 |
| `commit_missing` | 리뷰한 커밋이 clone에 없음(force push, 얕은 clone) |
| `not_in_commit` | 리뷰한 커밋에 그 파일이 없음 |
| `range_out_of_file` | 줄 범위가 파일 밖 |
| `not_regular_file` | 심볼릭 링크, 서브모듈 |
| `file_deleted` | 파일이 지워졌거나 git이 이름 바꿈을 못 찾음 |
| `binary` | hunk가 없는 차이 |
| `moved` | 지워진 범위가 같은 글자 그대로 다른 자리에 생김 |
| `range_removed` | `outdated`에서 머지 커밋에 남은 줄이 없음 |

한계:

- 두 커밋의 최종 차이만 본다. 바꿨다가 되돌린 줄은 바뀌지 않은 것으로 센다
- `merged`는 그사이 main에서 들어온 다른 PR의 같은 줄 변경도 반영으로 센다
- 다른 파일로 옮긴 코드, 일부만 옮긴 범위는 바뀐 것으로 센다
- `--ref`는 머지 7일 뒤까지 fetch한 상태여야 한다. 명령은 이를 확인하지 못한다

### 머지 뒤 14일·30일·90일 되돌림·후속 수정

`reviewbot score followup`은 PR이 넣은 줄을 머지 커밋부터 따라가며 창 안의 되돌림·후속 수정을 놓침 후보로 남긴다. 창은 `--days`로 고르고 Score 이름은 `revert_or_fix_within_14d`(기본값), `_30d`, `_90d`다. `value`는 후보이고 확정은 사람 라벨이 한다. 계약은 [docs/design/v0.2.md](docs/design/v0.2.md)의 #11 절이다.

```sh
gh api --paginate --slurp "repos/<owner>/<name>/pulls?state=closed&base=<브랜치>&sort=updated&direction=desc&per_page=100" > pulls.json

# 머지 14일 뒤. 30일·90일 뒤에는 --days 30, --days 90
reviewbot score followup --repository <owner/name> --pr <번호> --merge-sha <커밋> --ref origin/main \
  --rules rules --pulls pulls.json [--days <14|30|90>] [--before <커밋>] [--findings <validate 결과> --review-sha <커밋>] \
  [--repo <clone 경로>] [--out <파일>]
```

| `kind` | 조건 | `value`를 `true`로 만듦 |
|---|---|---|
| `revert` | 이 PR을 되돌린다는 표시(`reverts commit <이 PR의 커밋>`, `Reverts <owner/name>#<번호>`, `Revert "<제목>"`)가 있고 PR이 바꾼 파일을 바꿈 | 예 |
| `fix` | PR이 넣은 줄을 바꿨고 PR 제목(없으면 커밋 제목)이나 라벨에 수정 신호가 있음 | 예 |
| `same_lines` | PR이 넣은 줄을 바꿨고 수정 신호가 없음 | 아니요 |

- 창이 끝났는지와 `value`는 `bot-record`의 `record.CorrectedWithin`이 판정한다. 창 끝과 같은 시각의 커밋은 창에 들고 채점은 창 끝을 지난 뒤에만 한다
- `--ref`는 창 끝까지 fetch한 상태여야 한다. 명령은 이를 확인하지 못한다
- `--pulls`: 커밋 메시지를 비우고 squash하는 저장소는 `Reverts`가 PR 본문에만 남아 필요하다
- `--before`: rebase 머지한 PR은 머지 직전 커밋을 준다. 기본값은 머지 커밋의 첫째 부모
- 후보의 `lines`는 머지 커밋 기준이다. `covered_by`는 그 줄에 단 봇 지적 id이고 지적 입력이 없으면 `null`이다. 머지 커밋으로 자리를 옮길 수 없는 지적은 빠진다
- `covered_unknown`은 리뷰한 커밋이 clone에 없어 그 줄에 달았는지 판정하지 못한 봇 지적 id다. 비어 있지 않은 후보는 `covered_by`가 `[]`여도 지적이 없던 자리로 보지 않는다. 지적 입력이 없으면 `null`이다
- 판정 불가: `no_added_lines`(넣은 줄이 없음), `untracked`(파일 삭제, 줄 옮김, 바이너리·링크 전환으로 끝까지 따라가지 못한 줄이 있고 `true` 후보가 없음). 놓친 줄은 `lost`에 남는다
- 종료 코드: 0 채점 끝, 1 입력 해석 불가·창이 안 끝남·머지 커밋이 `--ref`의 first-parent 이력에 없음·`--before`가 조상이 아님·git 실패, 2 사용법·파일 입출력(`measure.yaml` 없음 포함)
- 한계: 다른 파일에서 고친 수정, 줄을 바꾸지 않은 회피 수정은 찾지 못한다

## 라벨

정밀도는 사람이 표본에 단 라벨로 계산한다. 형식과 라벨 값은 [labels/README.md](labels/README.md), 계약은 [docs/design/v0.2.md](docs/design/v0.2.md)의 #12 절이다.

```sh
reviewbot sample --week <주> --records records --rules rules --out labels/<주>.yaml
reviewbot labels --labels labels --records records [--changed-by <GitHub 계정 종류>]
```

- `sample`: 분류(`category`)마다 `min(전체, max(min_per_rule, 올림(전체 × percent / 100)))`건을 시드 해시 순으로 고른다. 놓침 후보는 `revert`, `fix`를 전부 넣는다. `--out`이 이미 있으면 덮어쓰지 않는다
- `labels`: 폴더의 모든 라벨 파일을 그 주의 기록과 대조하고 `라벨 파일 N개, 라벨 M건, 라벨 전 K건`을 쓴다. `M`은 라벨을 단 항목, `K`는 `label: null` 항목이다
- 기록에 없는 PR·지적 id, 대상에 쓸 수 없는 라벨, 같은 지적의 라벨 둘, 봇 계정의 `by`, `<주>.yaml`·`README.md`가 아닌 파일 이름은 실패한다
- YAML 해석 오류는 줄 번호와 오류 종류만 쓴다. 파일의 키와 값은 옮기지 않는다. 규칙, 거절 기록, 정답 사례 파일도 같다
- 규칙과 정답 사례의 값 검사 오류는 위치(`rules[0]: paths[1]`, 이름 순 몇 번째 항목)와 오류 종류만 쓴다. glob, 심각도, 정규식, 형식에 맞지 않는 폴더 이름은 옮기지 않는다
- 모든 명령의 오류가 입력 값 대신 위치를 쓴다. diff와 JSON은 줄이나 바이트 번호, 라벨 폴더는 이름 순 몇 번째 항목, 채점은 몇 번째 대상, 명령줄은 플래그 이름이나 몇 번째 인자다. 경로도 `--rules의 measure.yaml`처럼 플래그 이름으로 쓴다. git의 stderr는 옮기지 않고 하위 명령과 종료 코드만 쓴다. 형식을 확인한 주 이름(`2026-W52`)과 사례 이름은 위치라서 쓴다
- `--changed-by`: 라벨 폴더를 바꾼 PR 작성자의 `user.type`. `User`나 빈 값이 아니면 실패한다. CI가 채운다
- 종료 코드: 0 완료, 1 검사 실패(그 주의 기록 파일 없음, 이미 있는 `--out` 포함), 2 사용법·파일 입출력(라벨·기록 폴더 없음, `sample`의 기록 파일 없음 포함)

## 주간 보고

merge한 PR의 지적과 채점을 주 단위 기록으로 모으고 보고를 만든다. 순서와 지표의 뜻은 [docs/reports/README.md](docs/reports/README.md), 계약은 [docs/design/v0.2.md](docs/design/v0.2.md)의 #17 절이다.

```sh
bash scripts/fetch-week.sh <owner/repo> <base 브랜치> <시작일> <끝일(제외)> <출력 폴더>
reviewbot collect --week <주> --repository <owner/name> --repo <clone> --ref <머지한 브랜치> \
  --in <출력 폴더> --rules rules --out records/<주>.json
reviewbot report --week <주> --records records --labels labels --out docs/reports/<주>.md
```

- `collect`: 네트워크를 쓰지 않고 받은 파일과 로컬 git만 읽는다. `--out`이 있으면 다른 저장소의 PR과 기존 지적을 남긴다. 7일·14일 창이 안 끝난 채점은 `null`이다
- 다시 실행할 때 clone에 리뷰한 커밋이 없으면(PR head를 fetch하지 않은 새 clone) 기존 채점(`followup`의 `covered_by` 포함)을 그대로 둔다. 기존 판정이 없는 지적은 `commit_missing`과 `covered_unknown`으로 남고, PR head를 fetch한 clone에서 다시 실행하면 채워진다. 채점이 덜 끝난 기존 PR이 `pulls.json`에 없으면 종료 코드 1이고 기록을 바꾸지 않는다
- `report`: 반영과 확정된 놓침을 심각도별로 같은 표에 둔다. 라벨 파일이 없어도 만든다. 같은 입력이면 같은 바이트다
- 종료 코드: 0 완료, 1 입력 해석 불가·끝나지 않은 주·채점 실패, 2 사용법·파일 입출력(`collect`의 입력 파일 없음, `report`의 기록 파일 없음 포함)

## 개선 PR

`weekly` 워크플로가 월요일마다 두 주(14일)의 기록과 라벨로 분류별 값을 계산하고, 문턱에 미달한 분류가 있으면 `docs/proposals/<주>.md` 하나를 더하는 PR을 연다. 계약은 [v0.2.md](docs/design/v0.2.md)의 #15 절이다.

```sh
reviewbot propose --week <주> --records records --labels labels \
  --rejected docs/proposals/rejected.yaml --eval docs/eval --rules rules --out <새 폴더>
```

| 값 | 문턱(`rules/measure.yaml`) | 최소 분모 | 제안 |
|---|---|---|---|
| 정밀도 | 65% 미만 | 라벨 10 | 비활성화 |
| 줄 변경률(머지 전 반영이나 7일 Outdated) | 25% 미만 | 판정 20 | 비활성화 |
| 등급 과대율 | 30% 이상 | 라벨 10 | 심각도 상한 |

- 제안만 한다. `rules/`는 바꾸지 않는다
- 거절한 안은 [docs/proposals/rejected.yaml](docs/proposals/rejected.yaml)에 남기면 다시 올리지 않는다. 순서는 [docs/proposals/README.md](docs/proposals/README.md)
- 회귀 결과는 [docs/eval/](docs/eval/README.md)의 가장 최근 파일을 PR 본문에 붙인다
- 열린 개선 PR이 있거나 그 주의 제안 문서가 main에 있으면 새로 열지 않는다
- 저장소 설정 「Allow GitHub Actions to create and approve pull requests」가 필요하다. 지금은 꺼져 있다
- 종료 코드: 0 완료(제안 없음 포함), 1 입력 형식 오류·창이 안 끝난 주, 2 사용법·파일 입출력(거절 파일 없음 포함)

## 평가

모델·프롬프트 교체 전후를 정답 PR 세트에서 짝지어 비교한다. 사례와 설정 파일 형식은 [goldset/README.md](goldset/README.md), 계약은 [v0.2.md](docs/design/v0.2.md)의 #13 절이다.

```sh
reviewbot eval --goldset goldset --config a.yaml --config b.yaml --runs 2 --out <새 폴더>
```

- 사례 × 회차 × 설정(A, B 순)마다 지적 모델을 한 번 부른다. 입력은 `analyze`와 같은 함수로 만들고 저장소 규칙 구간은 비운다
- 검사기를 통과한 지적만 기대 지적과 대조한다. 경로가 같고 줄이 겹치는 짝을 겹침 비율 순으로 하나씩 정한다
- `eval.json`, `eval.md`, `runs.jsonl`(모델 호출마다 `record.Run` 한 줄)을 만든다. 평균 하나로 합치지 않고 모델이 쓴 본문은 넣지 않는다
- 비교 값은 `b_better`, `a_better`, `overlap`, `undecidable`이다. 실패한 회차의 개수는 `null`이다
- `bot.data_scope`는 `internal`로 남긴다. 고객 데이터를 정답 사례로 만들지 않는다
- `bot.version`은 빌드의 커밋이고 빌드 정보에 없으면 `unknown`이다

## 이해 확인 문제

PR 작성자가 자기 변경을 이해했는지 보는 디버깅형 객관식 문제다. 머지와 관계없고 상태 체크를 만들지 않는다. 계약은 [v0.2.md](docs/design/v0.2.md)의 #16 절이다.

```sh
MODEL_API_KEY=<키> reviewbot quiz generate --context <폴더> --repo-dir <폴더> --provider <이름> --model <이름> \
  --rules rules --prompt prompts/quiz.md --out <새 폴더> --run-out <run.json>

gh api repos/<owner>/<name>/pulls/<번호> > pull.json
gh api --paginate --slurp "repos/<owner>/<name>/issues/<번호>/comments?per_page=100" > comments.json
reviewbot quiz score --quiz <quiz.json> --pull pull.json --comments comments.json [--out <파일>]
```

- `generate`: 모델에는 diff만 준다. 근거 줄이 head 커밋의 파일과 글자가 다르거나 diff 밖 파일이면 그 문항을 버린다. 최대 5문항(`rules/quiz.yaml`)
- 결과는 `quiz.json`(버린 이유별 개수 포함)과, 남은 문항이 있을 때 댓글 본문 `quiz.md`다. 정답과 근거 줄은 `<details>` 안에만 있다
- `quiz.json`은 정답을 담는다. artifact로 올리면 읽기 권한자가 볼 수 있다
- `score`: `github-actions[bot]`이 단 퀴즈 댓글 뒤에 PR 작성자가 처음 쓴 `/quiz 1C 2A` 댓글만 `quiz_attempted`, `quiz_correct`로 채점한다. 고친 답은 정답으로 세지 않는다
- 답 앞에 작성자가 고친 댓글이 있으면 그 댓글이 첫 답이었는지 알 수 없어 `quiz_correct`를 모두 `edited`(판정 불가)로 둔다. 답과 관계없는 댓글을 고쳐도 같다
- `<details>`를 펼쳤는지는 GitHub에서 잴 수 없다. 답을 보기 전에 풀었는지 알 수 없어 정답률은 상한값으로 읽는다
- 첫 답 댓글을 지우고 다시 답한 것도 가려내지 못한다. 지운 댓글은 댓글 목록에 없다
- 종료 코드: `generate`는 0 완료, 1 입력 해석 불가·모델 실패, 2 사용법·파일 입출력(`quiz.yaml` 없음, 이미 있는 `--out` 포함). `score`는 0 완료(틀린 답 포함), 1 입력 해석 불가, 2 사용법·파일 입출력

## 문서 지침 대조

`reviewbot doccheck`은 PR이 바꾼 설계서와 사고 보고서를 지침 파일과 대조해 빠진 항목마다 지침 번호가 달린 의견을 남긴다. 병합과 승인을 막지 않고 상태 체크를 만들지 않는다. 반영할지는 사람이 정한다. 계약은 [rb-22.md](docs/design/tasks/rb-22.md)다. **아직 리뷰 워크플로에 연결하지 않아 실제 PR에는 의견이 남지 않는다.**

```sh
MODEL_API_KEY=<키> reviewbot doccheck --context <폴더> --repo-dir <폴더> \
  --guideline rules/guidelines/security.yaml [--guideline <파일> ...] \
  --provider <이름> --model <이름> --rules rules --prompt prompts/doccheck.md --out <새 폴더> --run-out <run.json>
```

- 대상은 head 커밋의 `.md`이고 종류는 경로로만 가른다(`rules/documents.yaml`). 지운 파일은 뺀다. diff가 아니라 문서 전체를 대조하므로 오탈자만 고친 PR에서도 의견이 나온다
- 문서마다 모델을 한 번 부르고 항목마다 `met`, `missing`, `not_applicable` 가운데 하나를 받는다. 의견은 `missing`뿐이다
- 버리는 답: 번호가 없거나 이 문서에 물은 항목에 없는 번호, 문서의 줄과 다르거나 제목 줄뿐인 근거를 든 `met`, 1000바이트를 넘는 본문. 이유별 개수는 `dropped`에 남고 답이 없는 항목은 `unanswered`에 남는다
- 모델이 쓴 글은 `finding.Sanitize`와 `finding.MaskSecrets`를 거친다. 비밀값은 토큰 모양이나 `password=` 같은 이름으로 알아보는 것만 `{비밀값 가림}`으로 바꾼다. `token: password: <값>`처럼 이름이 연달아 나오면 마지막 이름 뒤의 값을 가린다. 지적의 본문에는 적용하지 않는다
- 결과는 `doccheck.json`과, 대상 문서가 있을 때 사람이 읽는 `doccheck.md`다. 인용한 문서의 글은 남기지 않고 줄 번호만 남긴다
- 자기 지침은 같은 형식의 파일을 `--guideline`으로 더한다. 번호는 준 파일 전체에서 겹치지 않아야 하고 한 종류에 50개까지다. 문서 폴더가 다르면 자기 `documents.yaml`이 있는 폴더를 `--rules`로 준다

| 종료 코드 | 경우 |
|---|---|
| 0 | 대조를 끝냄. 의견의 수, 버린 답, 문서별 호출 실패(`not_checked`)와 관계없음. 대상 문서가 없으면 모델을 부르지 않음 |
| 1 | 지침·`documents.yaml`·`meta.json` 해석 불가, 커밋 없음, `customer`, 키 없음, 모르는 제공자. 결과 폴더를 만들지 않음 |
| 2 | 사용법, 파일 입출력(이미 있는 `--out` 포함) |

## 검증

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
bash scripts/lint-workflows.sh
```

## 확인한 것과 못 한 것

- 확인: `policy`의 단위 테스트(규칙 파일 형식 오류, glob, 상한·하한·문턱 경계, 중복의 경로·줄 겹침·유사도 경계)
- 확인: `gate`와 작성자용 표시의 단위 테스트(고정 git 저장소의 충돌 해소·변경 섞인 병합, 이력 거르기, 상한)
- 못 함: 재리뷰 상한과 base 병합 생략. `gate`를 워크플로에 연결하기 전이라 실행되지 않음
- 못 함: 실행 요약을 작성자가 실제로 읽는지, 인용 블록의 지적이 실행 요약 화면에서 어떻게 보이는지(#9)
- 확인: 가짜 `gh`로 `fetch-pr.sh`의 호출 순서, 닫힌 PR에 실제 `gh`로 `fetch-pr.sh` 실행
- 못 함: 유사도 0.6이 맞는지. 실제 PR의 봇 댓글로 중복이 걸러지는지(#9)
- 못 함: 문턱 0.7과 상한 값이 맞는지. 지적 라벨이 쌓인 뒤 측정하고 사람이 조정
- 못 함: 본문의 코드 블록이 닫히지 않았을 때 GitHub 화면에서 「근거 줄」이 어떻게 보이는지
- 확인: `finding`·`cmd/reviewbot`의 단위 테스트(`go test -race ./...`), `git diff`로 만든 diff에 CLI 실행, 이유 코드 17개를 하나씩 빼면 해당 테스트가 실패함, `Sanitize` 퍼징 2분
- 확인: `runrecord`·`record` 명령의 단위 테스트. 기록한 줄을 `bot-record`의 해석기로 다시 읽어 `Validate` 통과
- 확인: `score`의 단위 테스트. 고정 git 저장소로 반영·미반영·줄 이동·파일 삭제, 봇 지적과 사람 댓글의 작성 주체 구분, 7일 창 경계
- 확인: `verify`의 단위 테스트(네 등급, 손으로 쓴 응답과 가짜 클라이언트), 검증 실패가 `plan`까지 질문으로 남음
- 확인: go test, pytest 9(`-v`, `-rA`, xdist), cargo test, node 24(`spec`, `tap`)의 실제 출력에서 `verify`가 읽은 식별자와 결과
- 확인: node 20·22(`spec`, 색상), gotestsum 1.13(`testname`, `pkgname`, `testdox`, 색상), unittest(Python 3.9·3.14, 색상), cargo-nextest 0.9.154(재시도, 색상)의 실제 출력에서 `verify`가 읽은 식별자와 결과
- 못 함: jest, vitest, mocha의 실제 출력. 걸린 시간 없이 `✖`로 실패를 적는 도구의 줄은 근거에서 빠진다
- 못 함: 실제 검증 모델 호출과 근거 일치율. 로그 한 줄이 지적과 관련 있는지(규칙 코드는 줄이 로그에 있고 이름이 그 줄의 테스트이고 줄의 결과가 test job 상태와 같은지만 봄. 관련 없는 테스트의 실패 줄은 막지 못함)
- 못 막음: 테스트 로그는 PR 코드가 꾸밀 수 있다. 반증에 소스 근거를 함께 요구하고, 모든 지적이 반증돼도 뺀 개수를 표시한다
- 확인: `analyze`의 단위 테스트(손으로 쓴 응답과 가짜 클라이언트), `analyze` → `validate` 연결, `--model-runs` 기록
- 못 함: 실제 모델 호출. 코드 울타리 없이 JSON만 내는 비율, 줄 번호 정확도, 토큰·시간 한도가 맞는지
- 못 함: 모델이 diff 안의 지시를 따르지 않는지. 구간 표식은 입력을 구분할 뿐 주입을 막지 못한다
- 못 함: Actions에서 `analyze`와 `record` 실행
- 확인: `context`·`plan`·워크플로 파일 검사의 단위 테스트, actionlint(shellcheck 포함)·zizmor 1.33.1, 닫힌 PR에 `fetch-pr.sh`와 `plan` 실행
- 못 함: `review.yml`을 GitHub에서 호출부터 게시까지 실행. 확인할 항목은 설계 문서 「확인한 것과 확인 못 한 것」에 있고 #9에서 확인
- 못 함: 리뷰 게시 API가 `review.json`을 받는지. 쓰기 요청을 보내지 않음
- 못 함: 실제 PR의 리뷰 댓글과 squash 머지에 `score` 실행
- 못 함: 머지 7일 뒤 예약 실행, 결과의 온톨로지 반영
- 확인: `weekly`·`sample`·`labels`의 단위 테스트(지어낸 기록·라벨). 표본 id는 구현과 따로 계산한 값과 비교. CI의 라벨 검사 단계는 PR 실행으로 확인
- 못 함: 봇 지적이 든 실제 기록으로 `sample`·`labels` 실행
- 확인: `report`·`collect`의 단위 테스트(지어낸 기록, 고정 git 저장소, 가짜 `gh`), 안전장치를 하나씩 빼면 해당 테스트가 실패함
- 확인: 이 저장소의 병합 PR에 `fetch-week.sh`, `collect`, `report` 실행(봇 지적 0건)
- 확인: 재수집·재실행(얕은 clone, 첫 채점의 커밋 없음, 입력에서 빠진 PR, 중복 응답, 이미 있는 제안 문서)의 단위 테스트(고정 git 저장소, 가짜 `gh`)
- 못 함: 실제 저장소에서 제안 문서가 있는 주의 `open-proposal.sh` 실행
- 못 함: 실제 1주 보고. 봇이 실제 PR을 리뷰한 주가 아직 없음(#4, #9). 실제 artifact의 내려받기와 `result.json` 읽기도 같은 이유로 확인하지 못함
- 못 함: 커밋이 둘 이상인 PR을 rebase로 머지한 경우. `collect`는 마지막 커밋이 넣은 줄만 따라간다(`score followup --before`로 따로 확인)
- 못 막음: 사람 계정을 쓰는 에이전트가 단 라벨. `by`와 PR 작성자 종류로는 구분하지 못한다
- 못 함: 손으로 더한 라벨 항목이 표본인지 확인. 검사는 기록에 있는지만 본다
- 못 함: 비율 30%와 분류별 5건이 맞는지. 라벨에 드는 시간을 재고 사람이 조정
- 확인: `score followup`의 단위 테스트. 고정 git 저장소로 revert·같은 줄 수정·다른 줄 수정 구분, 14일·30일·90일 창의 경계와 판정
- 확인: 이 저장소의 병합 PR 12건에 `FollowUps` 실행(시각만 창 뒤로 둠). squash 이력에서 오류 없이 끝남
- 확인: 머지 90일이 지난 공개 저장소(`spf13/cobra`)의 PR 6건에 `score followup --days 14·30·90` 실행. 오류 없이 끝났고 후보는 `same_lines` 1건
- 못 함: 봇이 리뷰한 PR에 창이 끝난 뒤 `score followup` 실행, 예약 실행
- 못 함: 30일·90일 채점을 주간 기록과 보고에 넣는 일. `score followup`의 결과 파일로만 나온다
- 못 함: 수정 신호가 실제 fix PR을 잡는 비율. rebase 머지 저장소의 PR 목록 `merge_commit_sha` 대응
- 못 함: 실제 모델 출력이 이 형식과 얼마나 맞는지(`bad_json`·`missing_field` 비율)
- 못 함: GitHub가 `＠`를 멘션으로 처리하지 않는지, `&lt;`·`&amp;#64;`가 화면에 어떻게 보이는지. 테스트 저장소 PR 댓글로 확인해야 한다
- 못 함: GitHub PR `.diff`와 `git diff` 출력의 차이(이름 바꿈 표기, 바이너리 줄). 테스트 데이터는 `git diff` 기준이다
- `severity` 네 단계와 `category` 형식은 `bot-record`에 정의가 없어 이 저장소에서 정했다. 집계 전에 바꾸려면 지금 정해야 한다
- 확인: `eval`·`reviewbot eval`의 단위 테스트(지어낸 사례 둘, 가짜 클라이언트), 안전장치를 하나씩 빼면 해당 테스트가 실패함
- 못 함: 실제 모델로 잰 탐지 수와 회차 사이의 흔들림. 2회 반복으로 충분한지
- 못 함: 검증 모델까지 포함한 비교. `eval`은 지적 단계만 비교한다
- 못 함: 사례의 라이선스 표기가 맞는지. 사람이 확인한다
- 모델 제공자 어댑터는 구현 전이다. 놓침은 후보 탐지, 사람 라벨, 주간 보고의 집계까지 있다
- 확인: `propose`, `weekly.yml`, `open-proposal.sh`의 단위 테스트(지어낸 기록·라벨, 가짜 `gh`), 안전장치를 하나씩 빼면 해당 테스트가 실패함, actionlint(shellcheck 포함)·zizmor 1.33.1
- 못 함: `weekly` 워크플로의 GitHub 실행, `open-proposal.sh`의 실제 GitHub 실행, 실제 개선 PR. 라벨이 쌓이고(#4, #9) 저장소 설정을 켜야 함
- 못 함: 개선안 문턱이 맞는지. 근거 글의 값이고 대상 코드가 다름
- 못 함: 여러 분류가 한꺼번에 제안돼 본문이 GitHub PR 본문 한도를 넘는 경우. 넘으면 PR 생성이 실패하고 브랜치를 지움
- 확인: `quiz`·`reviewbot quiz`의 단위 테스트(손으로 쓴 응답과 가짜 클라이언트, 지어낸 댓글), 안전장치를 하나씩 빼면 해당 테스트가 실패함
- 못 함: 실제 모델이 낸 문항의 정답이 맞는지. 규칙 코드는 근거 줄이 있는지만 보고 코드를 실행하지 않는다
- 못 함: 테스트 저장소 PR의 퀴즈 댓글 게시와 실제 답 댓글의 채점(#4, #20, #21 뒤). 게시 계정이 `github-actions[bot]`이 아니게 되면 채점의 계정 상수를 함께 바꾼다
- 못 함: 퀴즈 호출의 `record.Span`·`record.Run` 기록. 워크플로에 연결할 때 더한다
- 확인: `doccheck`·`reviewbot doccheck`의 단위 테스트(누락을 심은 설계서와 사고 보고서, 손으로 쓴 응답과 가짜 클라이언트), 안전장치를 하나씩 빼면 해당 테스트가 실패함
- 못 함: 실제 모델이 누락을 찾는 비율과 잘못 짚는 비율. 문서 수·시간·토큰 한도와 경로 규칙이 맞는지
- 못 함: `doccheck`의 워크플로 연결과 `record.Span` 기록. 연결할 때 지킬 것은 [rb-22.md](docs/design/tasks/rb-22.md)에 있다
- 못 막음: 문서 안의 지시를 따른 답 가운데 문서의 다른 줄을 정확히 옮긴 `met`과 그럴듯한 이유의 `not_applicable`. `not_applicable`의 번호는 `doccheck.md`에 적는다
- 못 막음: 형식이 없는 짧은 비밀번호와 사람 이름. `MaskSecrets`가 알아보지 못한다.
