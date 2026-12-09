#!/usr/bin/env bash
# check-licences.sh - the licence gate for every Go dependency this service is
# compiled from.
#
# The allowlist is strict: Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, MIT. The
# panel is AGPL-3.0, which is not on the list because the list is about what the
# binary links, not what the project is.
#
# There is no exception list yet. The installation needs one for Fyne's text
# stack; this module has no GUI, and the first dependency that needs an exception
# is the moment to write one down here rather than loosen the list.
#
# Usage: scripts/check-licences.sh
#   GO_LICENSES  path to the binary (default: go-licenses on PATH, then
#                "$(go env GOPATH)/bin/go-licenses")
set -euo pipefail

repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$repo_root"

own_module=amneziawg-controller
allowed_licences='Apache-2.0,BSD-2-Clause,BSD-3-Clause,ISC,MIT'

bin=${GO_LICENSES:-}
if [ -z "$bin" ]; then
  if command -v go-licenses >/dev/null 2>&1; then
    bin=$(command -v go-licenses)
  else
    bin="$(go env GOPATH)/bin/go-licenses"
  fi
fi
if [ ! -x "$bin" ]; then
  echo "check-licences: go-licenses not found at $bin" >&2
  echo "  install it with: go install github.com/google/go-licenses/v2@${GO_LICENSES_VERSION:-v2.0.1}" >&2
  exit 1
fi

if ! "$bin" check ./... --allowed_licenses="$allowed_licences" --ignore "$own_module"; then
  echo "check-licences: this module links a dependency outside $allowed_licences" >&2
  exit 1
fi

# The inventory, so a reviewer can see what changed without reading go.sum.
echo "== dependencies =="
"$bin" report ./... 2>/dev/null | grep -v -E "^(${own_module}),"
