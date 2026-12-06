#!/usr/bin/env python3
"""Convert Claude Code session transcripts (JSONL) into scrubbed Markdown.

Usage:
    python3 -I ai-sessions/export_sessions.py \
        --src ~/.claude/projects/<project-dir> --out ai-sessions \
        --redact 'Real Name=<kullanıcı>' --redact 'login=<user>' ...

What is kept: the user's prompts, the assistant's visible text, every tool call
(name and input) and every tool result, context-compaction summaries and
background notifications, in the original order. Tool inputs (commands,
written files, edits) are kept whole; long tool results are shortened (the
limit is printed in each file's header).

What is dropped: system prompts, tool listings and other harness attachments
(environment, account and organisation identifiers, injected
<system-reminder> blocks) and thinking blocks (they are stored only as
encrypted signatures with empty text, so there is nothing to export).

What is scrubbed (in every exported string):
  * every term given with --redact (personal names, logins, paths); the
    real values are passed on the command line and never written to the repo;
  * every e-mail address whose domain is not on ALLOWED_EMAIL_DOMAINS (those
    are fake addresses from tests and fixtures);
  * API-key and token shapes (Anthropic, GitHub, OpenAI, Slack, AWS, Bearer);
  * claude.ai artifact share links and their sandbox-frame URLs.

--check scans the output directory for the same patterns plus the --redact
terms and exits non-zero if anything is left.
"""

from __future__ import annotations

import argparse
import datetime as dt
import json
import re
import sys
from pathlib import Path

TOOL_RESULT_LIMIT = 2500
NOTE_LIMIT = 6000

# Fake addresses that appear in tests, fixtures and examples.
ALLOWED_EMAIL_DOMAINS = {
    "example.com", "example.net", "example.org", "anthropic.com",
    "sirket.com", "baska.com", "evil.net", "x.com", "b.co",
}

EMAIL_RE = re.compile(r"[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,})")
SECRET_RES = [
    # Anthropic keys; the one literal fake key used by internal/config tests is kept.
    re.compile(r"sk-ant-(?!secret-value\b)[A-Za-z0-9_-]{8,}"),
    re.compile(r"\bsk-[A-Za-z0-9]{20,}"),
    re.compile(r"\bgh[pousr]_[A-Za-z0-9]{20,}"),
    re.compile(r"\bgithub_pat_[A-Za-z0-9_]{20,}"),
    re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}"),
    re.compile(r"\bAKIA[0-9A-Z]{16}\b"),
    re.compile(r"Bearer\s+[A-Za-z0-9._~+/=-]{20,}"),
    re.compile(r"ANTHROPIC_API_KEY[ \t]*[=:][ \t]*(?![\"'$<])[^\s\"'\\]{8,}"),
]
# Share links (claude.ai artifacts and their sandbox frames) work as access
# tokens for whoever holds them.
SHARE_LINK_RE = re.compile(r"https?://(?:claude\.ai/artifact/|[A-Za-z0-9-]+\.frame\.claudeusercontent\.com/)[^\s)`\"'<>]*")
SYSTEM_REMINDER_RE = re.compile(r"<system-reminder>.*?</system-reminder>\s*", re.S)


def email_ok(domain: str) -> bool:
    domain = domain.lower()
    return any(domain == d or domain.endswith("." + d) for d in ALLOWED_EMAIL_DOMAINS)


class Scrubber:
    def __init__(self, pairs: list[tuple[str, str]]):
        # Longest first, so "Name Surname" wins over "Name".
        self.pairs = sorted(pairs, key=lambda p: -len(p[0]))

    def __call__(self, text: str) -> str:
        # E-mail addresses first: a redacted term inside an address would
        # otherwise break the address pattern and leave the rest behind.
        text = EMAIL_RE.sub(lambda m: m.group(0) if email_ok(m.group(1)) else "<redacted-email>", text)
        for old, new in self.pairs:
            text = re.sub(re.escape(old), new, text, flags=re.I)
        for rx in SECRET_RES:
            text = rx.sub("<redacted-secret>", text)
        text = SHARE_LINK_RE.sub("<redacted-share-link>", text)
        return text


