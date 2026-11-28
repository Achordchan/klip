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
export. Everything is checked before it is sent (a blob's content is the
checksum of its name, a manifest and its snapshot are both there and agree,
the new server can verify each password hash), and every step can be run
again: what is there is not changed, and what this run sent is written to a
state file of that destination, so an interrupted run goes on where it
stopped.

    # what there is, nothing sent
    python3 tools/migrate_nas_to_cf.py --data ./maccy-agent-data --dry-run

    # the move (the admin key from the environment, not the command line)
    KLIP_ADMIN_KEY=... python3 tools/migrate_nas_to_cf.py --data ./maccy-agent-data --server https://klip.achord.cn

See docs/migrate-sync-to-cf.md for the day of the move.
"""
from __future__ import annotations

import argparse
import base64
import binascii
import datetime
import gzip
import hashlib
import json
import os
import re
import sqlite3
import struct
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

BATCH = 200          # rows per accounts request
# The free plan's largest request body (smaller in the tests).
REQUEST_LIMIT = int(os.environ.get("KLIP_MIGRATE_REQUEST_LIMIT") or 100 * 1024 * 1024)
MAX_ITERATIONS = 100_000  # the most PBKDF2 iterations the new server can verify (server/src/crypto.ts)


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


def hash_problem(stored: str | None) -> str | None:
    """Why the new server could not verify this password hash, or None. The
    same rule as parseHash in server/src/crypto.ts: v2 (0x00, PBKDF2-SHA1,
    1000 times, 49 bytes) or v3 (0x01) with a known prf, at most 100,000
    iterations, a salt of 16 bytes or more."""
    try:
        d = base64.b64decode((stored or "").encode("ascii"), validate=True)
    except (binascii.Error, UnicodeEncodeError, ValueError):
        return "not base64"
    if len(d) == 49 and d[0] == 0x00:
        return None
    if len(d) < 13 or d[0] != 0x01:
        return "not an ASP.NET v2/v3 hash"
    prf, iterations, salt = struct.unpack(">III", d[1:13])
    if prf not in (0, 1, 2):
        return f"unknown prf {prf}"
    if iterations < 1 or iterations > MAX_ITERATIONS:
        return f"{iterations} iterations (the new server verifies at most {MAX_ITERATIONS})"
    if salt < 16 or len(d) < 13 + salt + 16:
        return "a salt or key too short"
    return None


def export_fingerprint(db: Path) -> str:
    """What the account tables of this export hold. A move goes on only from
    the export it started with: the accounts are imported with INSERT OR
    IGNORE, so what the old server changed after a first import (a password,
    a subscription, a card, a revoked token) would never arrive."""
    conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    h = hashlib.sha256()
    for sql in ("SELECT id, email, password_hash, tier, created_at, updated_at FROM users ORDER BY id",
                "SELECT token_hash, user_id, expires_at, created_at, revoked_at FROM refresh_tokens ORDER BY token_hash",
                "SELECT code, duration_days, created_at, used_at, used_by FROM cards ORDER BY code",
                "SELECT user_id, expires_at, created_at, updated_at FROM subscriptions ORDER BY user_id"):
        for row in conn.execute(sql):
            h.update(json.dumps(list(row)).encode())
        h.update(b"\n")
    conn.close()
    return h.hexdigest()


def upload_body(path: Path) -> tuple[bytes, bool]:
    """A file as it is sent: as it is, or gzipped when it is over the limit."""
    body = path.read_bytes()
    if len(body) <= REQUEST_LIMIT:
        return body, False
    return gzip.compress(body, 6), True


def snapshot_body(path: Path) -> tuple[bytes, bool]:
    """A snapshot as it is sent: gzipped, or as it is when gzip does not make
    it fit. A Problem when neither fits in a request."""
    raw = path.read_bytes()
    packed = gzip.compress(raw, 6)
    if len(packed) <= REQUEST_LIMIT:
        return packed, True
    if len(raw) <= REQUEST_LIMIT:
        return raw, False
    raise Problem(f"{path}: over the request limit ({REQUEST_LIMIT:,} bytes) even gzipped")


def referenced_blobs(snapshot: Path) -> set[str]:
    """The blobs a snapshot needs: the images and files kept as a blob
    (blobSha256 set, no bytes in the snapshot). Older snapshots keep every
    image and file inline and have no blobSha256 column."""
    try:
        conn = sqlite3.connect(f"file:{snapshot}?mode=ro&immutable=1", uri=True)
        try:
            out = set()
            for table in ("item_images", "item_files"):
                cols = {r[1] for r in conn.execute(f"PRAGMA table_info({table})")}
                if "blobSha256" not in cols:
                    continue
                inline = "bytes IS NOT NULL" if "bytes" in cols else "0"
                for (sha,) in conn.execute(f"SELECT blobSha256 FROM {table} WHERE blobSha256 IS NOT NULL AND blobSha256 != '' AND NOT ({inline})"):
                    out.add(str(sha).strip().lower())
            return out
        finally:
            conn.close()
    except sqlite3.Error as e:
        raise Problem(f"{snapshot}: not a snapshot that can be read ({e})") from None


ISO_TIME = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$")


def manifest_problem(latest: dict) -> str | None:
    """Why the import route would refuse this manifest entry
    (UserStore.importSnapshot: a version of 1 to 16 digits, a time, a sha256)."""
    version = str(latest.get("version", "")).strip()
    if not re.fullmatch(r"[0-9]{1,16}", version):
        return f"the version {version!r} is not 1 to 16 digits"
    if int(version) > 2**53 - 1:
        # The server orders versions as JavaScript numbers.
        return f"the version {version!r} is over 2^53 - 1"
    updated = str(latest.get("updatedAt") or "").strip()
    try:
        if not ISO_TIME.match(updated):
            raise ValueError
        datetime.datetime.fromisoformat(updated.replace("Z", "+00:00"))
    except ValueError:
        return f"the time {updated!r} is not an ISO 8601 time with a zone"
    meta = latest.get("snapshot")
    sha = str(meta.get("sha256", "") if isinstance(meta, dict) else "").strip().lower()
    if not re.fullmatch(r"[0-9a-f]{64}", sha):
        return f"the checksum {sha!r} is not a sha256"
    return None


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
    its snapshot. Problems: a blob whose content is not the checksum of its
    name, a manifest without its snapshot or a snapshot without its manifest
    (an export that is not whole: the old server writes both or neither, and
    moving such a user without a snapshot would let a stale device seed the
    new cloud), a manifest that cannot be read."""
    root = data / safe_segment(user_id)
    blobs = []
    if (root / "blobs").is_dir():
        for p in sorted((root / "blobs").rglob("*.blob")):
            sha = p.stem.lower()
            if len(sha) != 64 or any(c not in "0123456789abcdef" for c in sha):
                raise Problem(f"{p}: not a blob name")
            if sha256_file(p) != sha:
                raise Problem(f"{p}: the content is not what its name says")
            if p.stat().st_size > REQUEST_LIMIT and len(upload_body(p)[0]) > REQUEST_LIMIT:
                raise Problem(f"{p}: over the request limit ({REQUEST_LIMIT:,} bytes) even gzipped")
            blobs.append((sha, p))
    manifest, snapshot = root / "manifest.json", root / "snapshot.sqlite"
    if manifest.is_file() != snapshot.is_file():
        have, missing = (manifest, snapshot) if manifest.is_file() else (snapshot, manifest)
        raise Problem(f"{have} is there but {missing.name} is not: the export is not whole")
    if not manifest.is_file():
        return blobs, None, None
    try:
        doc = json.loads(manifest.read_text(encoding="utf-8"))
    except (OSError, UnicodeDecodeError, json.JSONDecodeError) as e:
        raise Problem(f"{manifest}: {e}") from None
    latest = doc.get("latest") if isinstance(doc, dict) else None
    if not isinstance(latest, dict):
        raise Problem(f"{manifest}: no latest entry")
    return blobs, latest, snapshot


