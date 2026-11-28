"""The move from the old server, rehearsed: a data folder written as the old
server writes it (its tables, Python's times, its password hashes, its
manifest and folders) is moved by migrate_nas_to_cf.py into a local
`wrangler dev` of server/, and what a device would meet there is checked:
the same password, the same refresh token, the same snapshot version and
checksum, the blobs; a second run changes nothing.

    cd tools && python3 -m unittest test_migrate_nas_to_cf

It needs node and `npm install` in server/; without them it is skipped.
"""
from __future__ import annotations

import base64
import datetime
import hashlib
import json
import os
import shutil
import signal
import socket
import sqlite3
import struct
import subprocess
import sys
import tempfile
import time
import unittest
import urllib.error
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
SERVER = HERE.parent / "server"
WRANGLER = SERVER / "node_modules" / "wrangler" / "bin" / "wrangler.js"
ADMIN_KEY = "rehearsal-admin-key"
LIMIT = "16384"  # the request limit in the tests, instead of 100 MB
SIGNING_KEY = "rehearsal-signing-key-the-old-servers"


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def old_hash(password: str, iterations: int = 100_000) -> str:
    """nas-agent-py's password_hasher: ASP.NET's format v3, PBKDF2-SHA512."""
    salt = os.urandom(16)
    sub = hashlib.pbkdf2_hmac("sha512", password.encode(), salt, iterations, dklen=32)
    return base64.b64encode(b"\x01" + struct.pack(">III", 2, iterations, 16) + salt + sub).decode()


def old_hash_v2(password: str) -> str:
    """The older format the old server also verifies: PBKDF2-SHA1, 1000 times."""
    salt = os.urandom(16)
    return base64.b64encode(b"\x00" + salt + hashlib.pbkdf2_hmac("sha1", password.encode(), salt, 1000, dklen=32)).decode()


def py_time(t: datetime.datetime) -> str:
    return t.astimezone(datetime.timezone.utc).isoformat()  # as format_utc writes it


