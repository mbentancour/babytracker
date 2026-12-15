#!/usr/bin/env bash
# Compares the Go release pinned in the add-on's Dockerfile (GO_VERSION and
# one SHA-256 per architecture) with what https://go.dev/dl/ lists for it.
#
#   check-addon-go.sh [Dockerfile [saved copy of the go.dev listing]]
set -euo pipefail

dockerfile=${1:-Dockerfile}
listing=${2:-}

version=$(sed -n 's/^ARG GO_VERSION=//p' "$dockerfile")
if [ -z "$version" ]; then
  echo "::error file=$dockerfile::no GO_VERSION found"
  exit 1
fi

if [ -z "$listing" ]; then
  listing=$(mktemp)
  curl -fsSL 'https://go.dev/dl/?mode=json&include=all' -o "$listing"
fi

status=0
for arch in amd64 arm64 armv6l 386; do
  file="go${version}.linux-${arch}.tar.gz"
  listed=$(jq -r --arg f "$file" '.[].files[] | select(.filename == $f) | .sha256' "$listing")
  pinned=$(sed -n "s/^ *${arch}) GO_SHA256=\([0-9a-f]\{64\}\) ;;.*/\1/p" "$dockerfile")
  if [ -z "$listed" ]; then
    echo "::error file=$dockerfile::go.dev does not list $file"
    status=1
  elif [ "$pinned" != "$listed" ]; then
    echo "::error file=$dockerfile::$file: pinned SHA-256 is ${pinned:-missing}, go.dev lists $listed"
    status=1
  else
    echo "ok  $file  $pinned"
  fi
done
exit $status
