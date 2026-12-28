import json
from pathlib import Path
import struct
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import release


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.version = self.root / "internal/buildinfo/VERSION"
        self.version.parent.mkdir(parents=True)
        self.version.write_text("1.0.0\n")
        self.changelog = self.root / "CHANGELOG.md"
        self.notes = "# Changes\n\n## Unreleased\n\n## 1.0.0 - 2026-12-29\n\n- First release.\n"
        self.changelog.write_text(self.notes)

    def test_version_and_tag(self):
        for value in ("0.1.0", "1.0.0", "2.0.0-rc.1", "1.2.3-0.a+build.01", "1.0.0+linux-x64"):
            with self.subTest(value=value):
                self.version.write_text(value + "\n")
                self.changelog.write_text(self.notes.replace("1.0.0", value) + "\n## 0.0.1 - 2026-01-01\n- Old.\n")
                self.assertEqual(release.release_notes(self.root, "v" + value), "- First release.")
        for value in ("v1.0.0", "1.0", "01.2.3", "1.0.0-01", "1.0.0+bad.", "1.2.65536", "1.0.0\nx"):
            self.version.write_text(value)
            with self.subTest(value=value), self.assertRaises(ValueError):
                release.version(self.root)
        self.version.write_text("1.0.0")
        self.changelog.write_text(self.notes)
        for tag in ("1.0.0", "v1.0.1", "v1.0.0-rc.1", "v1.0.0/other"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.release_notes(self.root, tag)

    def test_reject_unfinished_notes(self):
        for notes in (self.notes.replace("Unreleased", "Unreleased\n- Pending"),
                      self.notes.replace("1.0.0", "0.9.0"), self.notes.replace("12-29", "02-30"),
                      self.notes.replace("- First release.", ""), self.notes + self.notes):
            self.changelog.write_text(notes)
            with self.subTest(notes=notes), self.assertRaises(ValueError):
                release.release_notes(self.root, "v1.0.0")

    def test_linked_module_licenses(self):
        info = {"Path": "nv/cmd/nvwin", "Deps": [{"Path": "example.org/mod", "Version": "v1.0.0"}]}
        module = self.root / "module"
        (module / "sub").mkdir(parents=True)
        listing = f"example.org/mod@v1.0.0 {module}\n"
        with patch.object(release, "go", side_effect=[json.dumps(info), listing]):
            with self.assertRaisesRegex(ValueError, "missing license"):
                release.licenses("nv.exe", "amd64")
        (module / "sub/NOTICE.txt").write_text("Notice")
        with patch.object(release, "go", side_effect=[json.dumps(info), listing, str(self.root)]):
            files = release.licenses("nv.exe", "amd64")
        self.assertIn("licenses/example.org/mod@v1.0.0/sub/NOTICE.txt", files)

    def build(self, arch):
        exe, machine = {"amd64": ("nv.exe", 0x8664), "arm64": ("nv-arm64.exe", 0xAA64)}[arch]
        header = bytearray(128)
        header[:2] = b"MZ"
        struct.pack_into("<I", header, 60, 64)
        struct.pack_into("<4sH", header, 64, b"PE\0\0", machine)
        (self.root / exe).write_bytes(header)
        for name in ("LICENSE", "THIRD_PARTY_NOTICES.md", "README.md"):
            (self.root / name).write_text(name)
        docs = ["mod@v1.0.0/LICENSE", "go/LICENSE", "go/PATENTS", *release.RUNTIME_NOTICES[arch]]
        files = {"licenses/" + name: self.root / "LICENSE" for name in docs}
        with patch.object(release, "licenses", return_value=files), patch.object(release, "check_resources"):
            return release.package(self.root, arch)

    def test_archives_and_checksums(self):
        x64 = self.build("amd64")
        arm = self.build("arm64")
        with zipfile.ZipFile(arm) as archive:
            self.assertIn("nv.exe", archive.namelist())
            self.assertNotIn("nv-arm64.exe", archive.namelist())
        release.verify(x64.parent, "v1.0.0")
        arm.write_bytes(x64.read_bytes())
        with self.assertRaisesRegex(ValueError, "checksum"):
            release.verify(x64.parent, "v1.0.0")
        arm.with_suffix(".zip.sha256").write_text(f"{release.digest(arm)}  {arm.name}\n")
        with zipfile.ZipFile(arm) as archive, archive.open("nv.exe") as stream:
            with self.assertRaisesRegex(ValueError, "arm64"):
                release.check_machine(stream, "arm64")
        with self.assertRaisesRegex(ValueError, "incomplete package"):
            release.verify(x64.parent, "v1.0.0")
