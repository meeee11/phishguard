#!/usr/bin/env python3
"""Cross-platform GitHub Release packager for PHISHGUARD.

Builds the embedded React frontend once, cross-compiles pure-Go binaries
(CGO_ENABLED=0) for target platforms, and packages each binary alongside
quickstart notes, bilingual READMEs, CHANGELOG, LICENSE, SECURITY, docs/*.md,
skills/, and the offline password-reset script into clean release archives:
  - Windows: .zip
  - Linux:   .tar.gz (with explicit 0755 POSIX mode on the binary)
Plus a verified SHA256SUMS.txt manifest.
"""

from __future__ import annotations

import argparse
import hashlib
import io
import os
import shutil
import struct
import subprocess
import sys
import tarfile
import time
import zipfile
from datetime import datetime, timezone
from pathlib import Path

EXCLUDED_RELEASE_DOCS = {"architecture-v4-upgrade.md"}

DEFAULT_TARGETS = [
    ("windows", "amd64"),
    ("linux", "amd64"),
    ("linux", "arm64"),
]

ROOT_DOC_FILES = [
    "README.md",
    "README_EN.md",
    "CHANGELOG.md",
    "LICENSE",
    "SECURITY.md",
]


def run(cmd: list[str], cwd: Path, env: dict[str, str] | None = None) -> str:
    print(f"+ {' '.join(cmd)}")
    proc = subprocess.run(cmd, cwd=str(cwd), env=env, text=True)
    if proc.returncode != 0:
        raise SystemExit(f"command failed ({proc.returncode}): {' '.join(cmd)}")
    return ""


def git_info(repo_root: Path) -> tuple[str, str]:
    try:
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
        return "", "false"


def make_quickstart(version: str, goos: str) -> bytes:
    bin_name = "phishguard.exe" if goos == "windows" else "./phishguard"
    text = f"""PHISHGUARD {version} — 快速上手 / Quick Start
=====================================================================

⚠️ 授权使用声明 / AUTHORIZED USE ONLY
本工具仅限已获得明确书面授权的企业安全意识培训与内部钓鱼演练使用，
严禁用于任何未授权用途。详见 LICENSE 与 SECURITY.md。

---------------------------------------------------------------------
1. 启动服务 / Start Server
---------------------------------------------------------------------
在当前目录直接运行 / Run from this folder:

    {bin_name}

常用启动参数 / Common flags:
    {bin_name} -addr 0.0.0.0:8080 -data-dir data
    {bin_name} -addr 0.0.0.0:8443 -tls-cert cert.pem -tls-key key.pem
    {bin_name} -version

首次启动会自动初始化 data/ 目录，并在终端横幅打印：
  - 随机管理控制台地址（如 http://127.0.0.1:8080/manage-xxxxxxxx/）
  - 一次性初始管理员用户名与密码（仅显示一次，请立即保存）
Windows 下服务启动后按回车可隐藏终端窗口并在后台继续运行。

---------------------------------------------------------------------
2. 本发布包目录说明 / Package Contents
---------------------------------------------------------------------
  - {bin_name.lstrip('./'):<32} 单文件主程序（已内嵌 Web 控制台与 SQLite）
  - README.md / README_EN.md         完整中英文产品与部署文档
  - CHANGELOG.md                     版本更新记录
  - docs/                            运维手册、调度说明、MCP 参考、备份与 API 契约
  - skills/phishguard-mcp-ops/              配套 AI Agent Skill（MCP 自动化演练）
  - deploy/scripts/change-admin-password.py 离线/在线应急重置管理员密码脚本
  - LICENSE / SECURITY.md                   AGPL-3.0 协议与安全策略

---------------------------------------------------------------------
3. 下一步 / Next Steps
---------------------------------------------------------------------
  - 详细部署、反向代理、HTTPS 与首次演练 8 步流程：请阅读 README.md
  - 备份、恢复与忘记密码处理：请阅读 docs/backup-restore.md
  - 接入 Claude / Cursor / Antigravity MCP：请阅读 docs/mcp.md 与 docs/agent-setup.md
  - 问题反馈与最新版本：https://github.com/meeee11/phishguard/releases
"""
    return text.encode("utf-8")


