#!/usr/bin/env python3
"""Build source-tagged pure Go CLI archives; no test assets or fonts."""
import argparse
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parent.parent
PLATFORMS = [(os_name, arch) for os_name in ("linux", "darwin", "windows") for arch in ("amd64", "arm64")]


def output(args, env=None):
    return subprocess.check_output(args, cwd=ROOT, env=env, text=True).strip()


def licenses(go, env):
    records = output([go, "list", "-deps", "-f", "{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}", "./cmd/gofig"], env)
    files = {}
    for record in sorted(set(records.splitlines())):
        if not record:
            continue
        module, version, directory = record.split("|", 2)
        if module == "github.com/godeps/gofig":
            continue
        if not directory:
            raise RuntimeError(f"missing module source directory: {module}")
        root = Path(directory)
        found = False
        for path in sorted(root.iterdir()):
            if path.is_file() and not path.is_symlink() and path.name.upper().startswith(("LICENSE", "COPYING", "NOTICE", "PATENTS")):
                files[f"licenses/go/{module}@{version}/{path.name}"] = path.read_bytes()
                found = True
        if not found:
            raise RuntimeError(f"no distribution notice found for {module}@{version}")
    return files


def package(destination, files, executable):
    if destination.suffix == ".zip":
        with zipfile.ZipFile(destination, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
            for name, data in sorted(files.items()):
                entry = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
                entry.create_system = 3
                entry.external_attr = (0o100755 if name == executable else 0o100644) << 16
                archive.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    else:
        with destination.open("wb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as zipped, tarfile.open(fileobj=zipped, mode="w|", format=tarfile.PAX_FORMAT) as archive:
            for name, data in sorted(files.items()):
                entry = tarfile.TarInfo(name)
                entry.size = len(data)
                entry.mode = 0o755 if name == executable else 0o644
                entry.mtime = 0
                archive.addfile(entry, io.BytesIO(data))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--go", default="go")
    args = parser.parse_args()
    if not re.fullmatch(r"v\d+\.\d+\.\d+", args.version):
        parser.error("expected a stable semantic version tag")
    if output(["git", "describe", "--exact-match", "--tags", "HEAD"]) != args.version:
        raise SystemExit("checkout must match the requested tag")
    if output(["git", "status", "--porcelain"]):
        raise SystemExit("release checkout must be clean")
    args.output.mkdir(parents=True, exist_ok=True)
    if any(args.output.iterdir()):
        raise SystemExit("release output directory must be empty")
    env = dict(os.environ, GOWORK="off", CGO_ENABLED="0")
    subprocess.run([args.go, "mod", "verify"], cwd=ROOT, env=env, check=True)
    notices = {
        "README.md": (ROOT / "README.md").read_bytes(),
        "LICENSE": (ROOT / "LICENSE").read_bytes(),
        "THIRD_PARTY_NOTICES.md": (ROOT / "THIRD_PARTY_NOTICES.md").read_bytes(),
        "NOTICE-KIWI.txt": (ROOT / "NOTICE-KIWI.txt").read_bytes(),
    }
    for path in sorted((ROOT / "LICENSES").glob("*")):
        if path.is_file() and not path.is_symlink():
            notices[f"licenses/{path.name}"] = path.read_bytes()
    go_root = Path(output([args.go, "env", "GOROOT"], env))
    for name in ("LICENSE", "PATENTS"):
        path = go_root / name
        if path.is_file():
            notices[f"licenses/go-runtime/{name}"] = path.read_bytes()
    built = []
    with tempfile.TemporaryDirectory(prefix="gofig-release-") as temp:
        for os_name, arch in PLATFORMS:
            platform_env = dict(env, GOOS=os_name, GOARCH=arch)
            platform_notices = dict(notices)
            platform_notices.update(licenses(args.go, platform_env))
            executable = "gofig.exe" if os_name == "windows" else "gofig"
            binary = Path(temp) / executable
            subprocess.run([args.go, "build", "-trimpath", "-buildvcs=true", "-ldflags=-s -w", "-o", str(binary), "./cmd/gofig"], cwd=ROOT, env=platform_env, check=True)
            name = f"gofig-{args.version}-{os_name}-{arch}" + (".zip" if os_name == "windows" else ".tar.gz")
            destination = args.output / name
            package(destination, dict(platform_notices, **{executable: binary.read_bytes()}), executable)
            built.append(destination)
            print(f"built {name}", flush=True)
    (args.output / "SHA256SUMS").write_text("".join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n" for p in sorted(built)), encoding="utf-8")


if __name__ == "__main__":
    main()
