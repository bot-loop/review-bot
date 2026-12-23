#!/usr/bin/env bash
# 사용: fetch-week.sh <owner/repo> <base 브랜치> <시작 YYYY-MM-DD> <끝 YYYY-MM-DD(제외)> <출력 폴더>
set -euo pipefail
repo=$1 base=$2 from=$3 to=$4 out=$5
mkdir "$out"
gh api --paginate --slurp "repos/$repo/pulls?state=closed&base=$base&sort=updated&direction=desc&per_page=100" > "$out/pulls.json"
# 페이지를 넘기는 사이 갱신된 PR이나 새로 올라온 artifact가 있으면 같은 항목이 두 번 온다.
jq -r --arg from "${from}T00:00:00Z" --arg to "${to}T00:00:00Z" \
  '[.[][] | select(.merged_at != null and .merged_at >= $from and .merged_at < $to) | .number] | unique[]' "$out/pulls.json" > "$out/numbers"
while read -r n; do
  pr="$out/pr-$n"
  mkdir -p "$pr/results"
  gh api --paginate --slurp "repos/$repo/pulls/$n/reviews?per_page=100" > "$pr/reviews.json"
  gh api --paginate --slurp "repos/$repo/issues/$n/events?per_page=100" > "$pr/events.json"
  gh api --paginate "repos/$repo/pulls/$n/comments?per_page=100" > "$pr/comments.json"
  gh api --paginate --slurp "repos/$repo/actions/artifacts?name=reviewbot-result-pr$n&per_page=100" > "$pr/artifacts.json"
  jq -r '[.[].artifacts[] | select((.expired | not) and .workflow_run.repository_id == .workflow_run.head_repository_id)
    | "\(.id) \(.created_at | fromdateiso8601)"] | unique[]' "$pr/artifacts.json" > "$pr/ids"
  while read -r id at; do
    mkdir "$pr/results/$at-$id"
    gh api "repos/$repo/actions/artifacts/$id/zip" > "$pr/results/$at-$id/artifact.zip"
  done < "$pr/ids"
done < "$out/numbers"
