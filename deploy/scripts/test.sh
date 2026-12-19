#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/../.." && pwd)"

source "$script_dir/go-version.sh"
require_go_version "$repo_root/backend/go.mod"

export GOCACHE="${GOCACHE:-$repo_root/.gocache}"

"$script_dir/format.sh"

cd "$repo_root/backend"
go test ./...
