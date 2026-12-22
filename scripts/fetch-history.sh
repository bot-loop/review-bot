#!/usr/bin/env bash
# 사용: fetch-history.sh <owner/repo> <PR 번호> <출력 폴더>
set -euo pipefail
repo=$1 pr=$2 out=$3
mkdir -p "$out"
for kind in record result; do
  gh api --paginate --slurp "repos/$repo/actions/artifacts?name=reviewbot-$kind-pr$pr&per_page=100" > "$out/$kind.json"
done
