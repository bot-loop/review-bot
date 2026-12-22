#!/usr/bin/env bash
# 사용: fetch-pr.sh <owner/repo> <PR 번호> <출력 폴더>
set -euo pipefail
repo=$1 pr=$2 out=$3
mkdir -p "$out"
if ! gh api -H 'Accept: application/vnd.github.diff' "repos/$repo/pulls/$pr" \
  > "$out/pr.diff" 2> "$out/diff.err"; then
  grep -q 'HTTP 406' "$out/diff.err" || { cat "$out/diff.err" >&2; exit 1; }
  rm "$out/pr.diff"
fi
gh api --paginate --slurp "repos/$repo/pulls/$pr/files?per_page=100" > "$out/files.json"
gh api --paginate --slurp "repos/$repo/pulls/$pr/reviews?per_page=100" > "$out/reviews.json"
gh api --paginate --slurp "repos/$repo/pulls/$pr/comments?per_page=100" > "$out/comments.json"
gh api "repos/$repo/pulls/$pr" > "$out/pull.json"
