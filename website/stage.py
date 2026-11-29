#!/usr/bin/env python3
"""Stage the repository documentation as a MkDocs source tree.

The Markdown files stay where GitHub readers expect them (README.md,
SPEC.md, docs/). This script copies them into website/build/src and makes
the few adjustments the site needs:

- README.ja.md becomes the Japanese home page (index.md) and README.md the
  English one (index.en.md).
- Links to repository files that are not part of the site (configuration
  examples, systemd units, go.mod, LICENSE) point to GitHub instead.
- GitHub alert blocks (> [!NOTE]) become Material admonitions.
- The README <picture> logo becomes light and dark theme images.

Only the Python standard library is used.
"""

from __future__ import annotations

import posixpath
import re
import shutil
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "website" / "build" / "src"
REPO_URL = "https://github.com/Surigoma/CertPouch"
BRANCH = "main"

# Repository path -> path inside the site source.
# README.md and SPEC.md are written in English first, with Japanese .ja.md
# versions; on the site Japanese is the default language.
RENAMES = {
    "README.ja.md": "index.md",
    "README.md": "index.en.md",
    "SPEC.ja.md": "SPEC.md",
    "SPEC.md": "SPEC.en.md",
}
SINGLE_FILES = ["CHANGELOG.md", *RENAMES]
TREES = ["docs", "assets"]
EXTRA = {"website/extra.css": "stylesheets/extra.css"}

ALERTS = {
    "NOTE": ("note", "メモ", "Note"),
    "TIP": ("tip", "ヒント", "Tip"),
    "IMPORTANT": ("info", "重要", "Important"),
    "WARNING": ("warning", "警告", "Warning"),
    "CAUTION": ("danger", "注意", "Caution"),
}

LINK = re.compile(r"(\]\()([^)\s]+)(\))")
FENCE = re.compile(r"^\s*(```|~~~)")
ALERT = re.compile(r"^>\s*\[!([A-Z]+)\]\s*$")
LANGUAGE_SWITCH = re.compile(r"^\[(?:English|日本語)\]\([^)]*\)\n", re.MULTILINE)
PICTURE = re.compile(r"<picture>.*?</picture>", re.DOTALL)
LOGO = (
    '![CertPouch](assets/logo-light.svg#only-light){ width="300" }\n'
    '![CertPouch](assets/logo-dark.svg#only-dark){ width="300" }'
)


def staged_files() -> dict[str, str]:
    """Return a map of repository paths to site source paths."""
    files = {path: RENAMES.get(path, path) for path in SINGLE_FILES}
    for tree in TREES:
        for path in sorted((ROOT / tree).rglob("*")):
            if path.is_file():
                rel = path.relative_to(ROOT).as_posix()
                files[rel] = rel
    return files


def rewrite_link(target: str, source: str, files: dict[str, str]) -> str:
    """Rewrite one relative link target found in the repository file source."""
    if re.match(r"^[a-z][a-z0-9+.-]*:", target, re.IGNORECASE) or target.startswith(("#", "/")):
        return target
    path, sep, anchor = target.partition("#")
    if not path:
        return target
    repo_path = posixpath.normpath(posixpath.join(posixpath.dirname(source), path))
    if repo_path.startswith("../"):
        raise SystemExit(f"{source}: link leaves the repository: {target}")
    site_source = files[source]
    if repo_path in files:
        rel = posixpath.relpath(files[repo_path], posixpath.dirname(site_source) or ".")
        return rel + sep + anchor
    kind = "tree" if (ROOT / repo_path).is_dir() else "blob"
    if not (ROOT / repo_path).exists():
        raise SystemExit(f"{source}: link target does not exist: {target}")
    return f"{REPO_URL}/{kind}/{BRANCH}/{repo_path}{sep}{anchor}"


def convert(text: str, source: str, files: dict[str, str]) -> str:
    english = files[source].endswith(".en.md")
    text = PICTURE.sub(LOGO, text)
    # The site has its own language switcher.
    text = LANGUAGE_SWITCH.sub("", text)
    out: list[str] = []
    in_fence = False
    alert_indent: str | None = None
    for line in text.split("\n"):
        if alert_indent is not None:
            if line.startswith(">"):
                body = line[1:]
                body = body[1:] if body.startswith(" ") else body
                out.append(("    " + body) if body else "")
                continue
            alert_indent = None
            if line.strip():
                out.append("")
        if FENCE.match(line):
            in_fence = not in_fence
        if not in_fence:
            match = ALERT.match(line)
            if match and match.group(1) in ALERTS:
                kind, ja_title, en_title = ALERTS[match.group(1)]
                title = en_title if english else ja_title
                if out and out[-1].strip():
                    out.append("")
                out.append(f'!!! {kind} "{title}"')
                alert_indent = "    "
                continue
            # Rewrite links outside inline code spans only.
            parts = line.split("`")
            for i in range(0, len(parts), 2):
                parts[i] = LINK.sub(
                    lambda m: m.group(1) + rewrite_link(m.group(2), source, files) + m.group(3), parts[i]
                )
            line = "`".join(parts)
        out.append(line)
    return "\n".join(out)


def main() -> int:
    if OUT.exists():
        shutil.rmtree(OUT)
    files = staged_files()
    for source, dest in files.items():
        target = OUT / dest
        target.parent.mkdir(parents=True, exist_ok=True)
        if source.endswith(".md"):
            text = (ROOT / source).read_text(encoding="utf-8")
            target.write_text(convert(text, source, files), encoding="utf-8", newline="\n")
        else:
            shutil.copyfile(ROOT / source, target)
    for source, dest in EXTRA.items():
        target = OUT / dest
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(ROOT / source, target)
    print(f"staged {len(files)} files in {OUT.relative_to(ROOT).as_posix()}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