def short(text: str, limit: int) -> str:
    if len(text) <= limit:
        return text
    return text[:limit] + f"\n… [{len(text) - limit} characters omitted]"


def fence(text: str, lang: str = "") -> str:
    ticks = "```"
    while ticks in text:
        ticks += "`"
    return f"{ticks}{lang}\n{text}\n{ticks}"


def result_text(content) -> str:
    if isinstance(content, str):
        return content
    parts = []
    for item in content or []:
        if item.get("type") == "text":
            parts.append(item.get("text", ""))
        else:
            parts.append(f"[{item.get('type')}]")
    return "\n".join(parts)


def render(path: Path, title: str, scrub: Scrubber) -> tuple[str, str, int]:
    out: list[str] = []
    first_ts = last_ts = None
    turns = 0
    for line in path.read_text(encoding="utf-8").splitlines():
        try:
            rec = json.loads(line)
        except json.JSONDecodeError:
            continue
        kind = rec.get("type")
        ts = rec.get("timestamp")
        if ts:
            first_ts = first_ts or ts
            last_ts = ts
        stamp = ts[:19].replace("T", " ") + " UTC" if ts else ""

        if kind == "user":
            content = rec["message"]["content"]
            if isinstance(content, str):
                text = SYSTEM_REMINDER_RE.sub("", content).strip()
                if not text:
                    continue
                if rec.get("isCompactSummary"):
                    out.append(f"### Bağlam özeti (oturum sıkıştırıldı) · {stamp}\n\n{fence(short(text, NOTE_LIMIT))}\n")
                elif rec.get("isMeta"):
                    out.append(f"*Meta · {stamp}:* {short(text, 500)}\n")
                else:
                    turns += 1
                    out.append(f"## Kullanıcı · {stamp}\n\n{text}\n")
                continue
            for item in content:
                t = item.get("type")
                if t == "text":
                    text = SYSTEM_REMINDER_RE.sub("", item.get("text", "")).strip()
                    if text:
                        turns += 1
                        out.append(f"## Kullanıcı · {stamp}\n\n{text}\n")
                elif t == "tool_result":
                    text = SYSTEM_REMINDER_RE.sub("", result_text(item.get("content"))).strip()
                    label = "Araç sonucu (hata)" if item.get("is_error") else "Araç sonucu"
                    out.append(f"<details><summary>{label}</summary>\n\n{fence(short(text, TOOL_RESULT_LIMIT))}\n\n</details>\n")
                elif t == "image":
                    out.append("*[görsel]*\n")
        elif kind == "assistant":
            for item in rec["message"].get("content", []):
                t = item.get("type")
                if t == "text" and item.get("text", "").strip():
                    out.append(f"### Claude · {stamp}\n\n{item['text'].strip()}\n")
                elif t == "tool_use":
                    inp = json.dumps(item.get("input"), ensure_ascii=False, indent=1)
                    out.append(f"**Araç çağrısı:** `{item.get('name')}`\n\n{fence(inp, 'json')}\n")
        elif kind == "attachment":
            att = rec.get("attachment", {})
            if att.get("type") == "queued_command":
                text = SYSTEM_REMINDER_RE.sub("", str(att.get("prompt", ""))).strip()
                out.append(f"*Bildirim · {stamp}:*\n\n{fence(short(text, NOTE_LIMIT))}\n")
        elif kind == "system" and rec.get("subtype") == "compact_boundary":
            out.append(f"---\n*{stamp}: bağlam sıkıştırıldı (compact).*\n\n---\n")

    header = (
        f"# {title}\n\n"
        f"- Kaynak: Claude Code oturumu `{path.stem}`\n"
        f"- Zaman: {first_ts} → {last_ts} (UTC)\n"
        f"- Araç girdileri tam; araç sonuçları {TOOL_RESULT_LIMIT} karakterde kısaltıldı\n"
        f"- Kişisel ve gizli bilgiler temizlendi (bkz. `README.md`).\n\n---\n\n"
    )
    return scrub(header + "\n".join(out)), first_ts or "", turns