def write_old_data(root: Path) -> dict:
    """A data folder of the old server: alice with a snapshot and blobs; bob
    without anything synced; carol with a password hash of the older format;
    dave with one of more iterations than the new server can verify."""
    now = datetime.datetime.now(datetime.timezone.utc)
    alice, bob = "6f1c2d3e-0000-4000-8000-00000000a11c", "6f1c2d3e-0000-4000-8000-000000000b0b"
    carol, dave = "6f1c2d3e-0000-4000-8000-0000000ca201", "6f1c2d3e-0000-4000-8000-00000000da7e"
    conn = sqlite3.connect(root / "subscriptions.db")
    conn.executescript("""
CREATE TABLE users (id TEXT PRIMARY KEY, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, tier TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE refresh_tokens (token_hash TEXT PRIMARY KEY, user_id TEXT NOT NULL, expires_at TEXT NOT NULL, created_at TEXT NOT NULL, revoked_at TEXT);
CREATE TABLE cards (code TEXT PRIMARY KEY, duration_days INTEGER NOT NULL, created_at TEXT NOT NULL, used_at TEXT, used_by TEXT);
CREATE TABLE subscriptions (user_id TEXT PRIMARY KEY, expires_at TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE password_verification_codes (id TEXT PRIMARY KEY, email TEXT NOT NULL, purpose TEXT NOT NULL, code_hash TEXT NOT NULL, expires_at TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, used_at TEXT, created_at TEXT NOT NULL);
""")
    created = py_time(now - datetime.timedelta(days=40))
    conn.executemany("INSERT INTO users VALUES (?,?,?,?,?,?)", [
        (alice, "alice@example.com", old_hash("alice-password"), "Mini", created, created),
        (bob, "bob@example.com", old_hash("bob-password"), None, created, created),
        (carol, "carol@example.com", old_hash_v2("carol-password"), None, created, created),
        (dave, "dave@example.com", old_hash("dave-password", 200_000), None, created, created),
    ])
    refresh = "alice-refresh-token-from-the-old-server"
    conn.executemany("INSERT INTO refresh_tokens VALUES (?,?,?,?,?)", [
        (hashlib.sha256(refresh.encode()).hexdigest(), alice, py_time(now + datetime.timedelta(days=20)), created, None),
        (hashlib.sha256(b"expired").hexdigest(), alice, py_time(now - datetime.timedelta(days=1)), created, None),
        (hashlib.sha256(b"revoked").hexdigest(), bob, py_time(now + datetime.timedelta(days=20)), created, py_time(now)),
    ])
    conn.executemany("INSERT INTO cards VALUES (?,?,?,?,?)", [
        ("CARD-USED", 30, created, created, alice), ("CARD-FREE", 90, created, None, None)])
    conn.execute("INSERT INTO subscriptions VALUES (?,?,?,?)", (alice, py_time(now + datetime.timedelta(days=20)), created, created))
    conn.execute("INSERT INTO password_verification_codes VALUES ('c1','alice@example.com','reset','x',?,0,NULL,?)", (created, created))
    conn.commit()
    conn.close()

    user = root / alice
    blobs = []
    # The third is over the request limit of the tests (LIMIT) and goes gzipped.
    for content in (b"first picture", b"second picture", b"\0" * 40_000):
        sha = hashlib.sha256(content).hexdigest()
        p = user / "blobs" / sha[:2] / sha[2:4] / f"{sha}.blob"
        p.parent.mkdir(parents=True)
        p.write_bytes(content)
        blobs.append((sha, content))
    # A snapshot as the clients write it: an image and files kept as blobs
    # (no bytes), and an older image kept inline.
    snap_path = user / "snapshot.sqlite"
    s = sqlite3.connect(snap_path)
    s.executescript("""
CREATE TABLE items (id TEXT PRIMARY KEY, text TEXT);
CREATE TABLE item_images (itemId TEXT, fileName TEXT, blobSha256 TEXT, sizeBytes INTEGER, bytes BLOB);
CREATE TABLE item_files (itemId TEXT, idx INTEGER, fileName TEXT, blobSha256 TEXT, sizeBytes INTEGER, bytes BLOB);
""")
    s.executemany("INSERT INTO items VALUES (?,?)", [(str(i), "alice's history " * 20) for i in range(300)])
    s.execute("INSERT INTO item_images VALUES ('1','a.png',?,?,NULL)", (blobs[0][0], len(blobs[0][1])))
    s.execute("INSERT INTO item_images VALUES ('2','old.png',NULL,4,X'01020304')")
    s.executemany("INSERT INTO item_files VALUES ('3',?,?,?,?,NULL)", [(i, f"f{i}", sha, len(c)) for i, (sha, c) in enumerate(blobs[1:])])
    s.commit()
    s.close()
    snap = snap_path.read_bytes()
    version = str(int((now - datetime.timedelta(hours=3)).timestamp() * 1000))
    updated = py_time(now - datetime.timedelta(hours=3))
    (user / "manifest.json").write_text(json.dumps({"schema": 1, "issuer": "maccy-self-hosted", "subject": alice, "latest": {
        "version": version, "updatedAt": updated, "deviceId": "", "createdFromVersion": "",
        "snapshot": {"type": "sqlite", "fileName": "snapshot.sqlite", "sha256": hashlib.sha256(snap).hexdigest(), "size": len(snap)}}}))
    (user / "backups" / "1700000000000").mkdir(parents=True)  # stays behind
    (user / "backups" / "1700000000000" / "snapshot.sqlite").write_bytes(b"old backup")
    return {"alice": alice, "refresh": refresh, "version": version, "updated": updated, "snap": snap, "blobs": blobs}


def call(url: str, method: str = "GET", body: bytes | None = None, token: str | None = None) -> tuple[int, bytes]:
    req = urllib.request.Request(url, data=body, method=method, headers={"Content-Type": "application/json"})
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def migrate(data: Path, *extra: str) -> subprocess.CompletedProcess:
    return subprocess.run([sys.executable, str(HERE / "migrate_nas_to_cf.py"), "--data", str(data), *extra],
                          env={**os.environ, "KLIP_ADMIN_KEY": ADMIN_KEY, "KLIP_MIGRATE_REQUEST_LIMIT": LIMIT},
                          capture_output=True, text=True)