def collect_bundle_files(repo_root: Path) -> list[tuple[str, Path]]:
    entries: list[tuple[str, Path]] = []
    for name in ROOT_DOC_FILES:
        p = repo_root / name
        if p.is_file():
            entries.append((name, p))

    docs_dir = repo_root / "docs"
    if docs_dir.is_dir():
        for p in sorted(docs_dir.rglob("*.md")):
            if p.name in EXCLUDED_RELEASE_DOCS:
                continue
            rel = p.relative_to(repo_root).as_posix()
            entries.append((rel, p))
        shots_dir = docs_dir / "screenshots"
        if shots_dir.is_dir():
            for p in sorted(shots_dir.glob("*.png")):
                rel = p.relative_to(repo_root).as_posix()
                entries.append((rel, p))

    skills_dir = repo_root / "skills"
    if skills_dir.is_dir():
        for p in sorted(skills_dir.rglob("*")):
            if p.is_file():
                rel = p.relative_to(repo_root).as_posix()
                entries.append((rel, p))

    pwd_script = repo_root / "deploy" / "scripts" / "change-admin-password.py"
    if pwd_script.is_file():
        entries.append(("deploy/scripts/change-admin-password.py", pwd_script))

    return entries


def patch_pe_timestamp(bin_path: Path) -> None:
    """Stamp Windows PE TimeDateStamp so Go's zeroed timestamp does not render as 1601-01-01."""
    data = bytearray(bin_path.read_bytes())
    if len(data) < 0x40:
        return
    pe_off = struct.unpack_from("<i", data, 0x3C)[0]
    if pe_off > 0 and pe_off + 12 <= len(data) and data[pe_off : pe_off + 4] == b"PE\x00\x00":
        struct.pack_into("<I", data, pe_off + 8, int(time.time()))
        bin_path.write_bytes(data)


