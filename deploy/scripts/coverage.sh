#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/../.." && pwd)"

source "$script_dir/go-version.sh"
require_go_version "$repo_root/backend/go.mod"

output="coverage.txt"
html=0

while (($#)); do
  case "$1" in
    -o|--output)
      output="${2:?missing value for $1}"
      shift 2
      ;;
    --html)
      html=1
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Usage: deploy/scripts/coverage.sh [--output FILE] [--html]
EOF
      exit 0
      ;;
    *)
      echo "unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

case "$output" in
  /*) ;;
  *) output="$repo_root/$output" ;;
esac

export GOCACHE="${GOCACHE:-$repo_root/.gocache}"

cd "$repo_root/backend"
go test "-coverprofile=$output" ./...
go tool cover "-func=$output"

if ((html)); then
  html_output="${output%.*}.html"
  go tool cover "-html=$output" "-o=$html_output"
  echo "HTML coverage report: $html_output"
fi

echo "Coverage profile: $output"
