# 정답 PR 세트

`<사례>/`마다 파일 셋만 둔다. 계약은 [v0.2.md](../docs/design/v0.2.md)의 #13 절이다. 사례 이름은 `^[a-z0-9][a-z0-9-]{0,63}$`이다.

`case.yaml`:

```yaml
version: 1
repository: example/repo
base_sha: 0000000000000000000000000000000000000001
head_sha: 0000000000000000000000000000000000000002
origin: history          # synthetic(지어낸 예시) 또는 history(실제 PR)
license: Apache-2.0
```

`change.patch`: `git diff <base_sha> <head_sha>` 출력.

`expected.yaml`:

```yaml
version: 1
approved_by: []          # 확정한 사람의 GitHub 계정. 비면 초안
findings:
  - id: nil-response
    path: app/client.go
    start_line: 12
    end_line: 13
    category: correctness
    note: 오류를 확인하기 전에 응답을 씀
```

- `findings: []`는 결함이 없는 PR이고 오탐만 센다
- 기대 지적의 자리는 봇 지적과 같은 조건이다: 한 hunk 안, 추가 줄 포함
- 이 폴더에는 `README.md`와 사례 폴더만 둔다

## 승인

- 기대 지적은 사람이 정한다. 에이전트가 쓴 초안은 `approved_by: []`로 둔다
- 내용과 라이선스를 확인한 사람이 자기 GitHub 계정을 `approved_by`에 적는다. 봇 계정은 거부한다
- 초안은 `reviewbot eval`이 건너뛴다. `--include-drafts`로만 돌린다
- 지어낸 사례는 여기에 넣지 않는다. 테스트용 사례는 [eval/testdata/goldset](../eval/testdata/goldset)에 있다

## 실행

설정 파일:

```yaml
version: 1
name: baseline
provider: example-provider
model: example-model
prompt: ../prompts/finder.md   # 설정 파일이 있는 폴더 기준
rules: ../rules
api_key_env: MODEL_API_KEY     # 키가 든 환경 변수의 이름. 키 값은 적지 않음
```

```sh
reviewbot eval --goldset goldset --config a.yaml --config b.yaml --runs 2 --out <새 폴더>
```
