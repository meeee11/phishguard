#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/../.." && pwd)"

(
  cd "$repo_root/frontend"
  npm run typecheck
  npm run lint
  npm run check:dead-exports
  npm test
)
