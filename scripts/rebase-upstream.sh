#!/usr/bin/env bash
# Rebases main on Mic92/sops-nix master and runs the fork tests.
# It does not push. It prints the push commands when everything passed.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

upstream_url="https://github.com/Mic92/sops-nix.git"
fork_tests='Decrypt|MixedFormats'

if [[ $(git branch --show-current) != main ]]; then
  echo "rebase-upstream: switch to main first" >&2
  exit 1
fi
if [[ -n $(git status --porcelain --untracked-files=no) ]]; then
  echo "rebase-upstream: working tree has uncommitted changes" >&2
  exit 1
fi

if ! git remote get-url upstream >/dev/null 2>&1; then
  git remote add upstream "$upstream_url"
fi
git fetch --quiet upstream master
git fetch --quiet origin main

if [[ $(git rev-parse HEAD) != $(git rev-parse origin/main) ]]; then
  echo "rebase-upstream: local main differs from origin/main; push or reset first" >&2
  exit 1
fi
if git merge-base --is-ancestor upstream/master HEAD; then
  echo "main already contains upstream/master"
  exit 0
fi

old=$(git rev-parse --short HEAD)
base=$(git merge-base HEAD upstream/master)

echo "Upstream commits to take in:"
git log --no-decorate --oneline "HEAD..upstream/master"
echo
echo "Upstream changes to the files the fork patches:"
git diff --stat "$base" upstream/master -- \
  pkgs/sops-install-secrets/main.go modules/home-manager/sops.nix
echo

# Keeps the old tip reachable, so an older flake.lock that pins it still fetches.
# Lightweight and unsigned on purpose: tag.gpgSign would open an editor here.
tag="pre-rebase-$(date +%Y%m%d)-${old}"
git tag --no-sign --force "$tag" >/dev/null

if ! git rebase upstream/master; then
  echo >&2
  echo "rebase-upstream: conflicts. Resolve them and run 'git rebase --continue'," >&2
  echo "or run 'git rebase --abort' to go back. Then rerun this script's tests:" >&2
  echo "  go test ./pkgs/sops-install-secrets -run '${fork_tests}'" >&2
  exit 1
fi

if command -v go >/dev/null 2>&1; then
  go test ./pkgs/sops-install-secrets -run "$fork_tests"
else
  nix develop --command go test ./pkgs/sops-install-secrets -run "$fork_tests"
fi
nix build --no-link .#sops-install-secrets

cat <<EOF

Rebased and tests passed. Fork commits now on top of upstream:
$(git log --no-decorate --oneline upstream/master..HEAD)

Push when you are satisfied with the upstream diff:
  git push origin ${tag}
  git push origin upstream/master:refs/heads/master
  git push --force-with-lease origin main
EOF
