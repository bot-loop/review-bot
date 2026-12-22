#!/usr/bin/env bash
# actionlint 1.7.12는 job.workflow_repository와 job.workflow_sha를 모른다. 이 두 이름의 오류만 제외한다.
set -euo pipefail
cd "$(dirname "$0")/.."
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 \
  -ignore 'property "workflow_(repository|sha)" is not defined in object type' \
  .github/workflows/*.yml examples/*.yml
