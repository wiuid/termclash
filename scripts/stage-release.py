"""Refresh only the generated files of the adjacent deployment directory."""
import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent.parent
DEPLOY = ROOT.parent


def main():
    arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
    version = (ROOT / "VERSION").read_text().strip()
    base = f"termclash-{version}-linux-{arch}"
    archive = ROOT / "dist" / (base + ".tar.gz")
    hashes = dict(line.split()[::-1] for line in (ROOT / "dist/SHA256SUMS").read_text().splitlines())
    if hashlib.sha256(archive.read_bytes()).hexdigest() != hashes[archive.name]:
        raise SystemExit("Archive checksum mismatch")
    if not (DEPLOY / "SHA256SUMS").is_file() or ROOT.name != "dev":
        raise SystemExit("Expected an existing TermClash deployment with an adjacent dev tree")
    with tempfile.TemporaryDirectory(dir=DEPLOY) as tmp:
        stage = Path(tmp)
        entries = []
        with tarfile.open(archive, "r:gz") as bundle:
            for member in bundle:
                if member.isdir():
                    continue
                name = Path(member.name).relative_to(base)
                if (not member.isfile() or ".." in name.parts or
                        (name.parts[0] not in ("licenses", "cores") and str(name) not in
                         ("termclash", "termclashd", "README.md", "LICENSE", "NOTICE",
                          "THIRD_PARTY_NOTICES.md", "install.sh", "SHA256SUMS"))):
                    raise SystemExit("Unexpected archive entry")
                dst = stage / name
                dst.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                with bundle.extractfile(member) as src, dst.open("xb") as out:
                    shutil.copyfileobj(src, out)
                dst.chmod(member.mode & 0o755)
                entries.append(name)
        verify = ["sha256sum", "--quiet", "--strict", "-c", "SHA256SUMS"]
        subprocess.run(verify, cwd=stage, check=True)
        subprocess.run(["bash", "install.sh", "--dry-run"], cwd=stage, check=True)
        old = Path(tempfile.mkdtemp(prefix="previous-", dir=ROOT / "dist"))
        changed = []
        try:
            for name in sorted(entries, key=lambda n: n.name == "SHA256SUMS"):
                dst = DEPLOY / name
                if dst.is_symlink() or dst.resolve() != dst:
                    raise ValueError("Refusing symlink in deployment")
                src = stage / name
                if dst.exists():
                    if dst.read_bytes() == src.read_bytes() and dst.stat().st_mode == src.stat().st_mode:
                        continue
                    (old / name).parent.mkdir(parents=True, exist_ok=True)
                    shutil.copy2(dst, old / name)
                dst.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                os.replace(src, dst)
                changed.append(name)
            subprocess.run(verify, cwd=DEPLOY, check=True)
        except BaseException:
            for name in reversed(changed):
                if (old / name).exists():
                    os.replace(old / name, DEPLOY / name)
                else:
                    (DEPLOY / name).unlink()
            raise
        print(f"Updated {len(changed)} files. Previous copies: {old}")


if __name__ == "__main__":
    main()
