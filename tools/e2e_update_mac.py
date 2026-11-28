#!/usr/bin/env python3
"""End-to-end test of an automatic update, on a real Mac.

It builds this checkout twice as Klip.app (tools/package_mac.sh): as the
version installed (--version) and as the next one. Both read their manifest
from a server on this machine, signed with a key of this test, and both are
built apart from the user's Klip: another bundle identifier (macOS does not
take one for the other), another single-instance name (they run side by
side), their data in the test's folder (the version the update starts gets
no environment from the test, so the folder is built in) and no wait for
the user to be away (somebody may be using this Mac). Nothing of the user's
is touched: not /Applications, not the Klip that runs, not its data.

It installs the current version into the test's folder, starts it with
nobody to show a window to, and waits for what a user would find: the
Klip.app there is the next version, whole (its signature), the helper logged
it as started, the old bundle is in the backups, the new version runs from
the same place, started without showing itself, and took in the result.

    python3 tools/e2e_update_mac.py --version 1.0.90
"""
from __future__ import annotations

import argparse
import datetime
import functools
import http.server
import json
import platform
import plistlib
import shutil
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import release_go  # noqa: E402

PORT = 8766
WAIT = 6 * 60  # the program checks 6 s after starting; the gate looks every 30 s
BUNDLE_ID = "com.achordchan.klip.e2e"
NAME = "KlipE2E"


def next_version(v: str) -> str:
    major, minor, patch = (int(x) for x in v.split("."))
    return f"{major}.{minor}.{patch + 1}"


def sign(*args: str) -> str:
    return subprocess.run(["go", "run", "./cmd/klip-sign", *args], cwd=str(release_go.APP),
                          check=True, capture_output=True, text=True).stdout.strip()


def build(version: str, arch: str, out: Path, ldflags: str) -> Path:
    env = {**dict(__import__("os").environ), "EXTRA_LDFLAGS": ldflags, "BUNDLE_ID": BUNDLE_ID}
    subprocess.run(["bash", str(HERE / "package_mac.sh"), version, arch, str(out)], check=True, env=env,
                   stdout=subprocess.DEVNULL)
    suffix = "arm64" if arch == "arm64" else "x64"
    return out / f"Klip-{version}-mac-{suffix}.zip"


def go_quote(arg: str) -> str:
    """One argument of -ldflags, which Go splits again at spaces: quoted as
    its flag parser reads quotes (a folder with spaces stays one value)."""
    if not any(c.isspace() or c in "'\"" for c in arg):
        return arg
    if "'" not in arg:
        return "'" + arg + "'"
    if '"' not in arg:
        return '"' + arg + '"'
    raise SystemExit(f"cannot pass {arg!r} to the linker: it has both kinds of quotes")


def bundle_version(app: Path) -> str:
    try:
        with open(app / "Contents" / "Info.plist", "rb") as f:
            return plistlib.load(f).get("CFBundleShortVersionString", "")
    except (OSError, plistlib.InvalidFileException):
        return ""


def processes() -> list[tuple[int, str]]:
    """Every process with its command line, as ps gives them."""
    out = subprocess.run(["ps", "-axww", "-o", "pid=,command="], capture_output=True, text=True, check=True).stdout
    procs = []
    for line in out.splitlines():
        pid, _, command = line.strip().partition(" ")
        if pid.isdigit():
            procs.append((int(pid), command.strip()))
    return procs


def running_from(app: Path) -> list[str]:
    """The processes whose program is the app's, compared as it is (pgrep
    would read the path as a pattern)."""
    exe = str(app / "Contents" / "MacOS" / "Klip")
    return [f"{pid} {cmd}" for pid, cmd in processes() if cmd == exe or cmd.startswith(exe + " ")]


def stop(work: Path) -> None:
    """Stops the programs started from the test's folder (the app and its
    update helper), no other, and not this test."""
    import os

    prefix = str(work) + os.sep  # the folder's own programs, not one whose name begins the same

    def pids() -> list[int]:
        return [pid for pid, cmd in processes() if cmd.startswith(prefix) and pid not in (os.getpid(), os.getppid())]

    for sig in ("-TERM", "-KILL"):
        for pid in pids():
            subprocess.run(["kill", sig, str(pid)], capture_output=True)
        for _ in range(50):  # a program just started may take its signal late
            if not pids():
                return
            time.sleep(0.1)
    if pids():
        print(f"warning: test processes still running: {pids()}")


