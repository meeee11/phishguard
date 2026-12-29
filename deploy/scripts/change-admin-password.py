#!/usr/bin/env python3
"""Reset the single administrator password directly in SQLite.

Offline by default; --online explicitly permits use while phishguard is running.
Python 3 standard library only; no web/API endpoint is involved and the
plaintext password is never accepted as an argument.
"""

import argparse
import base64
import getpass
import hashlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
import sys
import time
from datetime import datetime, timezone

PASSWORD_ITERATIONS = 210_000
PASSWORD_SALT_BYTES = 16
PASSWORD_KEY_BYTES = 32
MIN_PASSWORD_CHARS = 12
MAX_PASSWORD_CHARS = 1_024


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Password reset for the single phishguard administrator, offline by default."
    )
    location = parser.add_mutually_exclusive_group()
    location.add_argument(
        "--data-dir",
        help="phishguard data directory (default: data)",
    )
    location.add_argument(
        "--db-path",
        help="direct path to phishguard.db; overrides the default data directory",
    )
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument(
        "--confirm-stopped",
        action="store_true",
        help="confirm that the phishguard service/container is stopped",
    )
    mode.add_argument(
        "--online",
        action="store_true",
        help="allow use while running; cached sessions and in-flight logins can race the change briefly",
    )
    parser.add_argument(
        "--password-stdin",
        action="store_true",
        help="read one password line from stdin instead of an interactive hidden prompt",
    )
    args = parser.parse_args()
    args.db = Path(args.db_path) if args.db_path else Path(args.data_dir or "data") / "phishguard.db"
    if not args.db.is_file():
        parser.error(f"database not found: {args.db}")
    return args


def read_password(read_stdin: bool) -> str:
    if read_stdin:
        password = sys.stdin.readline().rstrip("\r\n")
        if not password:
            raise ValueError("stdin did not provide a password")
    else:
        if not sys.stdin.isatty():
            raise ValueError("interactive input requires a terminal; use --password-stdin for automation")
        password = getpass.getpass(f"New administrator password (minimum {MIN_PASSWORD_CHARS} characters): ")
        confirmation = getpass.getpass("Repeat the new password: ")
        if password != confirmation:
            raise ValueError("the two passwords do not match")
    if len(password) < MIN_PASSWORD_CHARS:
        raise ValueError(f"password must contain at least {MIN_PASSWORD_CHARS} characters")
    if len(password) > MAX_PASSWORD_CHARS:
        raise ValueError(f"password must contain at most {MAX_PASSWORD_CHARS} characters")
    return password


def encode_password(password: str) -> str:
    salt = secrets.token_bytes(PASSWORD_SALT_BYTES)
    key = hashlib.pbkdf2_hmac(
        "sha256",
        password.encode("utf-8"),
        salt,
        PASSWORD_ITERATIONS,
        dklen=PASSWORD_KEY_BYTES,
    )
    encode = lambda value: base64.b64encode(value).rstrip(b"=").decode("ascii")
    return f"pbkdf2-sha256${PASSWORD_ITERATIONS}${encode(salt)}${encode(key)}"


def backup_path_for(db: Path) -> Path:
    stamp = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    base = db.with_name(f"{db.name}.password-backup-{stamp}")
    candidate = base
    suffix = 1
    while candidate.exists():
        candidate = base.with_name(f"{base.name}-{suffix}")
        suffix += 1
    return candidate


def create_backup(connection: sqlite3.Connection, destination: Path) -> None:
    target = sqlite3.connect(destination)
    try:
        connection.backup(target)
    finally:
        target.close()
    os.chmod(destination, 0o600)


def change_password(db: Path, password: str, online: bool = False) -> tuple[str, Path, int]:
    connection = sqlite3.connect(db, timeout=5)
    connection.execute("PRAGMA busy_timeout = 5000")
    connection.execute("PRAGMA foreign_keys = ON")
    try:
        user_count = connection.execute("SELECT COUNT(*) FROM users").fetchone()[0]
        if user_count != 1:
            raise ValueError(f"expected exactly one administrator, found {user_count}; no changes made")
        user = connection.execute(
            "SELECT id, username FROM users ORDER BY created_at LIMIT 1"
        ).fetchone()
        if user is None:
            raise ValueError("administrator not found; no changes made")
        user_id, username = user

        backup = backup_path_for(db)
        create_backup(connection, backup)
        password_hash = encode_password(password)
        now_ms = int(time.time() * 1000)

        user_cols = {row[1].lower() for row in connection.execute("PRAGMA table_info(users)").fetchall()}
        audit_cols = {row[1].lower() for row in connection.execute("PRAGMA table_info(audit_logs)").fetchall()}

        connection.execute("BEGIN IMMEDIATE")
        if "must_change_credentials" in user_cols:
            updated = connection.execute(
                "UPDATE users SET password_hash = ?, must_change_credentials = 0, updated_at = ? WHERE id = ?",
                (password_hash, now_ms, user_id),
            )
        else:
            updated = connection.execute(
                "UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?",
                (password_hash, now_ms, user_id),
            )
        if updated.rowcount != 1:
            raise RuntimeError("administrator update did not affect exactly one row")
        revoked = connection.execute(
            "UPDATE user_sessions SET status = 'revoked', revoked_at = ? WHERE user_id = ? AND status = 'active'",
            (now_ms, user_id),
        ).rowcount
        source = "server_online_script" if online else "server_offline_script"
        action = "auth_password_changed_online" if online else "auth_password_changed_offline"
        metadata = json.dumps({"source": source}, separators=(",", ":"))
        if "actor_username" in audit_cols:
            connection.execute(
                "INSERT INTO audit_logs (id, actor_user_id, actor_username, action, resource_type, resource_id, metadata_json, ip, user_agent, created_at) "
                "VALUES (?, ?, ?, ?, 'user', ?, ?, NULL, 'change-admin-password.py', ?)",
                (secrets.token_hex(16), user_id, username, action, user_id, metadata, now_ms),
            )
        else:
            connection.execute(
                "INSERT INTO audit_logs (id, actor_user_id, action, resource_type, resource_id, metadata_json, ip, user_agent, created_at) "
                "VALUES (?, ?, ?, 'user', ?, ?, NULL, 'change-admin-password.py', ?)",
                (secrets.token_hex(16), user_id, action, user_id, metadata, now_ms),
            )
        stored_hash = connection.execute(
            "SELECT password_hash FROM users WHERE id = ?", (user_id,)
        ).fetchone()[0]
        if stored_hash != password_hash:
            raise RuntimeError("stored password hash verification failed")
        connection.commit()
        return username, backup, revoked
    except Exception:
        if connection.in_transaction:
            connection.rollback()
        raise
    finally:
        connection.close()


def main() -> int:
    args = parse_args()
    try:
        password = read_password(args.password_stdin)
        username, backup, revoked = change_password(args.db, password, online=args.online)
    except (OSError, sqlite3.Error, ValueError, RuntimeError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    print(f"Administrator: {username}")
    print("Password updated successfully.")
    print(f"Active sessions revoked in SQLite: {revoked}")
    print(f"Database backup: {backup}")
    if args.online:
        print("Warning: cached sessions may remain usable for up to 30 seconds; in-flight logins can also race the update.")
        print("Sign in with the new password; stop and restart phishguard if immediate session invalidation is required.")
    else:
        print("Start phishguard again and sign in with the new password.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
