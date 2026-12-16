#!/usr/bin/env bash
# The last release is written by hand in several files at each cut. This
# checks they all say the one the CHANGELOG has on top, so a cut that misses
# one fails in its own pull request.
set -euo pipefail
cd "$(dirname "$0")/../.."

want=$(grep -m1 -oE '^## \[[0-9]+\.[0-9]+\.[0-9]+\]' CHANGELOG.md | tr -d '#[] ')
if [ -z "$want" ]; then
  echo "no release heading found in CHANGELOG.md"
  exit 1
fi

fail=0
# expect <file> <what it holds> <pattern with one group for the version>
expect() {
  local file=$1 what=$2 pattern=$3 found
  found=$(grep -oE "$pattern" "$file" | sed -E "s#$pattern#\1#" | sort -u | tr '\n' ' ' | sed 's/ $//')
  if [ "$found" != "$want" ]; then
    echo "$file: $what says '${found:-nothing}', the CHANGELOG's last release is $want"
    fail=1
  fi
}

expect CITATION.cff "version" '^version: "([0-9.]+)"'
expect deploy/k8s/kustomization.yaml "newTag" 'newTag: ([0-9.]+)'
expect README.md "the in-cluster install's ref" 'deploy/k8s\?ref=v([0-9.]+)'
expect README.md "KUBENDT_TAG" 'KUBENDT_TAG=([0-9.]+)'
expect doc/DEPLOYMENT.md "the in-cluster install's ref" 'deploy/k8s\?ref=v([0-9.]+)'
expect doc/DEPLOYMENT.md "KUBENDT_TAG" 'KUBENDT_TAG=([0-9.]+)'
expect deploy/compose/compose.yaml "KUBENDT_TAG" 'KUBENDT_TAG=([0-9.]+)'
expect doc/How-to-deploy-a-K8s-cluster.md "the Meshnet install's ref" 'deploy/meshnet\?ref=v([0-9.]+)'

if ! grep -qE "^\[$want\]: .*/compare/v[0-9.]+\.\.\.v$want\$" CHANGELOG.md; then
  echo "CHANGELOG.md: no compare link for $want at the end"
  fail=1
fi
if ! grep -qE "^\[Unreleased\]: .*/compare/v$want\.\.\.HEAD\$" CHANGELOG.md; then
  echo "CHANGELOG.md: the Unreleased link does not start at v$want"
  fail=1
fi

[ "$fail" = 0 ] && echo "every file says $want"
exit "$fail"