def package_zip(
    out_path: Path,
    folder_name: str,
    bin_path: Path,
    bin_entry_name: str,
    quickstart_bytes: bytes,
    doc_entries: list[tuple[str, Path]],
) -> None:
    with zipfile.ZipFile(out_path, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as zf:
        zf.write(bin_path, f"{folder_name}/{bin_entry_name}")
        zf.writestr(f"{folder_name}/START-HERE.txt", quickstart_bytes)
        for rel, src in doc_entries:
            zf.write(src, f"{folder_name}/{rel}")


def package_targz(
    out_path: Path,
    folder_name: str,
    bin_path: Path,
    bin_entry_name: str,
    quickstart_bytes: bytes,
    doc_entries: list[tuple[str, Path]],
) -> None:
    now = int(time.time())

    def add_bytes(tf: tarfile.TarFile, arcname: str, data: bytes, mode: int) -> None:
        info = tarfile.TarInfo(name=arcname)
        info.size = len(data)
        info.mode = mode
        info.mtime = now
        info.uid = 0
        info.gid = 0
        info.uname = ""
        info.gname = ""
        tf.addfile(info, io.BytesIO(data))

    with tarfile.open(out_path, "w:gz", compresslevel=6) as tf:
        add_bytes(tf, f"{folder_name}/{bin_entry_name}", bin_path.read_bytes(), 0o755)
        add_bytes(tf, f"{folder_name}/START-HERE.txt", quickstart_bytes, 0o644)
        for rel, src in doc_entries:
            mode = 0o755 if rel.endswith(".py") or rel.endswith(".sh") else 0o644
            add_bytes(tf, f"{folder_name}/{rel}", src.read_bytes(), mode)


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def main() -> None:
    parser = argparse.ArgumentParser(description="Build and package PHISHGUARD release archives.")
    parser.add_argument("--out-dir", default="dist/release", help="Output directory relative to repo root")
    parser.add_argument("--skip-frontend", action="store_true", help="Skip npm run build:embed")
    parser.add_argument("--update-pubkey", default="", help="Base64 Ed25519 update verification key or file path (falls back to PHISHGUARD_UPDATE_PUBKEY)")
    parser.add_argument("--update-privkey", default="", help="Ed25519 signing key path/value for generating .pgupdate packages (falls back to PHISHGUARD_UPDATE_PRIVKEY)")
    parser.add_argument("--package-update", action="store_true", help="Also emit signed .pgupdate archives alongside release archives")
    parser.add_argument("--release-notes", default="", help="Optional release notes embedded into .pgupdate manifest")
    args = parser.parse_args()

    repo_root = Path(__file__).resolve().parents[2]
    version_raw = (repo_root / "VERSION").read_text(encoding="utf-8").strip().lstrip("vV")
    app_version = f"v{version_raw}"
    commit, dirty = git_info(repo_root)
    build_time = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")

    out_dir = repo_root / args.out_dir
    if out_dir.exists():
        shutil.rmtree(out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    bin_tmp_dir = out_dir / "_bins"
    bin_tmp_dir.mkdir(parents=True, exist_ok=True)

    if not args.skip_frontend:
        npm_bin = "npm.cmd" if os.name == "nt" else "npm"
        run([npm_bin, "run", "build:embed"], cwd=repo_root / "frontend")

    ldflags_parts = [
        "-s",
        "-w",
        f"-X phishguard/internal/version.Version={app_version}",
        f"-X phishguard/internal/version.BuildTime={build_time}",
    ]
    if commit:
        ldflags_parts.append(f"-X phishguard/internal/version.Commit={commit}")
    ldflags_parts.append(f"-X phishguard/internal/version.Dirty={dirty}")
    update_pubkey = (args.update_pubkey or os.environ.get("PHISHGUARD_UPDATE_PUBKEY", "")).strip()
    if update_pubkey:
        pk_path = Path(update_pubkey)
        if pk_path.is_file():
            update_pubkey = pk_path.read_text(encoding="utf-8").strip()
        ldflags_parts.append(f"-X phishguard/internal/updater.PublicKeyBase64={update_pubkey}")
    ldflags = " ".join(ldflags_parts)

    update_privkey = (args.update_privkey or os.environ.get("PHISHGUARD_UPDATE_PRIVKEY", "")).strip()
    want_pgupdate = args.package_update or bool(update_privkey)
    if want_pgupdate and not update_privkey:
        raise SystemExit("--package-update requested but neither --update-privkey nor PHISHGUARD_UPDATE_PRIVKEY is set")

    doc_entries = collect_bundle_files(repo_root)
    archives: list[Path] = []

    for goos, goarch in DEFAULT_TARGETS:
        ext = ".exe" if goos == "windows" else ""
        bin_name = f"phishguard{ext}"
        bin_out = bin_tmp_dir / f"phishguard-{goos}-{goarch}{ext}"

        env = os.environ.copy()
        env["CGO_ENABLED"] = "0"
        env["GOOS"] = goos
        env["GOARCH"] = goarch
        env["GOCACHE"] = str(repo_root / ".gocache")

        run(
            ["go", "build", "-trimpath", "-ldflags", ldflags, "-o", str(bin_out), "./cmd/phishguard"],
            cwd=repo_root / "backend",
            env=env,
        )
        if goos == "windows":
            patch_pe_timestamp(bin_out)

        folder = f"phishguard-{app_version}-{goos}-{goarch}"
        quickstart = make_quickstart(app_version, goos)
        if goos == "windows":
            archive_path = out_dir / f"{folder}.zip"
            package_zip(archive_path, folder, bin_out, bin_name, quickstart, doc_entries)
        else:
            archive_path = out_dir / f"{folder}.tar.gz"
            package_targz(archive_path, folder, bin_out, bin_name, quickstart, doc_entries)
        archives.append(archive_path)
        size_mb = archive_path.stat().st_size / (1024 * 1024)
        print(f"packaged: {archive_path.name} ({size_mb:.2f} MiB)")

        if want_pgupdate:
            pgupdate_path = out_dir / f"{folder}.pgupdate"
            pack_env = os.environ.copy()
            pack_env.pop("GOOS", None)
            pack_env.pop("GOARCH", None)
            pack_env["GOCACHE"] = str(repo_root / ".gocache")
            pack_cmd = [
                "go", "run", "./cmd/packupdate",
                "-binary", str(bin_out),
                "-version", app_version,
                "-os", goos,
                "-arch", goarch,
                "-priv-key", update_privkey,
                "-out", str(pgupdate_path),
            ]
            if commit:
                pack_cmd.extend(["-commit", commit])
            if args.release_notes.strip():
                pack_cmd.extend(["-notes", args.release_notes.strip()])
            run(pack_cmd, cwd=repo_root / "backend", env=pack_env)
            archives.append(pgupdate_path)
            print(f"packaged: {pgupdate_path.name} ({pgupdate_path.stat().st_size / (1024 * 1024):.2f} MiB)")

    shutil.rmtree(bin_tmp_dir)

    sums_path = out_dir / "SHA256SUMS.txt"
    lines = [f"{sha256_file(p)}  {p.name}" for p in archives]
    sums_path.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"wrote: {sums_path.name}")


if __name__ == "__main__":
    main()
