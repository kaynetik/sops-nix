#!/usr/bin/env bash
# Reports upstream commits that the checked-out branch does not contain, as a
# single GitHub issue. Read-only towards git remotes: it never pushes.
#
# Needs a full clone, plus GH_TOKEN and GH_REPO for the gh CLI.
# DRY_RUN=1 prints the issue instead of creating or editing it.
set -euo pipefail

upstream_repo="Mic92/sops-nix"
upstream_branch="master"
title_prefix="Upstream:"

git fetch --quiet "https://github.com/${upstream_repo}.git" "$upstream_branch"
upstream=$(git rev-parse FETCH_HEAD)
head=$(git rev-parse HEAD)
base=$(git merge-base "$head" "$upstream")
count=$(git rev-list --count "${head}..${upstream}")

existing=""
if [[ -z ${DRY_RUN:-} ]]; then
  existing=$(gh issue list --state open --limit 100 --json number,title \
    --jq "map(select(.title | startswith(\"${title_prefix}\"))) | .[0].number // empty")
fi

if [[ $count -eq 0 ]]; then
  echo "up to date with ${upstream_repo} ${upstream_branch} (${upstream})"
  if [[ -n $existing ]]; then
    gh issue close "$existing" --comment "main now contains upstream ${upstream}."
  fi
  exit 0
fi

# Trial rebase on a detached HEAD, to report whether the fork commits still apply.
git -c advice.detachedHead=false checkout --quiet --detach "$head"
if git -c user.name=upstream-watch -c user.email=upstream-watch@invalid \
  rebase --quiet "$upstream" >/dev/null 2>&1; then
  rebase_result="applies cleanly"
else
  conflicts=$(git diff --name-only --diff-filter=U | tr '\n' ' ')
  rebase_result="CONFLICTS in: ${conflicts:-unknown}"
  git rebase --abort >/dev/null 2>&1 || true
fi
git checkout --quiet --detach "$head"

title="${title_prefix} ${count} new commits on ${upstream_repo} ${upstream_branch}"
body=$(mktemp)
{
  echo "\`${upstream_repo}\` \`${upstream_branch}\` is ${count} commits ahead of \`main\`."
  echo
  echo "- Upstream head: \`${upstream}\`"
  echo "- Review: https://github.com/${upstream_repo}/compare/${base}...${upstream}"
  echo "- Trial rebase of the fork commits: ${rebase_result}"
  echo
  echo "Follow \`maintenance.md\`: review the diff, then run \`scripts/rebase-upstream.sh\`."
  echo
  echo "Files changed upstream:"
  echo
  echo '```'
  git diff --stat "${base}" "${upstream}" | tail -n 40
  echo '```'
  echo
  echo "Commits (newest first, at most 50):"
  echo
  # Fenced so that commit subjects cannot mention users or link issues.
  echo '```'
  git log --no-decorate --format='%h %ad %s' --date=short -n 50 "${head}..${upstream}" | tr -d '`'
  echo '```'
} >"$body"

if [[ -n ${DRY_RUN:-} ]]; then
  echo "$title"
  cat "$body"
elif [[ -n $existing ]]; then
  gh issue edit "$existing" --title "$title" --body-file "$body"
else
  gh issue create --title "$title" --body-file "$body"
fi
