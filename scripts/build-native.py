#!/usr/bin/env python3
"""Build the Go canvas worker with the pinned native rendering dependencies."""

import argparse
import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tarfile
import tempfile
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parent.parent
SKIA = "m145-f2bc5d570a"
SKIA_ASSETS = {
    "x86_64": ("x64", "bd1f3dd1886dabbdf3d28c536ae096f88740fadbc0e10f33768f7549448bfc55"),
    "aarch64": ("arm64", "d40927c1ad976fd373f01d89339bf0882fc35597dfdd30af71895bf2e41d3422"),
}
YOGA = "d96884e7105fdef998a64a89f1d3cf775eb38efd"
YOGA_SHA256 = "e2a689c76fc034497fdcf37788d24fbc6a87799d1e3781544b66e791b7d0b0e3"


def check_file(path, expected):
    with path.open("rb") as stream:
        actual = hashlib.file_digest(stream, "sha256").hexdigest()
    if actual != expected:
        raise SystemExit(f"Native dependency SHA-256 mismatch: {path.name}")


def download(path, url, expected):
    if path.is_file():
        check_file(path, expected)
        return
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        temporary = Path(stream.name)
        try:
            with urllib.request.urlopen(url, timeout=120) as response:
                shutil.copyfileobj(response, stream)
            stream.flush()
            check_file(temporary, expected)
            temporary.replace(path)
        finally:
            temporary.unlink(missing_ok=True)


def extract_once(archive, target):
    if target.is_dir():
        return
    temporary = Path(tempfile.mkdtemp(dir=target.parent, prefix=target.name + "-"))
    try:
        if archive.suffix == ".zip":
            with zipfile.ZipFile(archive) as source:
                source.extractall(temporary)
            temporary.replace(target)
        else:
            with tarfile.open(archive) as source:
                source.extractall(temporary, filter="data")
            unpacked = temporary / f"yoga-{YOGA}"
            unpacked.replace(target)
    finally:
        if temporary.exists():
            shutil.rmtree(temporary)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--deps", type=Path, default=ROOT / ".local/fig-native")
    parser.add_argument("--go", default="go")
    parser.add_argument("--ldflags", default="-s -w")
    parser.add_argument("--cmake", default="/usr/bin/cmake")
    parser.add_argument("--cc", default="/usr/bin/gcc")
    parser.add_argument("--cxx", default="/usr/bin/g++")
    parser.add_argument("--test-font", type=Path)
    parser.add_argument("--race", action="store_true")
    parser.add_argument("--target",choices=("canvas","cli"),default="canvas")
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    arch = SKIA_ASSETS.get(platform.machine())
    if platform.system() != "Linux" or arch is None:
        parser.error("native worker builds target Linux amd64 or arm64")
    if args.race and args.test_font is None:
        parser.error("--race requires --test-font")
    if args.test_font is not None and not args.test_font.is_file():
        parser.error("--test-font must point to a local font")
    dep_dir = args.deps.resolve()
    dep_dir.mkdir(parents=True, exist_ok=True)
    if any(character.isspace() for character in str(dep_dir)):
        parser.error("--deps must be a path without whitespace")

    platform_name, skia_digest = arch
    skia_filename = f"Skia-{SKIA}-linux-Release-{platform_name}.zip"
    skia_archive = dep_dir / skia_filename
    skia_source = dep_dir / f"skia-{SKIA}-{platform_name}"
    if not skia_source.is_dir():
        download(skia_archive, f"https://github.com/HumbleUI/SkiaBuild/releases/download/{SKIA}/{skia_filename}", skia_digest)
        extract_once(skia_archive, skia_source)

    yoga_archive = dep_dir / f"yoga-{YOGA}.tar.gz"
    yoga_source = dep_dir / f"yoga-{YOGA}"
    yoga_build = dep_dir / f"yoga-{YOGA}-{platform_name}-release"
    if not yoga_source.is_dir():
        download(yoga_archive, f"https://codeload.github.com/open-pencil/yoga/tar.gz/{YOGA}", YOGA_SHA256)
        extract_once(yoga_archive, yoga_source)
    if not (yoga_build / "libyogacore.a").is_file():
        subprocess.run([
            args.cmake, "-S", yoga_source / "yoga", "-B", yoga_build, "-DCMAKE_BUILD_TYPE=Release",
            f"-DCMAKE_C_COMPILER={args.cc}", f"-DCMAKE_CXX_COMPILER={args.cxx}",
        ], check=True)
        subprocess.run([args.cmake, "--build", yoga_build, "--parallel", "4"], check=True)

    archives = sorted((skia_source / f"out/Release-{platform_name}").glob("*.a"))
    archives.append(yoga_build / "libyogacore.a")
    env = os.environ.copy()
    env.update({
        "CC": args.cc, "CXX": args.cxx, "CGO_ENABLED": "1",
        "CGO_CXXFLAGS": f"-I{skia_source} -I{yoga_source} -Wno-attributes",
        "CGO_LDFLAGS": " ".join([
            "-Wl,--start-group", *map(str, archives), "-Wl,--end-group",
            "-lstdc++", "-lfontconfig", "-ldl", "-lm",
        ]),
    })
    if args.test_font is not None:
        env["GOFIG_TEST_FONT"] = str(args.test_font.resolve())
        go_command = [args.go, "test", "-tags", "gofig_native", "-count=1"]
        if args.race:
            go_command.append("-race")
        go_command += ["./..."]
    else:
        destination = (args.output or ROOT / ("bin/gofig" if args.target=="cli" else "bin/gofig-canvas")).resolve()
        destination.parent.mkdir(parents=True, exist_ok=True)
        go_command = [
            args.go, "build", "-trimpath", "-tags", "gofig_native", "-ldflags=" + args.ldflags,
            "-o", destination, "./cmd/gofig" if args.target=="cli" else "./cmd/gofig-canvas",
        ]
    subprocess.run(go_command, cwd=ROOT, env=env, check=True)


if __name__ == "__main__":
    main()
