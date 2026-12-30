#!/usr/bin/env python3
"""Download, verify and stage the pinned official proxy cores for bundling.

This is a BUILD-TIME helper. The release bundle it produces contains the
verified binaries, so servers never need to run `termclash core install` for
first-time setup.

Only Python's standard library is used. Versions, URLs and SHA-256 digests are
pinned in packaging/cores.lock.json (digests are the ones published in GitHub
release metadata); the script refuses any archive whose digest differs.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import os
import re
import shutil
import sys
import tarfile
import tempfile
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DEFAULT_LOCK = ROOT / "packaging" / "cores.lock.json"
DEFAULT_CACHE = ROOT / ".cache" / "cores"
CHUNK = 1024 * 1024
MAX_ARCHIVE_BYTES = 256 * 1024 * 1024
MAX_BINARY_BYTES = 512 * 1024 * 1024
HEX64 = re.compile(r"^[0-9a-f]{64}$")
VERSION_RE = re.compile(r"^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$")


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(CHUNK), b""):
            digest.update(chunk)
    return digest.hexdigest()


def load_lock(path: Path) -> dict:
    data = json.loads(path.read_text(encoding="utf-8"))
    if data.get("schema") != 1:
        raise SystemExit(f"unsupported lockfile schema in {path}")
    cores = data.get("cores")
    if not isinstance(cores, dict) or not cores:
        raise SystemExit(f"lockfile {path} has no cores")
    for core, info in cores.items():
        if not VERSION_RE.match(info.get("version", "")):
            raise SystemExit(f"{core}: invalid or missing version")
        for arch, asset in info.get("assets", {}).items():
            if not HEX64.match(asset.get("sha256", "")):
                raise SystemExit(f"{core}/{arch}: invalid sha256 in lockfile")
            if not asset.get("url", "").startswith("https://"):
                raise SystemExit(f"{core}/{arch}: asset URL must be https")
            if not asset.get("name"):
                raise SystemExit(f"{core}/{arch}: asset name is missing")
    return data


def download_verified(url: str, expected: str, cache_dir: Path, label: str) -> Path:
    """Return a cached archive verified against the pinned SHA-256."""
    cache_dir.mkdir(parents=True, exist_ok=True)
    cached = cache_dir / f"{expected}.archive"
    if cached.exists():
        if sha256_file(cached) == expected:
            print(f"  cache hit: {label}")
            return cached
        print(f"  cached {label} has the wrong digest; downloading again")
        cached.unlink()

    part = cached.with_name(cached.name + ".part")
    last_error: Exception | None = None
    for attempt in range(1, 4):
        try:
            request = urllib.request.Request(
                url,
                headers={
                    "User-Agent": "TermClash-bundle/0.1 (offline release builder)",
                    "Accept": "application/octet-stream",
                },
            )
            with urllib.request.urlopen(request, timeout=120) as response, part.open("wb") as out:
                digest = hashlib.sha256()
                total = 0
                while True:
                    chunk = response.read(CHUNK)
                    if not chunk:
                        break
                    total += len(chunk)
                    if total > MAX_ARCHIVE_BYTES:
                        raise RuntimeError(f"{label} exceeds the {MAX_ARCHIVE_BYTES >> 20} MiB archive limit")
                    digest.update(chunk)
                    out.write(chunk)
            got = digest.hexdigest()
            if got != expected:
                part.unlink(missing_ok=True)
                raise RuntimeError(f"SHA-256 mismatch for {label}: expected {expected}, got {got}")
            part.replace(cached)
            print(f"  downloaded {label} ({total} bytes, sha256 verified)")
            return cached
        except Exception as exc:  # noqa: BLE001 - retry reported network errors
            last_error = exc
            part.unlink(missing_ok=True)
            if attempt < 3:
                print(f"  download attempt {attempt} failed for {label}: {exc}; retrying")
                time.sleep(attempt)
    raise RuntimeError(f"could not download {label}: {last_error}")


def extract_mihomo(archive: Path, destination: Path) -> None:
    total = 0
    with gzip.open(archive, "rb") as source, destination.open("wb") as out:
        while True:
            chunk = source.read(CHUNK)
            if not chunk:
                break
            total += len(chunk)
            if total > MAX_BINARY_BYTES:
                raise RuntimeError("extracted Mihomo binary exceeds the size limit")
            out.write(chunk)
    if total == 0:
        raise RuntimeError("Mihomo archive is empty")


def extract_singbox(archive: Path, destination: Path) -> None:
    with tarfile.open(archive, "r:gz") as tar:
        chosen = None
        for member in tar:
            if member.isfile() and Path(member.name).name == "sing-box":
                if member.size <= 0 or member.size > MAX_BINARY_BYTES:
                    raise RuntimeError("sing-box binary has an invalid size")
                chosen = member
                break
        if chosen is None:
            raise RuntimeError("sing-box archive does not contain a regular sing-box binary")
        source = tar.extractfile(chosen)
        if source is None:
            raise RuntimeError("cannot read the sing-box binary from the tar archive")
        with source, destination.open("wb") as out:
            total = 0
            while True:
                chunk = source.read(CHUNK)
                if not chunk:
                    break
                total += len(chunk)
                if total > MAX_BINARY_BYTES:
                    raise RuntimeError("extracted sing-box binary exceeds the size limit")
                out.write(chunk)
    if destination.stat().st_size == 0:
        raise RuntimeError("sing-box binary is empty")


def extract(core: str, archive: Path, destination: Path) -> None:
    if core == "mihomo":
        extract_mihomo(archive, destination)
    elif core == "sing-box":
        extract_singbox(archive, destination)
    else:
        raise RuntimeError(f"unsupported core in lockfile: {core}")


def staged_is_current(core_dir: Path, core: str, info: dict, asset: dict, binary: str) -> bool:
    meta_path = core_dir / "meta.json"
    binary_path = core_dir / binary
    if not meta_path.exists() or not binary_path.exists():
        return False
    try:
        meta = json.loads(meta_path.read_text(encoding="utf-8"))
    except Exception:
        return False
    return (
        meta.get("core") == core
        and meta.get("version") == info["version"]
        and meta.get("archive_sha256") == asset["sha256"]
        and meta.get("asset") == asset["name"]
        and meta.get("binary_sha256") == sha256_file(binary_path)
    )


def stage_core(out: Path, core: str, info: dict, asset: dict, arch: str, cache_dir: Path) -> None:
    binary = "mihomo" if core == "mihomo" else "sing-box"
    target = out / "cores" / core / info["version"]
    # The build output represents this lockfile only: remove other staged
    # versions of the same core so a rebuilt bundle never accumulates stale
    # cores after a version bump. Runtime installations are not affected.
    core_root = out / "cores" / core
    if core_root.is_dir():
        for old in core_root.iterdir():
            if old.is_dir() and old.name != info["version"] and not old.name.startswith("."):
                shutil.rmtree(old)
    if staged_is_current(target, core, info, asset, binary):
        print(f"  already staged: {core} {info['version']} ({arch})")
        return

    print(f"  preparing {core} {info['version']} for {arch}")
    archive = download_verified(asset["url"], asset["sha256"], cache_dir, asset["name"])

    parent = target.parent
    parent.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=".staging-", dir=str(parent)))
    try:
        binary_path = staging / binary
        extract(core, archive, binary_path)
        binary_path.chmod(0o755)
        binary_hash = sha256_file(binary_path)
        binary_size = binary_path.stat().st_size
        installed_at = time.strftime(
            "%Y-%m-%dT%H:%M:%SZ",
            time.gmtime(int(os.environ.get("SOURCE_DATE_EPOCH", str(int(time.time()))))),
        )
        meta = {
            "core": core,
            "version": info["version"],
            "binary_sha256": binary_hash,
            "archive_sha256": asset["sha256"],
            "asset": asset["name"],
            "installed_at": installed_at,
            "binary_size": binary_size,
        }
        meta_path = staging / "meta.json"
        meta_path.write_text(json.dumps(meta, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        meta_path.chmod(0o600)
        staging.chmod(0o700)

        if target.exists():
            shutil.rmtree(target)
        staging.replace(target)
        staging = None
        print(f"  staged {core} {info['version']}: {binary} ({binary_size} bytes), sha256 {binary_hash}")
    finally:
        if staging is not None:
            shutil.rmtree(staging, ignore_errors=True)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arch", required=True, choices=["amd64", "arm64"])
    parser.add_argument("--out", default=None, help="binary directory to stage cores into (default: dist/termclash-linux-ARCH)")
    parser.add_argument("--lock", default=str(DEFAULT_LOCK), help="pinned cores.lock.json")
    parser.add_argument("--cache-dir", default=str(DEFAULT_CACHE), help="download cache directory")
    args = parser.parse_args()

    lock = load_lock(Path(args.lock))
    out = Path(args.out) if args.out else ROOT / "dist" / f"termclash-linux-{args.arch}"
    out.mkdir(parents=True, exist_ok=True)
    cache_dir = Path(args.cache_dir)

    for core, info in lock["cores"].items():
        asset = info["assets"].get(args.arch)
        if not asset:
            raise SystemExit(f"lockfile has no {core} asset for {args.arch}")
        stage_core(out, core, info, asset, args.arch, cache_dir)
    print(f"Bundled cores for {args.arch} are ready under {out / 'cores'}")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        print("interrupted", file=sys.stderr)
        sys.exit(130)
    except Exception as exc:  # noqa: BLE001 - print a concise build-time error
        print(f"fetch-cores: error: {exc}", file=sys.stderr)
        sys.exit(1)
