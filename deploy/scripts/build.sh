#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/../.." && pwd)"

source "$script_dir/go-version.sh"
require_go_version "$repo_root/backend/go.mod"

py="$(command -v python3 || command -v python || true)"
if [[ -z "$py" ]]; then
  echo "error: python3 is required to run deploy/scripts/build.py" >&2
  exit 1
fi

exec "$py" "$script_dir/build.py" "$@"
