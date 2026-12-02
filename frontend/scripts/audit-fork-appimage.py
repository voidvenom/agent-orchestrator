#!/usr/bin/env python3
"""Check the extracted fork AppImage without printing sensitive matches."""

import argparse
import bisect
import json
import mmap
import re
import struct
from collections import Counter
from pathlib import Path


PRIVATE_NAME = re.compile(
    r"(?:^|/)(?:\.ao|\.all-in-one|\.ssh|\.gnupg|\.git|\.env(?:\.[^/]+)?|"
    r"oauth-client\.local\.json|state\.antigravity\.json|Cookies|Login Data|Local State|"
    r"[^/]+\.(?:sqlite3?|p12|pfx))(?=/|$)", re.IGNORECASE,
)
PRIVATE_KEY = re.compile(
    rb"-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----\r?\n"
    rb"(?:[A-Za-z0-9+/=]+\r?\n)+-----END (?:[A-Z]+ )?PRIVATE KEY-----"
)
TOKEN = re.compile(
    rb"(?<![A-Za-z0-9_])(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,}|"
    rb"AIza[A-Za-z0-9_-]{35}|sk-(?:proj-|ant-api\d\d-)[A-Za-z0-9_-]{35,}|"
    rb"ya29\.[A-Za-z0-9_-]{25,})(?![A-Za-z0-9_-])"
)
# Vite inlines WASM as base64. AGFzbQ is the prefix of its \0asm magic;
# credential-shaped substrings inside these encoded bytes are not tokens.
WASM_BASE64 = re.compile(rb"(?:data:application/(?:wasm|octet-stream);base64,)?AGFzbQ[A-Za-z0-9+/]{1000,}={0,2}")


def asar_members(data):
    if len(data) < 16:
        raise ValueError("truncated ASAR")
    length = struct.unpack_from("<I", data, 12)[0]
    if not 0 < length <= len(data) - 16:
        raise ValueError("invalid ASAR header length")
    stack = [("", json.loads(data[16:16 + length])["files"])]
    while stack:
        prefix, nodes = stack.pop()
        for name, node in nodes.items():
            member = prefix + name
            yield member
            if "files" in node:
                stack.append((member + "/", node["files"]))


def scan(root, deny_prefixes):
    findings = Counter()
    count = 0
    for entry in root.rglob("*"):
        if PRIVATE_NAME.search(entry.relative_to(root).as_posix()):
            findings["private filename"] += 1
        if entry.is_symlink() or not entry.is_file():
            continue
        count += 1
        if not entry.stat().st_size:
            continue
        with entry.open("rb") as handle, mmap.mmap(handle.fileno(), 0, access=mmap.ACCESS_READ) as data:
            if any(data.find(prefix) >= 0 for prefix in deny_prefixes):
                findings["local path"] += 1
            if PRIVATE_KEY.search(data):
                findings["private key block"] += 1
            matches = list(TOKEN.finditer(data))
            if matches and entry.suffix in {".js", ".mjs", ".asar"}:
                spans = [match.span() for match in WASM_BASE64.finditer(data)]
                starts = [start for start, _ in spans]
                for match in matches:
                    index = bisect.bisect_right(starts, match.start()) - 1
                    if index < 0 or match.end() > spans[index][1]:
                        findings["credential-shaped string"] += 1
            else:
                findings["credential-shaped string"] += len(matches)
            if entry.suffix == ".asar":
                findings["private ASAR filename"] += sum(bool(PRIVATE_NAME.search(member)) for member in asar_members(data))
    return count, {category: total for category, total in findings.items() if total}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("--deny-prefix", action="append", default=[])
    args = parser.parse_args()
    if not (args.root / "resources" / "app.asar").is_file():
        parser.error("expected an extracted AppImage with resources/app.asar")
    count, findings = scan(args.root, [prefix.encode() for prefix in args.deny_prefix if prefix])
    print(json.dumps({"files_scanned": count, "findings": findings}, sort_keys=True))
    return int(bool(findings))


if __name__ == "__main__":
    raise SystemExit(main())
