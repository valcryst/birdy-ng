#!/usr/bin/env python3
"""Seeds remote access between the lab routers and the central Birdy-ng UI.

Runs on every container start, including on existing volumes, so both modes
have to stay idempotent.
"""
import hashlib
import json
import os
import socket
import sqlite3
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import urlparse

DEFAULT_SEED = "birdy-lab-remote-observer"
TOKEN_NAME = "birdy-lab-central"
TOKEN_SCOPE = "dashboard timeline peers"


def now():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def raw_token(seed, node):
    return hashlib.sha256(f"{seed}:{node}".encode()).hexdigest()


def token_hash(raw):
    return hashlib.sha256(raw.encode()).hexdigest()


def seed_router(db_path, node, seed):
    raw = raw_token(seed, node)
    con = sqlite3.connect(db_path, timeout=10)
    try:
        with con:
            con.execute(
                "DELETE FROM instance_tokens WHERE name = ?", (TOKEN_NAME,)
            )
            con.execute(
                "INSERT INTO instance_tokens "
                "(name, token_hash, scope, expires_at, revoked, created_at, last_used) "
                "VALUES (?, ?, ?, '', 0, ?, '')",
                (TOKEN_NAME, token_hash(raw), TOKEN_SCOPE, now()),
            )
    finally:
        con.close()


def set_identity(db_path, asn, router_id):
    con = sqlite3.connect(db_path, timeout=10)
    try:
        with con:
            con.execute(
                "UPDATE settings SET local_asn = ?, router_id = ? WHERE id = 1",
                (int(asn), router_id),
            )
    finally:
        con.close()


def drop_removed(con, entries, seed):
    current = {entry["base_url"] for entry in entries}
    for row_id, base_url, token in con.execute(
        "SELECT id, base_url, token FROM instances"
    ).fetchall():
        host = urlparse(base_url).hostname or ""
        # Only the lab derives tokens this way, instances added by hand stay.
        if base_url not in current and token == raw_token(seed, host):
            con.execute("DELETE FROM instances WHERE id = ?", (row_id,))


def seed_central(db_path, instances_file, seed):
    entries = json.loads(Path(instances_file).read_text())
    con = sqlite3.connect(db_path, timeout=10)
    con.execute("PRAGMA foreign_keys = ON")
    try:
        with con:
            drop_removed(con, entries, seed)
            for entry in entries:
                node = entry["node"]
                token = raw_token(seed, node)
                ts = now()
                row = con.execute(
                    "SELECT id FROM instances WHERE name = ?", (entry["name"],)
                ).fetchone()
                if row is None:
                    con.execute(
                        "INSERT INTO instances "
                        "(name, base_url, token, group_name, tags, created_at, updated_at) "
                        "VALUES (?, ?, ?, ?, ?, ?, ?)",
                        (
                            entry["name"],
                            entry["base_url"],
                            token,
                            entry.get("group", ""),
                            entry.get("tags", ""),
                            ts,
                            ts,
                        ),
                    )
                else:
                    con.execute(
                        "UPDATE instances SET base_url = ?, token = ?, "
                        "group_name = ?, tags = ?, updated_at = ? WHERE id = ?",
                        (
                            entry["base_url"],
                            token,
                            entry.get("group", ""),
                            entry.get("tags", ""),
                            ts,
                            row[0],
                        ),
                    )
    finally:
        con.close()


def wait_routers(instances_file, timeout):
    entries = json.loads(Path(instances_file).read_text())
    targets = set()
    for entry in entries:
        parsed = urlparse(entry["base_url"])
        if parsed.hostname:
            targets.add((parsed.hostname, parsed.port or 80))
    deadline = time.monotonic() + timeout
    pending = set(targets)
    while pending and time.monotonic() < deadline:
        for host, port in list(pending):
            try:
                with socket.create_connection((host, port), timeout=0.5):
                    pending.remove((host, port))
            except OSError:
                pass
        if pending:
            time.sleep(0.5)
    if pending:
        names = ", ".join(sorted(host for host, _ in pending))
        print(
            f"WARN: routers not reachable after {timeout}s: {names}",
            file=sys.stderr,
        )


def main():
    if len(sys.argv) < 2:
        print("usage: bootstrap.py router <node> <db> | identity <db> <asn> <router-id> | central <db> <instances.json> | wait <instances.json> [timeout]", file=sys.stderr)
        return 2
    seed = os.environ.get("LAB_TOKEN_SEED", DEFAULT_SEED)
    mode = sys.argv[1]
    if mode == "router":
        seed_router(sys.argv[3], sys.argv[2], seed)
        return 0
    if mode == "identity":
        set_identity(*sys.argv[2:5])
        return 0
    if mode == "central":
        seed_central(sys.argv[2], sys.argv[3], seed)
        return 0
    if mode == "wait":
        timeout = float(sys.argv[3]) if len(sys.argv) > 3 else 20.0
        wait_routers(sys.argv[2], timeout)
        return 0
    print(f"unknown mode: {mode}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