def show(path: Path) -> None:
    if path.exists():
        print(f"---- {path}")
        print(path.read_text(encoding="utf-8", errors="replace")[-6000:])


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--version", required=True, help="the version installed")
    ap.add_argument("--work", default="", help="folder for the builds, the app and its data (a new temporary one when empty)")
    a = ap.parse_args()
    if sys.platform != "darwin":
        raise SystemExit("this test runs on macOS")
    arch = "arm64" if platform.machine() == "arm64" else "amd64"
    current, upcoming = a.version, next_version(a.version)
    work = (Path(a.work) if a.work else Path(tempfile.mkdtemp(prefix="klip-e2e-mac-"))).resolve()
    work.mkdir(parents=True, exist_ok=True)
    data = work / "data"
    updates = data / "updates"

    print(f"[1/4] build {current} and {upcoming} as {BUNDLE_ID}")
    key = work / "e2e-signing-key.pem"
    if not key.exists():
        sign("genkey", "-out", str(key))
    pub = sign("pubkey", "-key", str(key))
    ldflags = " ".join("-X " + go_quote(v) for v in [
        f"klip/internal/app.UpdateManifestURL=http://127.0.0.1:{PORT}/manifest.signed.json",
        f"klip/internal/update.ReleaseKey={pub}",
        f"klip/internal/paths.TestRoot={data}",
        f"klip/internal/update.BundleID={BUNDLE_ID}",
        f"main.appName={NAME}",
        "main.testInstallIdle=0s",
    ])
    build(current, arch, work / "current", ldflags)
    serve = work / "serve"
    files = serve / f"v{upcoming}"
    files.mkdir(parents=True, exist_ok=True)
    mac_zip = build(upcoming, arch, files, ldflags)
    # The manifest has a Windows part (its format wants one); the Mac reads
    # the entry of its own runtime under "packages".
    setup, win = files / f"Klip-{upcoming}-setup.exe", files / f"Klip-{upcoming}-win-x64.zip"
    setup.write_bytes(b"not used")
    win.write_bytes(b"not used")
    release_go.write_manifest(serve / "manifest.json", version=upcoming, mandatory=False, notes="e2e",
                              base_url=f"http://127.0.0.1:{PORT}", installer=setup, package=win,
                              runtime="win-x64", others=[mac_zip])
    sign("sign", "-key", str(key), "-pub", pub, "-in", str(serve / "manifest.json"), "-out", str(serve / "manifest.signed.json"))

    print("[2/4] install", current)
    apps = work / "Applications"
    app = apps / "Klip.app"
    stop(work)
    shutil.rmtree(apps, ignore_errors=True)
    shutil.rmtree(data, ignore_errors=True)
    apps.mkdir(parents=True)
    suffix = "arm64" if arch == "arm64" else "x64"
    subprocess.run(["ditto", str(work / "current" / f"Klip-{current}-mac-{suffix}" / "Klip.app"), str(app)], check=True)
    updates.mkdir(parents=True)
    # Started as an update leaves it: no window (an open panel holds the
    # update back: the user is using Klip).
    (updates / "quiet-relaunch.json").write_text(json.dumps({
        "version": current, "at": datetime.datetime.now(datetime.timezone.utc).isoformat().replace("+00:00", "Z")}),
        encoding="utf-8")

    handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=str(serve))
    server = http.server.ThreadingHTTPServer(("127.0.0.1", PORT), handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()

    print("[3/4] start", current, "and wait for the update")
    subprocess.run(["open", str(app)], check=True)
    helper_log = updates / "last_light_update.log"
    deadline = time.time() + WAIT
    version = current
    while time.time() < deadline:
        time.sleep(5)
        version = bundle_version(app)
        if version == upcoming and running_from(app):
            break
    server.shutdown()

    print("[4/4] check")
    problems = []
    if version != upcoming:
        problems.append(f"Klip.app is still {version!r} after {WAIT // 60} minutes")
    else:
        time.sleep(10)  # the new version starts and reads its marker and the result
        log = helper_log.read_text(encoding="utf-8", errors="replace") if helper_log.exists() else ""
        if "new program started" not in log:
            problems.append("the helper did not log the new program as started")
        if subprocess.run(["codesign", "--verify", "--deep", "--strict", str(app)], capture_output=True).returncode != 0:
            problems.append("the new Klip.app is not whole")
        kept = list((updates / "backups").glob("*/Klip.app"))
        if not kept or bundle_version(kept[0]) != current:
            problems.append(f"the old bundle is not in the backups ({kept})")
        if list(apps.glob(".Klip-update-*")):
            problems.append("a bundle was left beside the program")
        if not running_from(app):
            problems.append("Klip is not running from its place")
        if (updates / "quiet-relaunch.json").exists():
            problems.append("the new version did not start quietly (its marker is still there)")
        if (updates / "last-update-result.json").exists():
            problems.append("the new version did not take in the helper's result")
    stop(work)
    if problems:
        for f in (helper_log, updates / "last-update-result.json"):
            show(f)
        print("FAILED: " + "; ".join(problems))
        return 1
    print(f"OK: {current} updated itself to {upcoming}, unattended, and started again without a window")
    return 0


if __name__ == "__main__":
    sys.exit(main())
