#!/usr/bin/env python3
from __future__ import annotations

import hashlib
import json
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import tempfile
import zipfile

ARCHITECTURES = {"amd64": "x86_64", "arm64": "arm64"}
BINARIES = (
    "Contents/MacOS/ACTOVO",
    "Contents/Helpers/actovo",
    "Contents/Helpers/cloudflared",
    "Contents/Helpers/actovo-arbiter",
    "Contents/Helpers/ACTOVOLoginHelper",
    "Contents/Helpers/actovo-migrate",
)
SOURCE_ROOT = Path(__file__).resolve().parents[2]


def run(*args: str) -> str:
    return subprocess.check_output(args, text=True).strip()


def digest(path: Path) -> str:
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def verify_bundle(app: Path, version: str, architectures: set[str]) -> str:
    if digest(app / "Contents/Resources/LICENSE") != digest(SOURCE_ROOT / "LICENSE"):
        raise RuntimeError("macOS app did not preserve the repository license")
    info = plistlib.loads((app / "Contents/Info.plist").read_bytes())
    if any(info.get(key) != "ACTOVO Workbench" for key in ("CFBundleDisplayName", "CFBundleName")):
        raise RuntimeError("Incorrect macOS display identity")
    if info.get("CFBundleShortVersionString") != version or info.get("CFBundleIdentifier") != "io.github.amorfati.actovo":
        raise RuntimeError("Version or stable application identity changed")
    for relative in BINARIES:
        found = set(run("lipo", "-archs", str(app / relative)).split())
        if found != architectures:
            raise RuntimeError(f"Wrong architectures in {app}: {relative} reports {sorted(found)}")
    run("codesign", "--verify", "--deep", "--strict", str(app))
    signing = subprocess.check_output(
        ("codesign", "-d", "--verbose=4", str(app)), text=True, stderr=subprocess.STDOUT,
    )
    if "Signature=adhoc" in signing.splitlines():
        return "ad-hoc"
    if any(line.startswith("Authority=Developer ID Application:") for line in signing.splitlines()):
        return "developer-id"
    return "signed"


def verify_dmg(path: Path, version: str, machine: str) -> str:
    run("hdiutil", "verify", str(path))
    with tempfile.TemporaryDirectory(prefix="actovo-dmg-") as temporary:
        mount = Path(temporary) / "mount"
        mount.mkdir()
        run("hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", str(mount), str(path))
        try:
            applications = mount / "Applications"
            if not applications.is_symlink() or applications.readlink() != Path("/Applications"):
                raise RuntimeError(f"Missing Applications shortcut in {path.name}")
            app = mount / "ACTOVO.app"
            if app.is_symlink():
                raise RuntimeError(f"App is a symbolic link in {path.name}")
            return verify_bundle(app, version, {machine})
        finally:
            run("hdiutil", "detach", str(mount))


def main() -> None:
    if len(sys.argv) != 4:
        raise SystemExit("usage: verify-macos-workbench.py DIRECTORY VERSION COMMIT")
    directory = Path(sys.argv[1]).resolve()
    version, commit = sys.argv[2:]
    if not re.fullmatch("[a-f0-9]{40}", commit):
        raise ValueError("Expected immutable SHA")
    archive = directory / "ACTOVO-macos-universal.zip"
    with zipfile.ZipFile(archive) as package:
        if package.testzip() is not None:
            raise RuntimeError("Invalid update ZIP")
        if "ACTOVO.app/Contents/Info.plist" not in package.namelist():
            raise RuntimeError("Update ZIP missing the stable bundle path")
    with tempfile.TemporaryDirectory(prefix="actovo-update-") as unpacked:
        run("ditto", "-x", "-k", str(archive), unpacked)
        app = Path(unpacked) / "ACTOVO.app"
        signature = verify_bundle(app, version, set(ARCHITECTURES.values()))
        core = json.loads(run(str(app / "Contents/Helpers/actovo"), "version", "--json"))
        if (core.get("product_name"), core["version"], core["commit"]) != ("ACTOVO Workbench", version, commit[:12]):
            raise RuntimeError("Embedded Core was not built from the verified source")
    images = {}
    assets = [archive]
    for arch, machine in ARCHITECTURES.items():
        dmg = directory / f"ACTOVO-Workbench-macos-{arch}-v{version}.dmg"
        image_signature = verify_dmg(dmg, version, machine)
        if image_signature != signature:
            raise RuntimeError(f"{dmg.name} and the update bundle have different signature types")
        images[arch] = {"name": dmg.name, "architecture": machine, "bundle_verification": "passed"}
        assets.append(dmg)
    verified = {}
    for asset in assets:
        checksum = digest(asset)
        expected = f"{checksum}  {asset.name}"
        if asset.with_name(asset.name + ".sha256").read_text().strip() != expected:
            raise RuntimeError(f"Checksum mismatch: {asset.name}")
        verified[asset.name] = checksum
    report = {
        "product_name": "ACTOVO Workbench", "version": version, "commit": commit,
        "platform": "darwin/universal", "architectures": list(ARCHITECTURES),
        "bundle_verification": "passed", "embedded_core": "passed", "disk_images": images,
        "codesign": signature,
        "notarization": "not_run_no_developer_identity" if signature == "ad-hoc" else "not_run",
        "assets": verified,
    }
    (directory / "verification-macos-app.json").write_text(
        json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8",
    )
    print(json.dumps(report, ensure_ascii=False))


if __name__ == "__main__":
    main()