def slug(text: str) -> str:
    table = str.maketrans("çğıöşüÇĞİÖŞÜ", "cgiosuCGIOSU")
    s = re.sub(r"[^a-z0-9]+", "-", text.translate(table).lower()).strip("-")
    return s or "oturum"


def check(out_dir: Path, scrub_terms: list[str]) -> int:
    bad = 0
    for f in sorted(out_dir.glob("*.md")):
        if f.name == "README.md":
            continue
        text = f.read_text(encoding="utf-8")
        for m in EMAIL_RE.finditer(text):
            if not email_ok(m.group(1)):
                print(f"{f.name}: e-mail {m.group(0)!r}")
                bad += 1
        for rx in SECRET_RES + [SHARE_LINK_RE]:
            for m in rx.finditer(text):
                print(f"{f.name}: secret-like {m.group(0)[:12]!r}…")
                bad += 1
        for term in scrub_terms:
            n = len(re.findall(re.escape(term), text, flags=re.I))
            if n:
                print(f"{f.name}: redacted term #{scrub_terms.index(term)} still present {n}×")
                bad += n
    print("check:", "OK" if bad == 0 else f"{bad} finding(s)")
    return 1 if bad else 0


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", type=Path, help="project directory under ~/.claude/projects (not needed with --check)")
    ap.add_argument("--out", type=Path, required=True)
    ap.add_argument("--redact", action="append", default=[], help="TERM=REPLACEMENT (case-insensitive)")
    ap.add_argument("--check", action="store_true", help="only scan --out for leftovers")
    args = ap.parse_args()

    pairs = []
    for r in args.redact:
        term, _, repl = r.partition("=")
        if term:
            pairs.append((term, repl or "<redacted>"))
    if args.check:
        return check(args.out, [p[0] for p in pairs])

    if args.src is None:
        ap.error("--src is required unless --check is given")
    scrub = Scrubber(pairs)
    sessions = []
    for path in args.src.glob("*.jsonl"):
        title_file = args.src / path.stem / "custom-title.json"
        title = json.loads(title_file.read_text())["customTitle"] if title_file.exists() else path.stem
        md, first, turns = render(path, title, scrub)
        subs = sorted((args.src / path.stem / "subagents").glob("*.jsonl"))
        for sub in subs:
            meta = sub.with_suffix(".meta.json")
            desc = json.loads(meta.read_text()).get("description", sub.stem) if meta.exists() else sub.stem
            sub_md, _, _ = render(sub, f"Alt ajan: {desc}", scrub)
            md += "\n\n---\n\n" + sub_md.replace("\n# ", "\n## ", 1).replace("# ", "## ", 1)
        sessions.append((first, title, md, turns))

    sessions.sort()
    args.out.mkdir(parents=True, exist_ok=True)
    index = []
    for i, (first, title, md, turns) in enumerate(sessions, 1):
        name = f"{i:02d}-{slug(title)}.md"
        (args.out / name).write_text(md, encoding="utf-8")
        day = dt.datetime.fromisoformat(first.replace("Z", "+00:00")).strftime("%Y-%m-%d %H:%M UTC")
        index.append(f"| {i:02d} | [{scrub(title)}]({name}) | {day} | {turns} |")
        print(name, f"{len(md) // 1024} KiB", turns, "user turns")
    (args.out / "INDEX.generated.md").write_text(
        "| # | Oturum | Başlangıç | Kullanıcı mesajı |\n|---|---|---|---|\n" + "\n".join(index) + "\n",
        encoding="utf-8")
    return 0


if __name__ == "__main__":
    sys.exit(main())
