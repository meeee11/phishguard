#!/usr/bin/env bash

version_lt() {
  local lhs="$1"
  local rhs="$2"
  local lhs_major lhs_minor lhs_patch rhs_major rhs_minor rhs_patch

  IFS=. read -r lhs_major lhs_minor lhs_patch _ <<<"$lhs"
  IFS=. read -r rhs_major rhs_minor rhs_patch _ <<<"$rhs"

  lhs_major="${lhs_major:-0}"
  lhs_minor="${lhs_minor:-0}"
  lhs_patch="${lhs_patch:-0}"
  rhs_major="${rhs_major:-0}"
  rhs_minor="${rhs_minor:-0}"
  rhs_patch="${rhs_patch:-0}"

  if ((lhs_major != rhs_major)); then
    ((lhs_major < rhs_major))
    return
  fi
  if ((lhs_minor != rhs_minor)); then
    ((lhs_minor < rhs_minor))
    return
  fi
  ((lhs_patch < rhs_patch))
}

require_go_version() {
  local go_mod="$1"
  local required raw installed go_path

  required="$(awk '$1 == "go" { print $2; exit }' "$go_mod")"
  if [[ -z "$required" ]]; then
    echo "cannot determine required Go version from $go_mod" >&2
    exit 1
  fi

  raw="$(go env GOVERSION 2>/dev/null || true)"
  if [[ -z "$raw" ]]; then
    raw="$(go version 2>/dev/null | awk '{ print $3 }' || true)"
  fi
  installed="${raw#go}"
  installed="${installed%% *}"
  go_path="$(command -v go || true)"

  if [[ -z "$installed" ]]; then
    echo "Go $required or newer is required, but go was not found in PATH." >&2
    exit 1
  fi

  if version_lt "$installed" "$required"; then
    echo "Go $required or newer is required." >&2
    echo "Found: $raw at ${go_path:-unknown path}" >&2
    exit 1
  fi
}
