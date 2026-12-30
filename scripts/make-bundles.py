#!/usr/bin/env python3
"""Build self-contained TermClash release archives from staged Linux binaries.

Inputs (per architecture):
  dist/termclash-linux-<arch>/termclash
  dist/termclash-linux-<arch>/termclashd
  dist/termclash-linux-<arch>/cores/...   (created by scripts/fetch-cores.py)

Output:
  dist/termclash-<version>-linux-<arch>.tar.gz
  dist/SHA256SUMS

Each archive has deterministic Unix permissions/ownership (uid/gid 0, root),
LF files, an internal SHA256SUMS covering every bundled regular file, both
official cores, the standalone installer, and upstream/third-party notices.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import io
import os
import re
import sys
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ARCHES = ("amd64", "arm64")
VERSION_RE = re.compile(r"^[0-9A-Za-z][0-9A-Za-z._-]*$")
FIXED_MTIME = 1797696000


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def default_version() -> str:
    version = os.environ.get("VERSION", "").strip()
    if version:
        return version
    version_file = ROOT / "VERSION"
    if version_file.is_file():
        version = version_file.read_text(encoding="utf-8").strip()
        if version:
            return version
    return "0.1.0-dev"


def add_file(entries: list[tuple[str, bytes, int]], rel: str, path: Path, mode: int) -> None:
    if not path.is_file():
        raise SystemExit(f"missing required bundle file: {path}")
    entries.append((rel, path.read_bytes(), mode))


def collect_arch(root: Path, version: str, arch: str) -> tuple[str, list[tuple[str, bytes, int]], set[str], bytes]:
    name = f"termclash-{version}-linux-{arch}"
    bdir = root / "dist" / f"termclash-linux-{arch}"
    if not (bdir / "termclash").is_file() or not (bdir / "termclashd").is_file():
        raise SystemExit(f"missing Linux binaries in {bdir}; run `make dist` first")
    if not (bdir / "cores").is_dir():
        raise SystemExit(f"missing bundled cores in {bdir / 'cores'}; run `python3 scripts/fetch-cores.py --arch {arch}` first")

    entries: list[tuple[str, bytes, int]] = []
    entries.append(("install.sh", (root / "scripts" / "install.sh").read_bytes(), 0o755))
    entries.append(("termclash", (bdir / "termclash").read_bytes(), 0o755))
    entries.append(("termclashd", (bdir / "termclashd").read_bytes(), 0o755))
    for doc in ("README.md", "LICENSE", "NOTICE", "THIRD_PARTY_NOTICES.md"):
        add_file(entries, doc, root / doc, 0o644)

    licenses = root / "licenses"
    for path in sorted(licenses.rglob("*")):
        if path.is_file():
            add_file(entries, path.relative_to(root).as_posix(), path, 0o644)

    dirs: set[str] = {"cores"}
    for path in sorted((bdir / "cores").rglob("*")):
        relative_parts = path.relative_to(bdir / "cores").parts
        if any(part.startswith(".") for part in relative_parts):
            continue
        rel = path.relative_to(bdir).as_posix()  # cores/...
        if path.is_dir():
            dirs.add(rel)
            continue
        mode = 0o600 if path.name == "meta.json" else 0o755
        entries.append((rel, path.read_bytes(), mode))
        parent = path.parent.relative_to(bdir).as_posix()
        while parent and parent != ".":
            dirs.add(parent)
            parent = Path(parent).parent.as_posix()
    entries.sort(key=lambda item: item[0])

    # Internal SHA-256 manifest uses paths relative to the extracted bundle
    # directory, so `sha256sum -c SHA256SUMS` works directly there.
    manifest_lines = [f"{sha256(data)}  {rel}" for rel, data, _mode in entries]
    manifest = ("\n".join(manifest_lines) + "\n").encode("ascii")
    return name, entries, dirs, manifest


def write_archive(root: Path, version: str, arch: str) -> Path:
    name, entries, dirs, manifest = collect_arch(root, version, arch)
    outdir = root / "dist"
    archive_path = outdir / f"{name}.tar.gz"
    archive_path.unlink(missing_ok=True)

    with archive_path.open("wb") as raw:
        with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz:
            with tarfile.open(fileobj=gz, mode="w", format=tarfile.GNU_FORMAT) as tar:
                def add_dir(rel: str) -> None:
                    info = tarfile.TarInfo(name + ("/" if not rel else "/" + rel + "/"))
                    info.type = tarfile.DIRTYPE
                    info.mode = 0o700 if rel else 0o755
                    info.uid = info.gid = 0
                    info.uname = info.gname = "root"
                    info.mtime = FIXED_MTIME
                    tar.addfile(info)

                add_dir("")
                for rel in sorted(dirs):
                    add_dir(rel)

                def add_bytes(rel: str, data: bytes, mode: int) -> None:
                    info = tarfile.TarInfo(f"{name}/{rel}")
                    info.size = len(data)
                    info.mode = mode
                    info.uid = info.gid = 0
                    info.uname = info.gname = "root"
                    info.mtime = FIXED_MTIME
                    tar.addfile(info, io.BytesIO(data))

                for rel, data, mode in entries:
                    add_bytes(rel, data, mode)
                add_bytes("SHA256SUMS", manifest, 0o644)

    got = hashlib.sha256(archive_path.read_bytes()).hexdigest()
    print(f"built {archive_path.relative_to(root)} ({len(entries) + 1} files, sha256 {got})")
    return archive_path


def write_outer_checksums(root: Path) -> None:
    outdir = root / "dist"
    lines = []
    for path in sorted(outdir.glob("termclash-*-linux-*.tar.gz")):
        lines.append(f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}")
    (outdir / "SHA256SUMS").write_text("\n".join(lines) + "\n", encoding="ascii")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", default=default_version())
    parser.add_argument("--arch", action="append", choices=ARCHES, help="architecture to package (repeatable; default: both)")
    args = parser.parse_args()
    if not VERSION_RE.match(args.version):
        raise SystemExit(f"invalid version string: {args.version!r}")
    arches = tuple(args.arch) if args.arch else ARCHES
    for arch in arches:
        write_archive(ROOT, args.version, arch)
    write_outer_checksums(ROOT)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        print("interrupted", file=sys.stderr)
        sys.exit(130)
    except Exception as exc:  # noqa: BLE001 - concise build-time error
        print(f"make-bundles: error: {exc}", file=sys.stderr)
        sys.exit(1)
