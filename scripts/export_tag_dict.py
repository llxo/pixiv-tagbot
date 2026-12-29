#!/usr/bin/env python3
"""Export ffdkj Pixiv tag translation table (tag.sqlite) to compact JSON.

Usage:
  python scripts/export_tag_dict.py [tag.sqlite] [tag_zh.json]

Source: https://github.com/ffdkj/Pixiv_Tag-Chinese-English-Translation-Table
"""
import json
import sqlite3
import sys
from pathlib import Path


def main() -> None:
    root = Path(__file__).resolve().parent.parent
    src = Path(sys.argv[1]) if len(sys.argv) > 1 else root / "data" / "tag.sqlite"
    dst = Path(sys.argv[2]) if len(sys.argv) > 2 else root / "data" / "tag_zh.json"
    con = sqlite3.connect(str(src))
    cur = con.cursor()
    rows = cur.execute(
        "SELECT name, cn_name, posts FROM pixiv_tags "
        "WHERE name IS NOT NULL AND trim(name) != '' "
        "AND cn_name IS NOT NULL AND trim(cn_name) != '' "
        "ORDER BY posts DESC"
    ).fetchall()
    entries = [
        {"name": name.strip(), "cn_name": cn.strip(), "posts": int(posts or 0)}
        for name, cn, posts in rows
    ]
    dst.parent.mkdir(parents=True, exist_ok=True)
    with dst.open("w", encoding="utf-8") as f:
        json.dump(entries, f, ensure_ascii=False, separators=(",", ":"))
    print(f"exported {len(entries)} entries to {dst} ({dst.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
