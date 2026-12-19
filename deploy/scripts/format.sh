#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/../.." && pwd)"

source "$script_dir/go-version.sh"
require_go_version "$repo_root/backend/go.mod"

targets=(
  "$repo_root/backend/cmd"
  "$repo_root/backend/internal"
  "$repo_root/backend/pkg"
)

find "${targets[@]}" -type f -name '*.go.[0-9]*' -delete

go_files=()
while IFS= read -r file; do
  go_files+=("$file")
done < <(find "${targets[@]}" -type f -name '*.go' | sort)
if ((${#go_files[@]} > 0)); then
  printf '%s\0' "${go_files[@]}" | xargs -0 -r gofmt -w
fi

find "${targets[@]}" -type f -name '*.go.[0-9]*' -delete
