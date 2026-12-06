#!/usr/bin/env python3
"""Scrub Claude desktop session exports (the zip from the session menu's Export).

Usage:
    python3 -I ai-sessions/scrub_exports.py --out ai-sessions/exports \
        --redact 'Real Name=<kullanıcı>' ... session-export-*.zip
    python3 -I ai-sessions/scrub_exports.py --check --out ai-sessions/exports --redact ...

Each input zip is rewritten entry by entry, with the same names and order:
  * text entries (.jsonl, .json, .txt) get the same scrubbing as
    export_sessions.py (--redact terms, e-mail addresses outside the fixture
    allow-list, key and token shapes, claude.ai share links), and in addition
    every organisation id (`organizationUuid`) and hashed account id (`account`)
    found in any input is replaced wherever it appears;
  * every .jsonl line and every .json entry must still parse after scrubbing,
    otherwise the script stops;
  * other entries (screenshots) are copied unchanged; look at them yourself.

The output name is `NN-<slug>.zip`, matching the Markdown transcript of the same
session in ai-sessions/ (found through the session id in its header).
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from export_sessions import EMAIL_RE, SECRET_RES, SHARE_LINK_RE, Scrubber, email_ok  # noqa: E402

TEXT_SUFFIXES = (".jsonl", ".json", ".txt")
ID_FIELDS = re.compile(r'"(?:organizationUuid|account)"\s*:\s*"([^"]+)"')


def collect_ids(zips: list[Path]) -> set[str]:
    ids: set[str] = set()
    for z in zips:
        with zipfile.ZipFile(z) as zf:
            for info in zf.infolist():
                if info.filename.endswith(TEXT_SUFFIXES):
                    ids.update(ID_FIELDS.findall(zf.read(info).decode("utf-8", "replace")))
    return ids


def session_id(zf: zipfile.ZipFile) -> str:
    state = json.loads(zf.read("local-session-state.json"))
    return state["cliSessionId"]


def md_name_for(sid: str, md_dir: Path) -> str:
    for md in sorted(md_dir.glob("0*.md")):
        if f"`{sid}`" in md.read_text(encoding="utf-8")[:500]:
            return md.stem
    raise SystemExit(f"no Markdown transcript in {md_dir} for session {sid}")


def validate(name: str, text: str) -> None:
    if name.endswith(".jsonl"):
        for n, line in enumerate(text.splitlines(), 1):
            if line.strip():
                json.loads(line)  # raises with the position if scrubbing broke a line
    elif name.endswith(".json"):
        json.loads(text)


def scrub_zip(src: Path, dst: Path, scrub: Scrubber, ids: set[str]) -> None:
    with zipfile.ZipFile(src) as zin, zipfile.ZipFile(dst, "w", zipfile.ZIP_DEFLATED) as zout:
        for info in zin.infolist():
            data = zin.read(info)
            if info.filename.endswith(TEXT_SUFFIXES):
                text = data.decode("utf-8")
                for value in ids:
                    text = text.replace(value, "<redacted-id>")
                text = scrub(text)
                try:
                    validate(info.filename, text)
                except json.JSONDecodeError as err:
                    raise SystemExit(f"{src.name}:{info.filename}: invalid after scrubbing: {err}")
                data = text.encode("utf-8")
            out = zipfile.ZipInfo(info.filename, date_time=info.date_time)
            out.compress_type = zipfile.ZIP_DEFLATED
            zout.writestr(out, data)


def check(out_dir: Path, terms: list[str]) -> int:
    bad = 0
    zips = sorted(out_dir.glob("*.zip"))
    entries = 0
    for z in zips:
        with zipfile.ZipFile(z) as zf:
            for info in zf.infolist():
                if not info.filename.endswith(TEXT_SUFFIXES):
                    continue
                entries += 1
                text = zf.read(info).decode("utf-8", "replace")
                where = f"{z.name}:{info.filename}"
                bad_here = [m.group(0) for m in EMAIL_RE.finditer(text) if not email_ok(m.group(1))]
                bad_here += [m.group(0)[:12] + "…" for rx in SECRET_RES + [SHARE_LINK_RE] for m in rx.finditer(text)]
                bad_here += [f"redacted term #{i}" for i, t in enumerate(terms) if re.search(re.escape(t), text, re.I)]
                if ID_FIELDS.search(text.replace('"<redacted-id>"', '""')):
                    bad_here.append("organisation or account id")
                for item in bad_here:
                    print(f"{where}: {item}")
                bad += len(bad_here)
    for z in zips:
        print("scanned:", z.name)
    print(f"check: {len(zips)} zip(s), {entries} text entries:", "OK" if bad == 0 else f"{bad} finding(s)")
    return 1 if bad or not zips else 0


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("zips", nargs="*", type=Path)
    ap.add_argument("--out", type=Path, required=True)
    ap.add_argument("--md-dir", type=Path, default=Path(__file__).resolve().parent)
    ap.add_argument("--redact", action="append", default=[], help="TERM=REPLACEMENT (case-insensitive)")
    ap.add_argument("--check", action="store_true")
    args = ap.parse_args()

    pairs = [(t, r or "<redacted>") for t, _, r in (x.partition("=") for x in args.redact) if t]
    if args.check:
        return check(args.out, [p[0] for p in pairs])
    if not args.zips:
        ap.error("give the export zips to scrub")

    scrub = Scrubber(pairs)
    ids = collect_ids(args.zips)
    args.out.mkdir(parents=True, exist_ok=True)
    for src in args.zips:
        with zipfile.ZipFile(src) as zf:
            name = md_name_for(session_id(zf), args.md_dir)
        dst = args.out / f"{name}.zip"
        scrub_zip(src, dst, scrub, ids)
        print(f"{src.name} -> {dst} ({dst.stat().st_size // 1024} KiB)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
