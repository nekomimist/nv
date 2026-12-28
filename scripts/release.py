"""Validate NV release metadata and package the two native Windows builds."""

import argparse
from datetime import date
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]
NUMBER = r"(?:0|[1-9][0-9]*)"
PRE = rf"(?:{NUMBER}|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)"
SEMVER = re.compile(
    rf"({NUMBER})\.({NUMBER})\.({NUMBER})"
    rf"(?:-{PRE}(?:\.{PRE})*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?"
)
WINDOWS = {"amd64": ("nv.exe", 0x8664), "arm64": ("nv-arm64.exe", 0xAA64)}
DOCUMENTS = ("LICENSE", "THIRD_PARTY_NOTICES.md", "README.md", "CHANGELOG.md")
NOTICE = re.compile(r"^(licen[cs]e|copying|notice|copyright|authors|patents)(?:$|[._-])", re.I)
RUNTIME_NOTICES = {
    "amd64": ("mingw-w64-common/copyright", "gcc-mingw-w64-x86-64-win32/copyright"),
    "arm64": ("zig/LICENSE", "zig/lib/libc/mingw/COPYING", "zig/lib/libcxx/LICENSE.TXT",
              "zig/lib/libcxxabi/LICENSE.TXT", "zig/lib/libunwind/LICENSE.TXT"),
}


def version(root):
    value = (root / "internal/buildinfo/VERSION").read_text().strip()
    match = SEMVER.fullmatch(value)
    if not match or any(int(part) > 65535 for part in match.groups()):
        raise ValueError(f"invalid SemVer or Windows version component: {value!r}")
    return value


def release_notes(root, tag):
    value = version(root)
    if tag != "v" + value:
        raise ValueError(f"tag {tag!r} must match v{value}")
    sections = re.split(r"^## (.+)$", (root / "CHANGELOG.md").read_text(encoding="utf-8"), flags=re.M)
    if len(sections) < 5 or sections[1] != "Unreleased" or sections[2].strip():
        raise ValueError("move Unreleased entries into a dated release section before tagging")
    heading = re.fullmatch(rf"{re.escape(value)} - ([0-9]{{4}}-[0-9]{{2}}-[0-9]{{2}})", sections[3])
    if not heading or not sections[4].strip() or any(h.startswith(value + " - ") for h in sections[5::2]):
        raise ValueError(f"expected a single, nonempty {value} release at the top of CHANGELOG.md")
    date.fromisoformat(heading[1])
    return sections[4].strip()


def go(*args):
    return subprocess.check_output(["go", *args], cwd=ROOT, text=True)


def licenses(binary, arch):
    # Identify the modules actually linked into this frontend, including their
    # exact versions. A different checkout must not silently supply notices.
    info = json.loads(go("version", "-m", "-json", binary))
    if info["Path"] != "nv/cmd/nvwin" or any("Replace" in dep for dep in info["Deps"]):
        raise ValueError("expected the native Windows viewer without module replacements")
    modules = go("list", "-m", "-f", "{{.Path}}@{{.Version}} {{.Dir}}",
                 *(dep["Path"] for dep in info["Deps"]))
    dirs = dict(line.split(" ", 1) for line in modules.splitlines())
    files = {}
    for dep in info["Deps"]:
        name = f"{dep['Path']}@{dep['Version']}"
        if not dirs.get(name):
            raise ValueError(f"missing module source for {name}")
        folder = Path(dirs[name])
        notices = [p for p in folder.rglob("*") if p.is_file() and NOTICE.match(p.name) and p.suffix != ".go"]
        if not notices:
            raise ValueError(f"missing license for {name}")
        for path in notices:
            files[f"licenses/{name}/{path.relative_to(folder).as_posix()}"] = path

    goroot = Path(os.environ.get("NV_GO_LICENSE_DIR") or go("env", "GOROOT").strip())
    for name in ("LICENSE", "PATENTS"):
        files["licenses/go/" + name] = goroot / name
    if arch == "arm64":
        zig = shutil.which(os.environ.get("WINDOWS_ZIG", "zig"))
        if not zig:
            raise ValueError("missing Zig toolchain for ARM64 notices")
        runtime = Path(zig).resolve().parent
    else:
        runtime = Path("/usr/share/doc")
    for name in RUNTIME_NOTICES[arch]:
        files["licenses/" + name] = runtime / name.removeprefix("zig/")
    return files


