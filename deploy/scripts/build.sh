#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/../.." && pwd)"

output=""
target_os="${GOOS:-}"
target_arch="${GOARCH:-}"
update_pubkey="${PHISHGUARD_UPDATE_PUBKEY:-}"
skip_frontend=0
skip_format=0

source "$script_dir/go-version.sh"
require_go_version "$repo_root/backend/go.mod"

usage() {
  cat <<'EOF'
Usage: deploy/scripts/build.sh [options]

Options:
  -o, --output FILE       Output binary path (server binary).
      --goos OS           Target GOOS. Defaults to GOOS or current Go host OS.
      --goarch ARCH       Target GOARCH. Defaults to GOARCH or current Go host arch.
      --update-pubkey VAL Base64 Ed25519 update public key or file path (or PHISHGUARD_UPDATE_PUBKEY).
      --skip-frontend     Do not rebuild the embedded frontend assets.
      --skip-format       Do not run gofmt before building.
  -h, --help              Show this help.
EOF
}

while (($#)); do
  case "$1" in
    -o|--output)
      output="${2:?missing value for $1}"
      shift 2
      ;;
    --goos)
      target_os="${2:?missing value for $1}"
      shift 2
      ;;
    --goarch)
      target_arch="${2:?missing value for $1}"
      shift 2
      ;;
    --update-pubkey)
      update_pubkey="${2:?missing value for $1}"
      shift 2
      ;;
    --skip-frontend)
      skip_frontend=1
      shift
      ;;
    --skip-format)
      skip_format=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ -z "$target_os" ]]; then
  target_os="$(go env GOOS)"
fi
if [[ -z "$target_arch" ]]; then
  target_arch="$(go env GOARCH)"
fi

export GOCACHE="${GOCACHE:-$repo_root/.gocache}"

if ((skip_format == 0)); then
  "$script_dir/format.sh"
fi

if ((skip_frontend == 0)); then
  (cd "$repo_root/frontend" && npm run build:embed)
fi

mkdir -p "$repo_root/dist"
stamp="$(date +%Y%m%d-%H%M%S)"

if [[ -z "$output" ]]; then
  ext=""
  if [[ "$target_os" == "windows" ]]; then
    ext=".exe"
  fi
  output="$repo_root/dist/phishguard-$target_os-$target_arch-$stamp$ext"
elif [[ "$output" != /* ]]; then
  output="$repo_root/$output"
fi

version_file="$repo_root/VERSION"
if [[ ! -f "$version_file" ]]; then
  echo "error: missing root VERSION file at $version_file" >&2
  exit 1
fi
raw_version="$(tr -d ' \t\r\n' < "$version_file")"
raw_version="${raw_version#v}"
if [[ ! "$raw_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-.+][0-9A-Za-z.-]+)*$ ]]; then
  echo "error: invalid SemVer '$raw_version' in $version_file" >&2
  exit 1
fi
app_version="v$raw_version"

git_commit=""
git_dirty=""
if command -v git >/dev/null 2>&1 && git -C "$repo_root" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  git_commit="$(git -C "$repo_root" rev-parse HEAD 2>/dev/null || true)"
  if [[ -n "$(git -C "$repo_root" status --porcelain 2>/dev/null || true)" ]]; then
    git_dirty="true"
  else
    git_dirty="false"
  fi
fi
build_time="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

echo "Version: $app_version${git_commit:+ (${git_commit:0:7}${git_dirty:+/dirty=$git_dirty})}"
echo "Target: $target_os/$target_arch"

ldflags="-s -w -X phishguard/internal/version.Version=$app_version -X phishguard/internal/version.BuildTime=$build_time"
if [[ -n "$git_commit" ]]; then
  ldflags="$ldflags -X phishguard/internal/version.Commit=$git_commit"
fi
if [[ -n "$git_dirty" ]]; then
  ldflags="$ldflags -X phishguard/internal/version.Dirty=$git_dirty"
fi
if [[ -n "$update_pubkey" ]]; then
  if [[ -f "$update_pubkey" ]]; then
    update_pubkey="$(tr -d ' \t\r\n' < "$update_pubkey")"
  fi
  ldflags="$ldflags -X phishguard/internal/updater.PublicKeyBase64=$update_pubkey"
fi

(
  cd "$repo_root/backend"
  # -trimpath keeps the builder's absolute paths (and its OS username) out of
  # the shipped binary: without it the artifact carries ~1100 absolute paths
  # such as C:/Users/<user>/go/pkg/mod/... and the toolchain install dir, which
  # both leaks the build machine and makes builds non-reproducible.
  CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" \
    go build -trimpath -ldflags="$ldflags" \
    -o "$output" ./cmd/phishguard/
)

if [[ "$target_os" == "windows" ]]; then
  if command -v node >/dev/null 2>&1; then
    node - "$output" <<'NODE'
const fs = require('fs');
const file = process.argv[2];
const buf = fs.readFileSync(file);
if (buf.length >= 0x40) {
  const peOff = buf.readInt32LE(0x3c);
  if (peOff > 0 && peOff + 12 <= buf.length && buf.slice(peOff, peOff + 4).toString('binary') === 'PE\0\0') {
    buf.writeUInt32LE(Math.floor(Date.now() / 1000), peOff + 8);
    fs.writeFileSync(file, buf);
  }
}
NODE
  else
    echo "warning: node not found; skipped Windows PE timestamp patch" >&2
  fi
fi

echo "Built $output"

# Ship the docs next to the binary: docs/ is the single directory an external
# model is pointed at (README entry + MCP reference + agent setup playbook), so
# the release directory is self-contained — hand it over and a model can
# connect to the instance's MCP endpoint and drive it without reading the repo.
dist_dir="$(dirname "$output")"
rm -rf "$dist_dir/docs"
mkdir -p "$dist_dir/docs/screenshots"
cp "$repo_root/README.md" "$dist_dir/README.md"
[ -f "$repo_root/README_EN.md" ] && cp "$repo_root/README_EN.md" "$dist_dir/README_EN.md"
cp "$repo_root/CHANGELOG.md" "$dist_dir/CHANGELOG.md"
[ -f "$repo_root/LICENSE" ] && cp "$repo_root/LICENSE" "$dist_dir/LICENSE"
[ -f "$repo_root/SECURITY.md" ] && cp "$repo_root/SECURITY.md" "$dist_dir/SECURITY.md"
for doc_md in "$repo_root"/docs/*.md; do
  [[ "$(basename "$doc_md")" == "architecture-v4-upgrade.md" ]] && continue
  cp "$doc_md" "$dist_dir/docs/"
done
if compgen -G "$repo_root/docs/screenshots/*.png" > /dev/null; then
  cp "$repo_root"/docs/screenshots/*.png "$dist_dir/docs/screenshots/"
fi
if [[ -d "$repo_root/skills" ]]; then
  rm -rf "$dist_dir/skills"
  cp -R "$repo_root/skills" "$dist_dir/skills"
fi
password_script="deploy/scripts/change-admin-password.py"
mkdir -p "$dist_dir/deploy/scripts"
cp "$repo_root/$password_script" "$dist_dir/$password_script"
echo "docs bundled into $dist_dir (README.md + CHANGELOG.md + docs/ + skills/)"
echo "password reset script bundled into $dist_dir/$password_script"