class SnapshotBody(unittest.TestCase):
    def test_sent_as_it_is_when_gzip_does_not_help(self) -> None:
        sys.path.insert(0, str(HERE))
        import migrate_nas_to_cf as m
        old, m.REQUEST_LIMIT = m.REQUEST_LIMIT, 1000
        try:
            with tempfile.TemporaryDirectory() as d:
                f = Path(d) / "s"
                f.write_bytes(os.urandom(990))  # gzip makes it larger than the limit
                self.assertEqual(m.snapshot_body(f), (f.read_bytes(), False))
                f.write_bytes(b"\0" * 5000)
                body, gzipped = m.snapshot_body(f)
                self.assertTrue(gzipped and len(body) <= 1000)
                f.write_bytes(os.urandom(1010))
                with self.assertRaises(m.Problem):
                    m.snapshot_body(f)
        finally:
            m.REQUEST_LIMIT = old


class Preflight(unittest.TestCase):
    """What is found before anything is sent; no server needed."""

    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="klip-preflight-"))
        self.data = self.tmp / "data"
        self.data.mkdir()
        self.old = write_old_data(self.data)
        self.alice = self.data / self.old["alice"]

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp, ignore_errors=True)

    def dry(self) -> subprocess.CompletedProcess:
        return migrate(self.data, "--dry-run", "--allow-password-reset")

    def test_whole(self) -> None:
        r = self.dry()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("PASSWORD RESET NEEDED: dave@example.com", r.stdout)

    def test_a_manifest_without_its_snapshot(self) -> None:
        (self.alice / "snapshot.sqlite").unlink()
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn("manifest.json is there but snapshot.sqlite is not", r.stdout)

    def test_a_snapshot_without_its_manifest(self) -> None:
        (self.alice / "manifest.json").unlink()
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn("snapshot.sqlite is there but manifest.json is not", r.stdout)

    def test_a_manifest_that_cannot_be_read(self) -> None:
        (self.alice / "manifest.json").write_text("{not json")
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("PROBLEM:", r.stdout)
        self.assertNotIn("Traceback", r.stderr)

    def test_a_corrupted_blob(self) -> None:
        sha, _ = self.old["blobs"][0]
        (self.alice / "blobs" / sha[:2] / sha[2:4] / f"{sha}.blob").write_bytes(b"something else")
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn("the content is not what its name says", r.stdout)

    def test_a_blob_too_large(self) -> None:
        big = os.urandom(40_000)  # does not shrink gzipped
        sha = hashlib.sha256(big).hexdigest()
        p = self.alice / "blobs" / sha[:2] / sha[2:4] / f"{sha}.blob"
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(big)
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn(f"{sha}.blob: over", r.stdout)

    def test_a_blob_the_snapshot_needs(self) -> None:
        sha, _ = self.old["blobs"][1]
        (self.alice / "blobs" / sha[:2] / sha[2:4] / f"{sha}.blob").unlink()
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn(f"the snapshot needs 1 blobs the export does not have: {sha}", r.stdout)
        # Missing on the old server too: moved when that is accepted.
        r = migrate(self.data, "--dry-run", "--allow-password-reset", "--allow-missing-blobs")
        self.assertEqual(r.returncode, 0, r.stdout)
        self.assertIn("MISSING BLOBS: alice@example.com", r.stdout)

    def test_a_manifest_the_server_would_refuse(self) -> None:
        for field, value, said in (("version", "12345678901234567", "not 1 to 16 digits"),
                                   ("version", "9007199254740993", "over 2^53 - 1"),
                                   ("updatedAt", "yesterday", "not an ISO 8601 time"),
                                   ("updatedAt", "2026-11-20T08:00:00", "not an ISO 8601 time")):
            doc = json.loads((self.alice / "manifest.json").read_text())
            doc["latest"][field] = value
            (self.alice / "manifest.json").write_text(json.dumps(doc))
            r = self.dry()
            self.assertEqual(r.returncode, 1, r.stdout)
            self.assertIn(said, r.stdout)
            self.tearDown()
            self.setUp()

    def test_a_snapshot_that_is_not_one(self) -> None:
        junk = b"not a database" * 10
        (self.alice / "snapshot.sqlite").write_bytes(junk)
        doc = json.loads((self.alice / "manifest.json").read_text())
        doc["latest"]["snapshot"]["sha256"] = hashlib.sha256(junk).hexdigest()
        (self.alice / "manifest.json").write_text(json.dumps(doc))
        r = self.dry()
        self.assertEqual(r.returncode, 1, r.stdout)
        self.assertIn("not a snapshot that can be read", r.stdout)

    def test_the_progress_of_another_server(self) -> None:
        # A rehearsal's progress does not make the real move skip anything.
        (self.tmp / "migrate-state-rehearsal.json").write_text(json.dumps({"server": "http://127.0.0.1:1", "blobs": {}, "snapshots": {}}))
        r = migrate(self.data, "--server", "https://klip.example.com", "--allow-password-reset",
                    "--state", str(self.tmp / "migrate-state-rehearsal.json"))
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("is the progress of a move to http://127.0.0.1:1", r.stderr)
        # And by default each destination has its own file.
        legacy = self.tmp / "migrate-state.json"
        legacy.write_text(json.dumps({"blobs": {}, "snapshots": {}}))
        r = migrate(self.data, "--server", "https://klip.example.com", "--allow-password-reset", "--state", str(legacy))
        self.assertIn("an unknown server", r.stderr)


