#!/usr/bin/env python3
"""Unified cross-platform PHISHGUARD build & docs-bundling tool.

Shared by deploy/scripts/build.ps1, deploy/scripts/build.sh, and
deploy/scripts/package-release.py so VERSION validation, git metadata,
Go -ldflags assembly, Windows PE TimeDateStamp patching, .pgupdate signing,
and release documentation bundling live in a single place.
"""

from __future__ import annotations

import argparse
import os
import re
import shutil
import struct
import subprocess
import time
from datetime import datetime, timezone
from pathlib import Path

SEMVER_RE = re.compile(r"^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$")

ROOT_DOC_FILES = [
    "README.md",
    "README_EN.md",
    "CHANGELOG.md",
    "LICENSE",
    "SECURITY.md",
]


def run(cmd: list[str], cwd: Path, env: dict[str, str] | None = None) -> None:
    print(f"+ {' '.join(cmd)}")
    proc = subprocess.run(cmd, cwd=str(cwd), env=env, text=True)
    if proc.returncode != 0:
        raise SystemExit(f"command failed ({proc.returncode}): {' '.join(cmd)}")


def go_env(key: str, cwd: Path) -> str:
    return subprocess.check_output(["go", "env", key], cwd=str(cwd), text=True).strip()


def read_app_version(repo_root: Path) -> str:
    version_file = repo_root / "VERSION"
    if not version_file.is_file():
        raise SystemExit(f"error: missing root VERSION file at {version_file}")
    raw = version_file.read_text(encoding="utf-8").strip().lstrip("vV")
    if not SEMVER_RE.match(raw):
        raise SystemExit(f"error: invalid SemVer '{raw}' in {version_file}")
    return f"v{raw}"


def git_info(repo_root: Path) -> tuple[str, str]:
    try:
        inside = subprocess.check_output(
            ["git", "-C", str(repo_root), "rev-parse", "--is-inside-work-tree"],
            text=True,
            stderr=subprocess.DEVNULL,
        ).strip()
        if inside != "true":
            return "", ""
        commit = subprocess.check_output(
            ["git", "-C", str(repo_root), "rev-parse", "HEAD"],
            text=True,
            stderr=subprocess.DEVNULL,
        ).strip()
        dirty = (
            "true"
            if subprocess.check_output(
                ["git", "-C", str(repo_root), "status", "--porcelain"],
                text=True,
                stderr=subprocess.DEVNULL,
            ).strip()
            else "false"
        )
        return commit, dirty
    except Exception:
        return "", ""


def resolve_update_pubkey(raw: str) -> str:
    val = (raw or os.environ.get("PHISHGUARD_UPDATE_PUBKEY", "")).strip()
    if val:
        p = Path(val)
        if p.is_file():
            val = p.read_text(encoding="utf-8").strip()
    return val


def build_ldflags(app_version: str, build_time: str, commit: str, dirty: str, update_pubkey: str) -> str:
    parts = [
        "-s",
        "-w",
        f"-X phishguard/internal/version.Version={app_version}",
        f"-X phishguard/internal/version.BuildTime={build_time}",
    ]
    if commit:
        parts.append(f"-X phishguard/internal/version.Commit={commit}")
    if dirty:
        parts.append(f"-X phishguard/internal/version.Dirty={dirty}")
    if update_pubkey:
        parts.append(f"-X phishguard/internal/updater.PublicKeyBase64={update_pubkey}")
    return " ".join(parts)


def build_frontend(repo_root: Path) -> None:
    npm_bin = "npm.cmd" if os.name == "nt" else "npm"
    run([npm_bin, "run", "build:embed"], cwd=repo_root / "frontend")


def patch_pe_timestamp(bin_path: Path) -> None:
    """Stamp Windows PE TimeDateStamp so Go's zeroed timestamp does not render as 1601-01-01."""
    data = bytearray(bin_path.read_bytes())
    if len(data) < 0x40:
        return
    pe_off = struct.unpack_from("<i", data, 0x3C)[0]
    if pe_off > 0 and pe_off + 12 <= len(data) and data[pe_off : pe_off + 4] == b"PE\x00\x00":
        struct.pack_into("<I", data, pe_off + 8, int(time.time()))
        bin_path.write_bytes(data)


def build_binary(repo_root: Path, goos: str, goarch: str, ldflags: str, output: Path) -> None:
    env = os.environ.copy()
    env["CGO_ENABLED"] = "0"
    env["GOOS"] = goos
    env["GOARCH"] = goarch
    env.setdefault("GOCACHE", str(repo_root / ".gocache"))
    output.parent.mkdir(parents=True, exist_ok=True)
    run(
        ["go", "build", "-trimpath", "-ldflags", ldflags, "-o", str(output), "./cmd/phishguard"],
        cwd=repo_root / "backend",
        env=env,
    )
    if goos == "windows":
        patch_pe_timestamp(output)


def pack_update(
    repo_root: Path,
    bin_path: Path,
    app_version: str,
    goos: str,
    goarch: str,
    priv_key: str,
    out_path: Path,
    commit: str = "",
    notes: str = "",
) -> None:
    env = os.environ.copy()
    env.pop("GOOS", None)
    env.pop("GOARCH", None)
    env.setdefault("GOCACHE", str(repo_root / ".gocache"))
    cmd = [
        "go", "run", "./cmd/packupdate",
        "-binary", str(bin_path),
        "-version", app_version,
        "-os", goos,
        "-arch", goarch,
        "-priv-key", priv_key,
        "-out", str(out_path),
    ]
    if commit:
        cmd.extend(["-commit", commit])
    if notes.strip():
        cmd.extend(["-notes", notes.strip()])
    run(cmd, cwd=repo_root / "backend", env=env)