def check_machine(stream, arch):
    if stream.read(2) != b"MZ":
        raise ValueError("missing Windows executable")
    stream.seek(0x3C)
    stream.seek(int.from_bytes(stream.read(4), "little"))
    if stream.read(6) != struct.pack("<4sH", b"PE\0\0", WINDOWS[arch][1]):
        raise ValueError(f"expected a Windows {arch} executable")


def check_resources(binary, value):
    with tempfile.TemporaryDirectory() as folder:
        subprocess.run(["go-winres", "extract", "--dir", folder, binary], check=True)
        resources = json.loads((Path(folder) / "winres.json").read_text())
    entry = resources["RT_VERSION"]["#1"]["0409"]
    info = entry["info"]["0409"]
    numeric = re.split(r"[-+]", value, maxsplit=1)[0] + ".0"
    if (info["FileVersion"] != value or info["ProductVersion"] != value
            or entry["fixed"]["file_version"] != numeric or entry["fixed"]["product_version"] != numeric):
        raise ValueError(f"{binary.name} does not match VERSION ({value})")


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def package(root, arch):
    value = version(root)
    binary = root / WINDOWS[arch][0]
    with binary.open("rb") as stream:
        check_machine(stream, arch)
    check_resources(binary, value)
    files = {"nv.exe": binary, **licenses(binary, arch)}
    files.update({name: root / name for name in DOCUMENTS})
    for file in files.values():
        if not file.is_file() or not file.stat().st_size:
            raise ValueError(f"missing or empty file: {file}")
    path = root / "dist" / f"nv-v{value}-windows-{arch}.zip"
    path.parent.mkdir(exist_ok=True)
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED, strict_timestamps=False) as archive:
        for name, file in sorted(files.items()):
            archive.write(file, name)
    path.with_suffix(".zip.sha256").write_text(f"{digest(path)}  {path.name}\n")
    return path


def verify(directory, tag):
    if not tag.startswith("v") or not SEMVER.fullmatch(tag[1:]):
        raise ValueError(f"invalid release tag: {tag!r}")
    for arch in WINDOWS:
        path = directory / f"nv-{tag}-windows-{arch}.zip"
        if path.with_suffix(".zip.sha256").read_text() != f"{digest(path)}  {path.name}\n":
            raise ValueError(f"invalid checksum for {path.name}")
        with zipfile.ZipFile(path) as archive:
            names = set(archive.namelist())
            required = {"nv.exe", *DOCUMENTS, "licenses/go/LICENSE", "licenses/go/PATENTS"}
            required.update("licenses/" + name for name in RUNTIME_NOTICES[arch])
            if (len(names) != len(archive.namelist()) or not required <= names
                    or any(not archive.getinfo(name).file_size for name in names) or archive.testzip()):
                raise ValueError(f"incomplete package: {path.name}")
            with archive.open("nv.exe") as stream:
                check_machine(stream, arch)
            if not any(name.startswith("licenses/") and "@" in name for name in names):
                raise ValueError(f"missing module licenses: {path.name}")
        print(f"{path.name}: OK")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("check").add_argument("tag")
    commands.add_parser("package").add_argument("arch", choices=WINDOWS)
    verify_args = commands.add_parser("verify")
    verify_args.add_argument("tag")
    verify_args.add_argument("directory", type=Path)
    args = parser.parse_args()
    if args.command == "check":
        print(release_notes(ROOT, args.tag))
    elif args.command == "package":
        print(package(ROOT, args.arch))
    else:
        verify(args.directory, args.tag)