class Server:
    def __init__(self, url: str, key: str):
        self.url, self.key = url.rstrip("/"), key

    def call(self, method: str, path: str, body: bytes | None, headers: dict[str, str] | None = None) -> dict:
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
    ap.add_argument("--state", default="", help="progress file (default: migrate-state-<server>.json next to the data folder)")
    ap.add_argument("--user", default="", help="only this user id (after the accounts)")
    ap.add_argument("--allow-missing-blobs", action="store_true",
                    help="move snapshots whose images or files are not in the export (they are missing on the old server too)")
    ap.add_argument("--allow-password-reset", action="store_true",
                    help="move users whose password hash the new server cannot verify; they must reset the password afterwards")
    a = ap.parse_args()

    data = Path(a.data).resolve()
    db = data / "subscriptions.db"
    if not db.is_file():
        raise SystemExit(f"{db} not found: --data is the folder that holds subscriptions.db")
    accounts = read_accounts(db)
    users = [u for u in accounts["users"] if not a.user or u["id"] == a.user]

    # Look at everything first: what would be sent, and whether it is whole.
    plan, problems, resets, missing_blobs = [], [], [], []
    total_blobs = total_bytes = 0
    for u in users:
        why = hash_problem(u.get("password_hash"))
        if why:
            # Moved, the user could not sign in with their password.
            (resets if a.allow_password_reset else problems).append(f"{u['email']}: the password hash has {why}")
        try:
            blobs, latest, snap = user_files(data, u["id"])
        except Problem as e:
            problems.append(str(e))
            continue
        if snap is not None:
            why = manifest_problem(latest)
            if why:
                problems.append(f"{u['email']}: manifest.json: {why}")
                continue
            want = str(latest["snapshot"]["sha256"]).strip().lower()
            got = sha256_file(snap)
            if got != want:
                problems.append(f"{u['email']}: snapshot.sqlite is {got}, the manifest says {want}")
                continue
            try:
                snapshot_body(snap)  # what is sent fits in a request
                absent = sorted(referenced_blobs(snap) - {sha for sha, _ in blobs})
            except Problem as e:
                problems.append(f"{u['email']}: {e}")
                continue
            if absent:
                # Devices that download the snapshot could not open these.
                (missing_blobs if a.allow_missing_blobs else problems).append(
                    f"{u['email']}: the snapshot needs {len(absent)} blobs the export does not have: {', '.join(absent[:3])}"
                    f"{', ...' if len(absent) > 3 else ''}")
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
    if any("the password hash" in p for p in problems):
        print("  (with --allow-password-reset they are moved anyway, and must reset the password on the new server)")
    if any("blobs the export does not have" in p for p in problems):
        print("  (if they are missing on the old server too, --allow-missing-blobs moves those snapshots anyway)")
    for r in resets:
        print("PASSWORD RESET NEEDED:", r)
    for m in missing_blobs:
        print("MISSING BLOBS:", m)
    if a.dry_run:
        return 1 if problems else 0
    if problems:
        print("not sent: fix the problems above first (or move those users with --user later)")
        return 1
    key = os.environ.get("KLIP_ADMIN_KEY", "")
    if not a.server or not key:
        raise SystemExit("--server and KLIP_ADMIN_KEY (the ADMIN_KEY of the new server) are needed to send")
    srv = Server(a.server, key)

    # Progress belongs to one destination: a rehearsal's must not make the
    # real move skip what only the rehearsal server got.
    dest = urllib.parse.urlsplit(srv.url)
    dest_id = f"{dest.scheme}://{dest.netloc.lower()}{dest.path}"
    state_path = Path(a.state) if a.state else data.parent / f"migrate-state-{safe_segment(dest.netloc.lower())}.json"
    export = export_fingerprint(db)
    clear_first = ("clear what was imported from the destination (or use a new one) and delete this progress "
                   "file, then move this export again")
    if state_path.exists():
        state = json.loads(state_path.read_text())
        if state.get("server") != dest_id:
            raise SystemExit(f"{state_path} is the progress of a move to {state.get('server') or 'an unknown server'}, "
                             f"not {dest_id}: use another --state (or delete it if that server was reset)")
        if state.get("export") != export:
            # The old server took writes after this move began (a rollback):
            # what is on the destination would stay as the earlier export had it.
            raise SystemExit(f"{state_path} is the progress of another export: the accounts on {dest_id} are those "
                             f"of the earlier one and would not be updated. {clear_first}")
    else:
        # Without progress, the destination must not hold these users yet:
        # they would be of an earlier export, kept as they were.
        theirs = srv.call("GET", "/admin/users/list", None).get("users", [])
        ids = {u["id"] for u in accounts["users"]}
        emails = {str(u["email"]).strip().lower() for u in accounts["users"]}
        clash = sorted(str(u.get("email")) for u in theirs if u.get("id") in ids or str(u.get("email", "")).lower() in emails)
        if clash:
            raise SystemExit(f"{dest_id} already has {len(clash)} of these users ({', '.join(clash[:5])}"
                             f"{', ...' if len(clash) > 5 else ''}) and there is no progress file {state_path}: "
                             f"they come from an earlier move. {clear_first}")
        state = {"server": dest_id, "export": export, "blobs": {}, "snapshots": {}}

    def save() -> None:
        tmp = state_path.with_suffix(".tmp")
        tmp.write_text(json.dumps(state))
        os.replace(tmp, state_path)

    save()  # before anything is sent: an interrupted first run goes on from here

    # 1. Accounts (a second run changes nothing: INSERT OR IGNORE).
    if not a.user:
        totals: dict[str, dict[str, int]] = {}
        for name in ("users", "refreshTokens", "cards", "subscriptions"):
            rows = accounts[name]
            for i in range(0, len(rows), BATCH):
                r = srv.call("POST", "/admin/import/accounts", json.dumps({name: rows[i:i + BATCH]}).encode(),
                             {"Content-Type": "application/json"})
                t = totals.setdefault(name, {"inserted": 0, "skipped": 0, "invalid": 0})
                for k in ("inserted", "skipped", "invalid"):
                    t[k] += r[name][k]
                if r[name].get("passwordResetNeeded"):
                    t.setdefault("passwordResetNeeded", []).extend(r[name]["passwordResetNeeded"])
            got = totals.get(name, {"inserted": 0, "skipped": 0, "invalid": 0})
            print(f"{name}: {got}")
        for email in sorted({e for e in totals.get("users", {}).get("passwordResetNeeded", [])}):
            print("PASSWORD RESET NEEDED:", email)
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
                if sha256_file(p) != sha:
                    raise Problem(f"{p}: the content is not what its name says")
                body, gzipped = upload_body(p)
                srv.call("PUT", f"{who}/blobs/{sha}", body, {"Content-Type": "application/octet-stream",
                                                             **({"Content-Encoding": "gzip"} if gzipped else {})})
                done.add(sha)
                state["blobs"][u["id"]] = sorted(done)
                save()
            if snap is not None and state["snapshots"].get(u["id"]) != latest["version"]:
                body, gzipped = snapshot_body(snap)
                r = srv.call("PUT", f"{who}/snapshot", body, {
                    "Content-Type": "application/octet-stream", **({"Content-Encoding": "gzip"} if gzipped else {}),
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
