#!/usr/bin/env python3
"""Moves the cloud sync of the old server (nas-agent-py) to the Cloudflare one.

It reads the old server's data folder, as exported (STORAGE_ROOT: the
database subscriptions.db and a folder per user), and sends it to the
admin import routes of the new server:

1. the accounts: users with their id and password hash, the refresh tokens
   that still hold, the cards, the subscriptions (POST /admin/import/accounts);
2. per user, the blobs, then the current snapshot with the version, time and
   checksum of the old manifest (PUT /admin/import/users/<id>/...).

A device that synced with the old server then finds the same version on the
new one and has nothing to do. Old backups are not moved: they stay in the
export. Everything is checked before it is sent (a blob's name is its
checksum, a snapshot's checksum is the manifest's), and every step can be
run again: what is there is not changed, and what this run sent is written to
a state file, so an interrupted run goes on where it stopped.

    # what there is, nothing sent
    python3 tools/migrate_nas_to_cf.py --data ./maccy-agent-data --dry-run

    # the move (the admin key from the environment, not the command line)
    KLIP_ADMIN_KEY=... python3 tools/migrate_nas_to_cf.py --data ./maccy-agent-data --server https://klip.achord.cn

See docs/migrate-sync-to-cf.md for the day of the move.
"""
from __future__ import annotations

import argparse
import datetime
import gzip
import hashlib
import json
import os
import sqlite3
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

BATCH = 200          # rows per accounts request
REQUEST_LIMIT = 100 * 1024 * 1024  # the free plan's largest request body


def safe_segment(value: str) -> str:
    """The folder name of a user on the old server (make_safe_segment)."""
    safe = "".join(ch if ch.isalnum() or ch in "-_" else "_" for ch in (value or "")).strip("_")
    return safe or "unknown"


def iso(value: str | None) -> str | None:
    """A time as the new server writes it (JavaScript's toISOString): the
    database compares expiry times as text."""
    if value is None or str(value).strip() == "":
        return None
    t = datetime.datetime.fromisoformat(str(value).strip().replace("Z", "+00:00"))
    if t.tzinfo is None:
        t = t.replace(tzinfo=datetime.timezone.utc)
    t = t.astimezone(datetime.timezone.utc)
    return t.strftime("%Y-%m-%dT%H:%M:%S.") + f"{t.microsecond // 1000:03d}Z"


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def read_accounts(db: Path) -> dict:
    conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    conn.row_factory = sqlite3.Row
    now = datetime.datetime.now(datetime.timezone.utc)

    def rows(sql: str) -> list[dict]:
        return [dict(r) for r in conn.execute(sql)]

    users = rows("SELECT id, email, password_hash, tier, created_at, updated_at FROM users")
    tokens = []
    for r in rows("SELECT token_hash, user_id, expires_at, created_at, revoked_at FROM refresh_tokens WHERE revoked_at IS NULL"):
        # Expired ones are of no use to anybody.
        if datetime.datetime.fromisoformat(r["expires_at"].replace("Z", "+00:00")) > now:
            tokens.append(r)
    cards = rows("SELECT code, duration_days, created_at, used_at, used_by FROM cards")
    subs = rows("SELECT user_id, expires_at, created_at, updated_at FROM subscriptions")
    conn.close()
    for r in users:
        r["created_at"], r["updated_at"] = iso(r["created_at"]), iso(r["updated_at"])
    for r in tokens:
        r["token_hash"] = r["token_hash"].lower()
        r["expires_at"], r["created_at"], r["revoked_at"] = iso(r["expires_at"]), iso(r["created_at"]), None
    for r in cards:
        r["created_at"], r["used_at"] = iso(r["created_at"]), iso(r["used_at"])
    for r in subs:
        r["expires_at"], r["created_at"], r["updated_at"] = iso(r["expires_at"]), iso(r["created_at"]), iso(r["updated_at"])
    return {"users": users, "refreshTokens": tokens, "cards": cards, "subscriptions": subs}


class Problem(Exception):
    pass


