#!/usr/bin/env bash
# 사용: open-proposal.sh <owner/repo> <주> <proposal.md>
set -euo pipefail
repo=$1 week=$2 file=$3
prefix=reviewbot/proposal-
open=$(gh pr list -R "$repo" --state open --limit 100 --json number,headRefName \
  --jq "[.[] | select(.headRefName | startswith(\"$prefix\")) | .number][0] // empty")
if [ -n "$open" ]; then
  echo "::notice::이미 열린 개선 PR #$open이 있어 새로 열지 않음"
  exit 0
fi
branch=$prefix$week
sha=$(gh api "repos/$repo/git/ref/heads/main" --jq .object.sha)
gh api --method POST "repos/$repo/git/refs" -f ref="refs/heads/$branch" -f sha="$sha" > /dev/null
undo() { gh api --method DELETE "repos/$repo/git/refs/heads/$branch"; }
trap undo ERR
base64 < "$file" | tr -d '\n' > "$file.b64"
gh api --method PUT "repos/$repo/contents/docs/proposals/$week.md" \
  -f message="$week 규칙 개선안" -f branch="$branch" -F content=@"$file.b64" > /dev/null
gh pr create -R "$repo" --base main --head "$branch" --title "$week 리뷰 규칙 개선안을 검토해 주세요" --body-file "$file"
