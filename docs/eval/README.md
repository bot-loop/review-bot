# 회귀 결과

`reviewbot eval`의 결과를 `<YYYY-MM-DD>.json`으로 둔다. 개선 PR의 본문에는 이름이 가장 뒤인 파일이 붙는다.

```sh
reviewbot eval --goldset goldset --config a.yaml --config b.yaml --runs 2 --out <새 폴더>
cp <새 폴더>/eval.json docs/eval/2026-12-23.json
```

- 사람이 PR로 올린다. `weekly` 워크플로는 모델 키가 없어 `eval`을 돌리지 않는다
- 설정 이름, 버전, 사례 이름에는 백틱, `|`, 제어 문자를 쓰지 않는다. 있으면 `propose`가 실패한다
- 이 저장소는 공개다. 비공개 저장소의 코드로 만든 사례의 결과는 올리지 않는다