def user_files(data: Path, user_id: str) -> tuple[list[tuple[str, Path]], dict | None, Path | None]:
    """The blobs of a user (checksum, file), its manifest's latest entry and
    its snapshot. A blob whose name is not its checksum is a Problem."""
    root = data / safe_segment(user_id)
    blobs = []
    if (root / "blobs").is_dir():
        for p in sorted((root / "blobs").rglob("*.blob")):
            sha = p.stem.lower()
            if len(sha) != 64 or any(c not in "0123456789abcdef" for c in sha):
                raise Problem(f"{p}: not a blob name")
            blobs.append((sha, p))
    latest, snap = None, None
    if (root / "manifest.json").is_file() and (root / "snapshot.sqlite").is_file():
        latest = json.loads((root / "manifest.json").read_text(encoding="utf-8")).get("latest") or {}
        snap = root / "snapshot.sqlite"
    return blobs, latest, snap


class Server:
    def __init__(self, url: str, key: str):
        self.url, self.key = url.rstrip("/"), key

    def call(self, method: str, path: str, body: bytes, headers: dict[str, str] | None = None) -> dict:
        h = {"Authorization": "Bearer " + self.key, **(headers or {})}
        for attempt in range(6):
            req = urllib.request.Request(self.url + path, data=body, method=method, headers=h)
            try:
                with urllib.request.urlopen(req, timeout=300) as resp:
                    return json.loads(resp.read() or b"{}")
            except urllib.error.HTTPError as e:
                text = e.read().decode("utf-8", "replace")
                if e.code in (429, 500, 502, 503, 504) and attempt < 5:
                    time.sleep(2 ** attempt)
                    continue
                raise Problem(f"{method} {path}: {e.code} {text}") from None
            except (urllib.error.URLError, TimeoutError) as e:
                if attempt < 5:
                    time.sleep(2 ** attempt)
                    continue
                raise Problem(f"{method} {path}: {e}") from None
        raise Problem(f"{method} {path}: gave up")


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--data", required=True, help="the old server's data folder (subscriptions.db and the users' folders)")
    ap.add_argument("--server", default="", help="the new server, e.g. https://klip.achord.cn")
    ap.add_argument("--dry-run", action="store_true", help="read and check everything, send nothing")
    ap.add_argument("--state", default="", help="progress file (default: migrate-state.json next to the data folder)")
    ap.add_argument("--user", default="", help="only this user id (after the accounts)")
    a = ap.parse_args()

    data = Path(a.data).resolve()
    db = data / "subscriptions.db"
    if not db.is_file():
        raise SystemExit(f"{db} not found: --data is the folder that holds subscriptions.db")
    accounts = read_accounts(db)
    users = [u for u in accounts["users"] if not a.user or u["id"] == a.user]

    # Look at everything first: what would be sent, and whether it is whole.
    plan, problems = [], []
    total_blobs = total_bytes = 0
    for u in users:
        try:
            blobs, latest, snap = user_files(data, u["id"])
        except Problem as e:
            problems.append(str(e))
            continue
        if snap is not None:
            version = str(latest.get("version", "")).strip()
            want = str((latest.get("snapshot") or {}).get("sha256", "")).strip().lower()
            if not version.isdigit() or not latest.get("updatedAt") or len(want) != 64:
                problems.append(f"{u['email']}: the manifest has no version, time or checksum: {latest}")
                continue
            got = sha256_file(snap)
            if got != want:
                problems.append(f"{u['email']}: snapshot.sqlite is {got}, the manifest says {want}")
                continue
            if snap.stat().st_size > REQUEST_LIMIT:
                # Sent gzipped: only what arrives counts against the limit.
                if len(gzip.compress(snap.read_bytes(), 6)) > REQUEST_LIMIT:
                    problems.append(f"{u['email']}: the snapshot is over 100 MB even gzipped")
                    continue
        total_blobs += len(blobs)
        total_bytes += sum(p.stat().st_size for _, p in blobs) + (snap.stat().st_size if snap else 0)
        plan.append((u, blobs, latest, snap))

    print(f"users {len(accounts['users'])}, refresh tokens still valid {len(accounts['refreshTokens'])}, "
          f"cards {len(accounts['cards'])}, subscriptions {len(accounts['subscriptions'])}")
    print(f"to move: {len(plan)} users, {sum(1 for p in plan if p[3])} snapshots, {total_blobs} blobs, "
          f"{total_bytes / 1024 / 1024:.1f} MB (old backups stay behind)")
    print(f"requests: about {2 * (total_blobs + len(plan)) + 10} of the 100,000 a day of the free plan")
    for p in problems:
        print("PROBLEM:", p)
    if a.dry_run:
        return 1 if problems else 0
    if problems:
        print("not sent: fix the problems above first (or move those users with --user later)")
        return 1
    key = os.environ.get("KLIP_ADMIN_KEY", "")
    if not a.server or not key:
        raise SystemExit("--server and KLIP_ADMIN_KEY (the ADMIN_KEY of the new server) are needed to send")
    srv = Server(a.server, key)

    state_path = Path(a.state) if a.state else data.parent / "migrate-state.json"
    state = json.loads(state_path.read_text()) if state_path.exists() else {"blobs": {}, "snapshots": {}}

    def save() -> None:
        tmp = state_path.with_suffix(".tmp")
        tmp.write_text(json.dumps(state))
        os.replace(tmp, state_path)

    # 1. Accounts (a second run changes nothing: INSERT OR IGNORE).
    if not a.user:
        totals: dict[str, dict[str, int]] = {}
        for name in ("users", "refreshTokens", "cards", "subscriptions"):
            rows = accounts[name]
            for i in range(0, len(rows), BATCH):
                r = srv.call("POST", "/admin/import/accounts", json.dumps({name: rows[i:i + BATCH]}).encode(),
                             {"Content-Type": "application/json"})
                t = totals.setdefault(name, {"inserted": 0, "skipped": 0, "invalid": 0})
                for k in t:
                    t[k] += r[name][k]
            print(f"{name}: {totals.get(name, {'inserted': 0, 'skipped': 0, 'invalid': 0})}")
        if any(t["invalid"] for t in totals.values()):
            print("PROBLEM: some rows were refused as invalid (see above)")
            return 1

    # 2. Per user: the blobs, then the snapshot.
    failed = 0
    for n, (u, blobs, latest, snap) in enumerate(plan, 1):
        who = "/admin/import/users/" + urllib.parse.quote(u["id"], safe="")
        done = set(state["blobs"].get(u["id"], []))
        try:
            for sha, p in blobs:
                if sha in done:
                    continue
                body = p.read_bytes()
                if hashlib.sha256(body).hexdigest() != sha:
                    raise Problem(f"{p}: the content is not what its name says")
                srv.call("PUT", f"{who}/blobs/{sha}", body, {"Content-Type": "application/octet-stream"})
                done.add(sha)
                state["blobs"][u["id"]] = sorted(done)
                save()
            if snap is not None and state["snapshots"].get(u["id"]) != latest["version"]:
                body = gzip.compress(snap.read_bytes(), 6)
                r = srv.call("PUT", f"{who}/snapshot", body, {
                    "Content-Type": "application/octet-stream", "Content-Encoding": "gzip",
                    "x-klip-import-version": str(latest["version"]),
                    "x-klip-import-updated-at": str(latest["updatedAt"]),
                    "x-klip-import-sha256": str(latest["snapshot"]["sha256"]).lower(),
                    "x-klip-import-device-id": str(latest.get("deviceId") or ""),
                    "x-klip-import-created-from": str(latest.get("createdFromVersion") or ""),
                })
                if r.get("version") != str(latest["version"]) or r.get("sha256", "").lower() != str(latest["snapshot"]["sha256"]).lower():
                    raise Problem(f"the server kept {r}, not version {latest['version']}")
                state["snapshots"][u["id"]] = latest["version"]
                save()
            print(f"[{n}/{len(plan)}] {u['email']}: {len(blobs)} blobs, snapshot {latest['version'] if snap else '(none)'}")
        except Problem as e:
            failed += 1
            print(f"[{n}/{len(plan)}] {u['email']}: FAILED {e}")
    print("done" if not failed else f"{failed} users failed: run again to retry them")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
