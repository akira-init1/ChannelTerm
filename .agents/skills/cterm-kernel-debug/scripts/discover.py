"""Inventory local kernel artifacts and tool candidates. Never select a build by guesswork."""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys


NAMES = {"vmlinux", "System.map", "Module.symvers", ".config", "utsrelease.h", "vmcore"}
EXTENSIONS = (".ko", ".dts", ".dtsi", ".dtb", ".dtbo")
MACHINES = {40: "arm", 183: "arm64", 62: "x86_64", 243: "riscv"}
PREFIXES = {
    "arm": ("arm-linux-gnueabihf-", "arm-linux-gnueabi-"),
    "arm64": ("aarch64-linux-gnu-",),
    "riscv": ("riscv64-linux-gnu-",),
    "x86_64": ("x86_64-linux-gnu-",),
}


def find_tools(arch):
    """List paths only. An executable on PATH is not necessarily trusted or target-capable."""
    prefixes = list(PREFIXES[arch]) if arch else [p for group in PREFIXES.values() for p in group]
    prefixes.append("")
    cross = os.environ.get("CROSS_COMPILE")
    if cross:
        prefixes.insert(0, cross)
    names = ["dtc", "crash", "gdb-multiarch", "modinfo"]
    for prefix in prefixes:
        names.extend(prefix + tool for tool in ("gdb", "readelf", "addr2line", "objdump", "nm"))
    names.extend("llvm-" + tool for tool in ("readelf", "addr2line", "objdump", "nm"))
    found = {}
    for name in names:
        path = shutil.which(name)
        if path:
            found[name] = os.path.abspath(path)
    return found


def elf_header(path):
    with path.open("rb") as stream:
        header = stream.read(64)
    if (len(header) < 52 or header[:4] != b"\x7fELF" or header[4] not in (1, 2)
            or header[5] not in (1, 2) or (header[4] == 2 and len(header) < 64)):
        return {"error": "missing or invalid ELF header"}
    order = "little" if header[5] == 1 else "big"
    machine = int.from_bytes(header[18:20], order)
    return {"arch": MACHINES.get(machine, "unknown"), "machine": machine,
            "bits": header[4] * 32, "endian": order}


def build_id(tool, path):
    """Run only the caller-specified trusted tool on a candidate kernel ELF."""
    try:
        result = subprocess.run(
            [tool, "-n", path], env=dict(os.environ, LC_ALL="C"),
            stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            timeout=10, check=True,
        )
    except (OSError, subprocess.SubprocessError) as exc:
        return {"error": f"readelf failed: {exc}"}
    ids = set(re.findall(rb"Build ID:\s*([a-fA-F0-9]+)\b", result.stdout))
    if len(ids) != 1:
        return {"error": "no unique build ID"}
    return {"build_id": ids.pop().decode("ascii").lower()}


def describe(path, kind, args):
    item = {"path": str(path)}
    if kind == "utsrelease.h":
        with path.open("rb") as stream:
            match = re.search(rb'(?m)^\s*#define\s+UTS_RELEASE\s+"([^"\r\n]+)"', stream.read(4096))
        if match:
            item["release"] = match[1].decode("utf-8", errors="replace")
    if kind not in ("vmlinux", ".ko"):
        return item

    item.update(elf_header(path))
    if "error" in item:
        return item
    if args.arch and item["arch"] != args.arch:
        item["arch_mismatch"] = True
    if kind == "vmlinux" and args.readelf:
        item.update(build_id(args.readelf, path))
        if args.build_id and "build_id" in item:
            item["id_matches"] = item["build_id"] == args.build_id
    return item


def is_link(info):
    # Junctions and other Windows reparse points can escape a tree just like symlinks.
    return stat.S_ISLNK(info.st_mode) or bool(
        getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT
    )