def collect_bundle_files(repo_root: Path) -> list[tuple[str, Path]]:
    entries: list[tuple[str, Path]] = []
    for name in ROOT_DOC_FILES:
        p = repo_root / name
        if p.is_file():
            entries.append((name, p))

    docs_dir = repo_root / "docs"
    if docs_dir.is_dir():
        for p in sorted(docs_dir.rglob("*.md")):
            entries.append((p.relative_to(repo_root).as_posix(), p))
        shots_dir = docs_dir / "screenshots"
        if shots_dir.is_dir():
            for p in sorted(shots_dir.glob("*.png")):
                entries.append((p.relative_to(repo_root).as_posix(), p))

    skills_dir = repo_root / "skills"
    if skills_dir.is_dir():
        for p in sorted(skills_dir.rglob("*")):
            if p.is_file():
                entries.append((p.relative_to(repo_root).as_posix(), p))

    pwd_script = repo_root / "deploy" / "scripts" / "change-admin-password.py"
    if pwd_script.is_file():
        entries.append(("deploy/scripts/change-admin-password.py", pwd_script))

    return entries


def copy_bundle_to_dir(repo_root: Path, dest_dir: Path) -> None:
    for sub in ("docs", "skills"):
        target = dest_dir / sub
        if target.exists():
            shutil.rmtree(target)
    for rel, src in collect_bundle_files(repo_root):
        dst = dest_dir / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(src, dst)


def main() -> None:
    parser = argparse.ArgumentParser(description="Build PHISHGUARD single-file binary and bundle docs.")
    parser.add_argument("-o", "--output", default="", help="Output binary path")
    parser.add_argument("--goos", default="", help="Target GOOS")
    parser.add_argument("--goarch", default="", help="Target GOARCH")
    parser.add_argument("--update-pubkey", default="", help="Base64 Ed25519 update public key or file path")
    parser.add_argument("--update-privkey", default="", help="Ed25519 signing key path/value for .pgupdate")
    parser.add_argument("--release-notes", default="", help="Optional release notes for .pgupdate manifest")
    parser.add_argument("--package-update", action="store_true", help="Also emit signed .pgupdate archive")
    parser.add_argument("--skip-frontend", action="store_true", help="Skip rebuilding embedded frontend assets")
    parser.add_argument("--skip-format", action="store_true", help="Skip running gofmt before building")
    args = parser.parse_args()

    repo_root = Path(__file__).resolve().parents[2]
    backend_dir = repo_root / "backend"
    goos = args.goos.strip() or os.environ.get("GOOS", "").strip() or go_env("GOOS", backend_dir)
    goarch = args.goarch.strip() or os.environ.get("GOARCH", "").strip() or go_env("GOARCH", backend_dir)

    if not args.skip_format:
        run(["gofmt", "-s", "-w", "."], cwd=backend_dir)

    if not args.skip_frontend:
        build_frontend(repo_root)

    if args.output.strip():
        out_path = Path(args.output.strip())
        if not out_path.is_absolute():
            out_path = repo_root / out_path
    else:
        stamp = datetime.now().strftime("%Y%m%d-%H%M%S")
        ext = ".exe" if goos == "windows" else ""
        out_path = repo_root / "dist" / f"phishguard-{goos}-{goarch}-{stamp}{ext}"

    app_version = read_app_version(repo_root)
    commit, dirty = git_info(repo_root)
    build_time = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    commit_hint = f" ({commit[:7]})" if len(commit) >= 7 else ""
    print(f"Version: {app_version}{commit_hint}")
    print(f"Target: {goos}/{goarch}")

    ldflags = build_ldflags(app_version, build_time, commit, dirty, resolve_update_pubkey(args.update_pubkey))
    build_binary(repo_root, goos, goarch, ldflags, out_path)
    print(f"Built {out_path}")

    priv_arg = (args.update_privkey or os.environ.get("PHISHGUARD_UPDATE_PRIVKEY", "")).strip()
    if args.package_update or priv_arg:
        if not priv_arg:
            raise SystemExit("PackageUpdate requested but neither --update-privkey nor PHISHGUARD_UPDATE_PRIVKEY is set")
        pkg_out = out_path.parent / f"phishguard-{app_version}-{goos}-{goarch}.pgupdate"
        pack_update(repo_root, out_path, app_version, goos, goarch, priv_arg, pkg_out, commit=commit, notes=args.release_notes)

    copy_bundle_to_dir(repo_root, out_path.parent)
    print(f"docs bundled into {out_path.parent} (README.md + CHANGELOG.md + docs/ + skills/)")

    server_name = out_path.name
    print("\n部署说明（产物在 dist 目录）：\n")
    if goos == "windows":
        print("  控制台（内嵌前端，单文件部署）:")
        print(f"    mkdir deploy-dir; copy dist\\{server_name} deploy-dir\\phishguard.exe; cd deploy-dir")
        print("    .\\phishguard.exe -addr 127.0.0.1:8080")
        print("    首次运行会在 .\\data\\ 自动创建配置、密钥和数据库。\n")
    else:
        print("  控制台（内嵌前端，单文件部署）:")
        print(f"    mkdir -p deploy-dir && cp dist/{server_name} deploy-dir/phishguard && cd deploy-dir")
        print("    ./phishguard -addr 127.0.0.1:8080")
        print("    首次运行会在 ./data/ 自动创建配置、密钥和数据库。\n")


if __name__ == "__main__":
    main()
