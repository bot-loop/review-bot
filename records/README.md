# 주간 기록

`<주>.json`(예: `2026-W52.json`)을 둔다. 그 주(UTC 월요일 00:00 시작)에 머지된 PR과 표시한 지적, 채점 결과를 담는다. 형식은 [v0.2.md](../docs/design/v0.2.md)의 「주간 기록」이고 `weekly.DecodeRecord`가 검사한다.

- 지적 본문은 담지 않는다
- 이 저장소는 공개다. 공개해도 되는 저장소의 기록만 올린다. 비공개 저장소의 기록은 비공개 사본에서 다룬다
- 기록은 `scripts/fetch-week.sh`로 받은 파일을 `reviewbot collect`에 넣어 만든다. 순서는 [docs/reports/README.md](../docs/reports/README.md)