def matches_filter(path, kind, args):
    # Filter before counting so unrelated drivers cannot consume a targeted search's limit.
    if args.module:
        return kind == ".ko" and path.stem.replace("-", "_") == args.module.replace("-", "_")
    if args.board:
        return kind in (".dts", ".dtsi", ".dtb", ".dtbo") and args.board.casefold() in path.stem.casefold()
    if args.kind:
        return kind == args.kind or kind == "." + args.kind
    return True


def inventory(args):
    files, omitted, errors = {}, {}, []
    seen = set()

    pending = list(reversed(args.roots))
    while pending:
        directory = pending.pop()
        if directory in seen:
            continue
        seen.add(directory)
        try:
            with os.scandir(directory) as entries:
                children = sorted(entries, key=lambda entry: entry.name)
        except OSError as exc:
            errors.append(str(exc))
            continue
        subdirs = []
        for entry in children:
            if entry.name in {".git", ".hg", ".svn", "node_modules", "__pycache__"}:
                continue
            try:
                if entry.is_dir(follow_symlinks=False):
                    if not is_link(entry.stat(follow_symlinks=False)):
                        subdirs.append(Path(entry.path))
                    continue
                path = Path(entry.path)
                kind = path.name if path.name in NAMES else path.suffix
                if kind not in NAMES and kind not in EXTENSIONS:
                    continue
                if not matches_filter(path, kind, args):
                    continue
                info = entry.stat(follow_symlinks=False)
                if is_link(info) or not stat.S_ISREG(info.st_mode):
                    continue
                group = files.setdefault(kind, [])
                if len(group) >= args.limit:
                    omitted[kind] = omitted.get(kind, 0) + 1
                    continue
                group.append(describe(path, kind, args))
            except OSError as exc:
                errors.append(str(exc))
        pending.extend(reversed(subdirs))

    return {"files": files, "omitted": omitted, "errors": errors, "tools": find_tools(args.arch)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("roots", nargs="+", type=Path, help="approved project or build directories in priority order")
    parser.add_argument("--arch", choices=PREFIXES, help="expected target architecture")
    parser.add_argument("--limit", type=int, default=50, help="maximum results per file kind")
    parser.add_argument("--readelf", type=Path, help="absolute trusted readelf path for vmlinux notes")
    parser.add_argument("--build-id", type=str.lower, help="expected kernel build ID in hexadecimal")
    filters = parser.add_mutually_exclusive_group()
    filters.add_argument("--module", help="exact module name without .ko (hyphens and underscores equivalent)")
    filters.add_argument("--board", help="case-insensitive filename fragment for device trees and overlays")
    filters.add_argument("--kind", choices=sorted(NAMES | {ext[1:] for ext in EXTENSIONS}),
                         help="only inventory this artifact type")
    args = parser.parse_args()
    if args.module is not None and not args.module.strip():
        parser.error("--module requires a module name")
    if args.board is not None and not args.board.strip():
        parser.error("--board requires a filename fragment")
    if args.limit < 1:
        parser.error("--limit must be positive")
    if args.build_id is not None and (not args.readelf or not re.fullmatch(r"(?:[0-9a-f]{2})+", args.build_id)):
        parser.error("--build-id requires --readelf and complete hex bytes")
    if args.readelf and (not args.readelf.is_absolute() or not args.readelf.is_file()
                         or not os.access(args.readelf, os.X_OK)):
        parser.error("--readelf must be an absolute path to a trusted executable")
    roots = []
    for path in args.roots:
        try:
            if is_link(path.lstat()):
                parser.error(f"provide the actual directory instead of a link: {path}")
            root = path.resolve(strict=True)
        except (OSError, RuntimeError) as exc:
            parser.error(str(exc))
        if (not root.is_dir() or root == root.parent or root == Path.home().resolve()
                or re.fullmatch(r"/mnt/[a-zA-Z]", root.as_posix())):
            parser.error(f"provide a specific project or build directory: {root}")
        roots.append(root)
    args.roots = roots
    data = inventory(args)
    print(json.dumps(data, indent=2))
    return 1 if data["errors"] else 0


if __name__ == "__main__":
    sys.exit(main())
