"""Build and validate Linux and macOS USB Relay release archives."""

import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent.parent
TARGETS = (
    ("linux", "amd64", "linux-x64"),
    ("linux", "arm64", "linux-arm64"),
    ("darwin", "amd64", "macos-x64"),
    ("darwin", "arm64", "macos-arm64"),
)
BINARY = "usb-relay-cli"
APK = "usb-transfer-lab.apk"
CHECKSUMS = "SHA256SUMS.txt"


def stream_digest(source):
    checksum = hashlib.sha256()
    for block in iter(lambda: source.read(65536), b""):
        checksum.update(block)
    return checksum.hexdigest()


def digest(path):
    with path.open("rb") as source:
        return stream_digest(source)


def contents(apk):
    files = {
        APK: apk,
        "INSTALLATION.md": ROOT / "docs/INSTALLATION-CLI.md",
        "LICENSE.txt": ROOT / "LICENSE",
        "THIRD_PARTY_NOTICES.md": ROOT / "THIRD_PARTY_NOTICES.md",
    }
    for name in ("btree-LICENSE", "go-LICENSE.txt", "gvisor-LICENSE",
                 "x-exp-LICENSE", "x-sys-LICENSE", "x-time-LICENSE"):
        files[f"third_party/{name}"] = ROOT / "third_party" / name
    return files


def build(archive, files, goos, goarch):
    with tempfile.TemporaryDirectory(prefix="usb-relay-cli-") as folder:
        binary = Path(folder) / BINARY
        env = os.environ.copy()
        env.pop("USB_RELAY_KEYSTORE", None)
        env.pop("USB_RELAY_SIGNING_PASSWORD", None)
        env.update(CGO_ENABLED="0", GOOS=goos, GOARCH=goarch)
        subprocess.run(
            ["go", "build", "-trimpath", "-o", str(binary), "./cmd/usb-relay-cli"],
            cwd=ROOT, env=env, check=True, stdout=sys.stderr,
        )
        with tarfile.open(archive, "w:gz") as target:
            for name, source in {BINARY: binary, **files}.items():
                member = target.gettarinfo(str(source), name)
                member.mode = 0o755 if name == BINARY else 0o644
                with source.open("rb") as data:
                    target.addfile(member, data)
            checksums = f"{digest(binary)}  {BINARY}\n{digest(files[APK])}  {APK}\n".encode()
            manifest = tarfile.TarInfo(CHECKSUMS)
            manifest.size = len(checksums)
            manifest.mode = 0o644
            target.addfile(manifest, io.BytesIO(checksums))


def verify(archive, files, goos, goarch):
    with tarfile.open(archive, "r:gz") as source:
        members = source.getmembers()
        expected = {BINARY, CHECKSUMS, *files}
        if len(members) != len(expected) or {entry.name for entry in members} != expected:
            raise ValueError(f"Unexpected members in {archive.name}")
        for member in members:
            mode = 0o755 if member.name == BINARY else 0o644
            if not member.isfile() or member.mode != mode:
                raise ValueError(f"Invalid permissions or file type for {member.name} in {archive.name}")
        for name, path in files.items():
            with source.extractfile(name) as data:
                if stream_digest(data) != digest(path):
                    raise ValueError(f"Contents of {name} changed in {archive.name}")
        with source.extractfile(BINARY) as binary:
            header = binary.read(20)
            binary.seek(0)
            binary_hash = stream_digest(binary)
        if goos == "linux":
            machine = 62 if goarch == "amd64" else 183
            correct_target = header[:6] == b"\x7fELF\x02\x01" and int.from_bytes(header[18:20], "little") == machine
        else:
            cpu = 0x01000007 if goarch == "amd64" else 0x0100000C
            correct_target = header[:4] == b"\xcf\xfa\xed\xfe" and int.from_bytes(header[4:8], "little") == cpu
        if not correct_target:
            raise ValueError(f"Wrong binary target in {archive.name}")
        with source.extractfile(CHECKSUMS) as data:
            expected_sums = f"{binary_hash}  {BINARY}\n{digest(files[APK])}  {APK}\n".encode()
            if data.read(len(expected_sums) + 1) != expected_sums:
                raise ValueError(f"Invalid internal checksums in {archive.name}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--verify", action="store_true")
    args = parser.parse_args()
    version = json.loads((ROOT / "version.json").read_text(encoding="utf-8"))["version"]
    prefix = f"USB-Relay-{version}"
    files = contents(args.output / f"{prefix}-android.apk")
    for goos, goarch, name in TARGETS:
        archive = args.output / f"{prefix}-{name}-cli.tar.gz"
        if not args.verify:
            build(archive, files, goos, goarch)
        verify(archive, files, goos, goarch)
        print(archive.name)


if __name__ == "__main__":
    main()
