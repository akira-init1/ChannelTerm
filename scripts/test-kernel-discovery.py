"""Exercise the packaged discovery CLI without a board, Host, or installed cross compiler."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


SCRIPT = (Path(__file__).resolve().parents[1] / ".agents" / "skills"
          / "cterm-kernel-debug" / "scripts" / "discover.py")


def elf(machine, bits, order):
    header = bytearray(64)
    header[:4] = b"\x7fELF"
    header[4] = 1 if bits == 32 else 2
    header[5] = 1 if order == "little" else 2
    header[18:20] = machine.to_bytes(2, order)
    return header


class DiscoveryTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name).resolve()
        self.root = self.base / "board build"
        self.root.mkdir()

    def run_cli(self, *args, status=0, **env):
        result = subprocess.run(
            [sys.executable, "-I", SCRIPT, *args], cwd=self.base,
            env={**os.environ, **env}, capture_output=True, timeout=20,
        )
        self.assertEqual(result.returncode, status, result.stderr)
        return json.loads(result.stdout) if status == 0 else result.stderr

    def test_inventory_and_mismatch(self):
        generated = self.root / "include/generated"
        generated.mkdir(parents=True)
        (generated / "utsrelease.h").write_text('#define UTS_RELEASE "6.6-test"\n')
        (self.root / "vmlinux").write_bytes(elf(40, 32, "little"))
        (self.root / "demo.ko").write_bytes(elf(183, 64, "big"))
        for name in ("System.map", ".config", "Module.symvers", "vmcore",
                     "a.dts", "b.dtsi", "c.dtb", "d.dtbo"):
            (self.root / name).touch()
        files = self.run_cli(self.root, "--arch", "arm")["files"]
        self.assertEqual(len(files), 11)
        self.assertEqual(files["utsrelease.h"][0]["release"], "6.6-test")
        self.assertEqual(files["vmlinux"][0]["bits"], 32)
        self.assertNotIn("id_matches", files["vmlinux"][0])
        self.assertTrue(files[".ko"][0]["arch_mismatch"])
        self.assertEqual(files[".ko"][0]["endian"], "big")

    def test_priority_overlap_limit_and_invalid_elf(self):
        other = self.root / "selected"
        other.mkdir()
        (other / "vmlinux").write_bytes(b"truncated")
        (self.root / "vmlinux").write_bytes(elf(243, 64, "little"))
        data = self.run_cli(other, self.root, "--limit", "1")
        self.assertIn("error", data["files"]["vmlinux"][0])
        self.assertEqual(data["omitted"], {"vmlinux": 1})
        files = self.run_cli(self.root, other)["files"]["vmlinux"]
        self.assertEqual(len(files), 2)
        self.assertEqual(files[0]["arch"], "riscv")

    def test_filter_before_limit_keeps_same_name_candidates(self):
        for i in range(50):
            (self.root / f"driver{i}.ko").touch()
        for board in ("first", "second"):
            directory = self.root / board
            directory.mkdir()
            (directory / "led-demo.ko").write_bytes(elf(40, 32, "little"))
        (self.root / "led-demo-extra.ko").touch()
        (self.root / "vmlinux").touch()
        data = self.run_cli(self.root, "--module", "led_demo")
        self.assertEqual(list(data["files"]), [".ko"])
        self.assertEqual(len(data["files"][".ko"]), 2)
        self.assertEqual(data["omitted"], {})
        limited = self.run_cli(self.root, "--module", "led-demo", "--limit", "1")
        self.assertEqual(limited["omitted"], {".ko": 1})
        self.assertEqual(self.run_cli(self.root, "--module", "led")["files"], {})

    def test_board_and_kind_filters(self):
        for name in ("a.dtb", "imx6ull-board.dts", "imx6ull.dtsi", "imx6ull.dtb",
                     "other.dtbo", "imx6ull-led.dtbo", "imx6ull.ko"):
            (self.root / name).touch()
        (self.root / "vmlinux").write_bytes(elf(183, 64, "little"))
        data = self.run_cli(self.root, "--board", "IMX6ULL", "--limit", "1")
        self.assertEqual(set(data["files"]), {".dts", ".dtsi", ".dtb", ".dtbo"})
        self.assertEqual(data["omitted"], {})
        self.assertTrue(data["files"][".dtb"][0]["path"].endswith("imx6ull.dtb"))
        images = self.run_cli(self.root, "--kind", "vmlinux", "--arch", "arm")["files"]
        self.assertEqual(list(images), ["vmlinux"])
        self.assertTrue(images["vmlinux"][0]["arch_mismatch"])
        self.assertEqual(len(self.run_cli(self.root, "--kind", "dtb")["files"][".dtb"]), 2)

    def test_no_implicit_root_or_unverified_comparison(self):
        for args in [(), (self.root.anchor,), (self.base / "missing",),
                     (self.root, "--module", " "), (self.root, "--board", ""),
                     (self.root, "--module", "led", "--kind", "ko"),
                     (self.root, "--limit", "0"), (self.root, "--build-id", "aabb"),
                     (self.root, "--readelf", "relative")]:
            with self.subTest(args=args):
                self.run_cli(*args, status=2)

    def test_links_and_nonregular_files(self):
        secret = self.base / "outside"
        secret.mkdir()
        (secret / "vmlinux").touch()
        try:
            (self.root / "other").symlink_to(secret, target_is_directory=True)
            (self.root / "test.ko").symlink_to(secret / "vmlinux")
        except OSError as exc:
            self.skipTest(str(exc))
        if hasattr(os, "mkfifo"):
            os.mkfifo(self.root / "vmlinux")
        self.assertFalse(self.run_cli(self.root)["files"])
        self.run_cli(self.root / "other", status=2)

    def test_tool_discovery_does_not_execute_path_entries(self):
        tool = self.root / ("board-readelf.exe" if os.name == "nt" else "board-readelf")
        tool.write_text("#!/bin/sh\ntouch unexpected\n")
        tool.chmod(0o755)
        (self.root / "vmlinux").write_bytes(elf(40, 32, "little"))
        data = self.run_cli(self.root, PATH=str(self.root), CROSS_COMPILE="board-")
        self.assertEqual(Path(data["tools"]["board-readelf"]), tool)
        self.assertFalse((self.base / "unexpected").exists())
        self.assertNotIn("build_id", data["files"]["vmlinux"][0])

    @unittest.skipUnless(sys.platform.startswith("linux") and shutil.which("gcc")
                         and shutil.which("readelf"), "requires Linux gcc and readelf")
    def test_real_elf_build_id_match_mismatch_and_missing(self):
        image = self.root / "vmlinux"
        tool = shutil.which("readelf")
        for expected in ("abcd1234", "ffeeabcd", None):
            flag = "--build-id=0x" + expected if expected else "--build-id=none"
            subprocess.run(["gcc", "-Wl," + flag, "-x", "c", "-", "-o", image],
                           input=b"int main(void) { return 0; }", check=True)
            before = hashlib.sha256(image.read_bytes()).digest()
            data = self.run_cli(self.root, "--readelf", tool, "--build-id", "ABCD1234")
            item = data["files"]["vmlinux"][0]
            if expected:
                self.assertEqual(item["id_matches"], expected == "abcd1234")
            else:
                self.assertIn("error", item)
                self.assertNotIn("id_matches", item)
            self.assertEqual(hashlib.sha256(image.read_bytes()).digest(), before)


if __name__ == "__main__":
    unittest.main()