@unittest.skipUnless(shutil.which("node") and WRANGLER.exists(), "needs node and npm install in server/")
class MigrateRehearsal(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="klip-migrate-"))
        state = self.tmp / "wrangler-state"
        env = {**os.environ, "WRANGLER_SEND_METRICS": "false", "CI": "1"}
        subprocess.run(["node", str(WRANGLER), "d1", "migrations", "apply", "DB", "--local", "--persist-to", str(state)],
                       cwd=SERVER, env=env, check=True, capture_output=True)
        port = free_port()
        self.url = f"http://127.0.0.1:{port}"
        self.log = open(self.tmp / "wrangler.log", "w")
        self.proc = subprocess.Popen(
            ["node", str(WRANGLER), "dev", "--local", "--ip", "127.0.0.1", "--port", str(port),
             "--inspector-port", str(free_port()), "--persist-to", str(state),
             "--show-interactive-dev-session=false", "--log-level", "warn",
             "--var", f"ADMIN_KEY:{ADMIN_KEY}", "--var", f"AUTH_SIGNING_KEY:{SIGNING_KEY}", "--var", "SMTP_HOST:"],
            cwd=SERVER, env=env, stdout=self.log, stderr=subprocess.STDOUT, start_new_session=True)
        deadline = time.time() + 90
        while time.time() < deadline:
            try:
                if call(self.url + "/health")[0] == 200:
                    return
            except OSError:
                pass
            time.sleep(0.3)
        self.fail("wrangler dev did not start: " + (self.tmp / "wrangler.log").read_text())

    def tearDown(self) -> None:
        try:
            os.killpg(self.proc.pid, signal.SIGTERM)
            self.proc.wait(10)
        except (ProcessLookupError, subprocess.TimeoutExpired):
            os.killpg(self.proc.pid, signal.SIGKILL)
        self.log.close()
        shutil.rmtree(self.tmp, ignore_errors=True)

    def migrate(self, data: Path, *extra: str) -> subprocess.CompletedProcess:
        return migrate(data, *extra)

    def test_move(self) -> None:
        data = self.tmp / "maccy-agent-data"
        data.mkdir()
        old = write_old_data(data)

        # Dave's hash cannot be verified on the new server: nothing is sent
        # until that is accepted.
        dry = self.migrate(data, "--dry-run")
        self.assertEqual(dry.returncode, 1, dry.stdout + dry.stderr)
        self.assertIn("PROBLEM: dave@example.com: the password hash has 200000 iterations", dry.stdout)
        refused = self.migrate(data, "--server", self.url)
        self.assertEqual(refused.returncode, 1, refused.stdout + refused.stderr)
        self.assertIn("not sent", refused.stdout)

        dry = self.migrate(data, "--dry-run", "--allow-password-reset")
        self.assertEqual(dry.returncode, 0, dry.stdout + dry.stderr)
        self.assertIn("to move: 4 users, 1 snapshots, 3 blobs", dry.stdout)
        self.assertIn("refresh tokens still valid 1", dry.stdout)

        run = self.migrate(data, "--server", self.url, "--allow-password-reset")
        self.assertEqual(run.returncode, 0, run.stdout + run.stderr)
        self.assertIn("users: {'inserted': 4, 'skipped': 0, 'invalid': 0, 'passwordResetNeeded': ['dave@example.com']}", run.stdout)
        self.assertIn("PASSWORD RESET NEEDED: dave@example.com", run.stdout)
        self.assertIn("refreshTokens: {'inserted': 1, 'skipped': 0, 'invalid': 0}", run.stdout)

        # Carol's older hash is verified as the old server verified it.
        code, body = call(self.url + "/auth/login", "POST", json.dumps({"email": "carol@example.com", "password": "carol-password"}).encode())
        self.assertEqual(code, 200, body)
        code, _ = call(self.url + "/auth/login", "POST", json.dumps({"email": "carol@example.com", "password": "wrong"}).encode())
        self.assertEqual(code, 400)

        # The same password, the same refresh token, the subscription.
        code, body = call(self.url + "/auth/login", "POST", json.dumps({"email": "alice@example.com", "password": "alice-password"}).encode())
        self.assertEqual(code, 200, body)
        access = json.loads(body)["accessToken"]
        code, body = call(self.url + "/auth/refresh", "POST", json.dumps({"refreshToken": old["refresh"]}).encode())
        self.assertEqual(code, 200, body)
        code, body = call(self.url + "/subscription/status", token=access)
        self.assertEqual(code, 200, body)
        self.assertTrue(json.loads(body).get("isSubscribed") or json.loads(body).get("subscribed"), body)

        # The snapshot as the device last saw it, and the blobs.
        code, body = call(self.url + "/sync/manifest", token=access)
        self.assertEqual(code, 200, body)
        latest = json.loads(body)["latest"]
        self.assertEqual(latest["version"], old["version"])
        self.assertEqual(latest["snapshot"]["sha256"], hashlib.sha256(old["snap"]).hexdigest())
        self.assertEqual(datetime.datetime.fromisoformat(latest["updatedAt"].replace("Z", "+00:00")),
                         datetime.datetime.fromisoformat(old["updated"]))
        code, body = call(self.url + "/sync/snapshot", token=access)
        self.assertEqual((code, body), (200, old["snap"]))
        for sha, content in old["blobs"]:
            self.assertEqual(call(self.url + f"/sync/blobs/{sha}", token=access), (200, content))

        # Bob has no subscription and nothing synced: he signs in, and sync is
        # refused to him as the old server refused it (403).
        code, body = call(self.url + "/auth/login", "POST", json.dumps({"email": "bob@example.com", "password": "bob-password"}).encode())
        self.assertEqual(code, 200, body)
        self.assertEqual(call(self.url + "/sync/manifest", token=json.loads(body)["accessToken"])[0], 403)

        # Again, from the state file: nothing changes.
        again = self.migrate(data, "--server", self.url, "--allow-password-reset")
        self.assertEqual(again.returncode, 0, again.stdout + again.stderr)
        self.assertIn("users: {'inserted': 0, 'skipped': 4, 'invalid': 0,", again.stdout)
        states = list(data.parent.glob("migrate-state-*.json"))
        self.assertEqual(len(states), 1, states)
        self.assertEqual(json.loads(states[0].read_text())["server"], self.url)

        # The old server took writes after the move (a rollback): the accounts
        # would stay as they were imported, so it is refused, with the state
        # file and without it.
        conn = sqlite3.connect(data / "subscriptions.db")
        conn.execute("UPDATE subscriptions SET expires_at=? WHERE user_id=?",
                     (py_time(datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(days=400)), old["alice"]))
        conn.commit()
        conn.close()
        changed = self.migrate(data, "--server", self.url, "--allow-password-reset")
        self.assertNotEqual(changed.returncode, 0)
        self.assertIn("is the progress of another export", changed.stderr)
        states[0].unlink()
        fresh = self.migrate(data, "--server", self.url, "--allow-password-reset")
        self.assertNotEqual(fresh.returncode, 0)
        self.assertIn("already has 4 of these users", fresh.stderr)
        self.assertFalse(states[0].exists())
        code, body = call(self.url + "/sync/manifest", token=access)
        self.assertEqual(json.loads(body)["latest"]["version"], old["version"])


if __name__ == "__main__":
    unittest.main()
