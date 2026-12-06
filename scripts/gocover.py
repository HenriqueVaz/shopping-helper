#!/usr/bin/env python3
"""Go coverage gate: domain must be fully covered, the total at least MIN_TOTAL, and neither may drop
below .coverage-baseline.json (the ratchet; raise it when coverage goes up).

    python3 scripts/gocover.py backend/coverage.out [--update]

Test helpers (apptest, pgtest) and the composition root in cmd/ are left out of the numbers.
"""

from __future__ import annotations

import json
import sys
from pathlib import Path

MIN_DOMAIN = 100.0
MIN_TOTAL = 90.0
EXCLUDE = ("/apptest/", "/pgtest/", "/cmd/")
LAYERS = {
    "domain": "/internal/domain/",
    "app": "/internal/app/",
    "adapters": "/internal/adapters/",
    "delivery": ("/internal/httpapi/", "/internal/cli/"),
}
BASELINE = Path(__file__).resolve().parents[1] / ".coverage-baseline.json"


def load(profile: Path) -> dict[str, tuple[int, int]]:
    """Statement counts per block, merged across packages: {block: (statements, covered)}."""
    blocks: dict[str, tuple[int, int]] = {}
    for line in profile.read_text().splitlines()[1:]:
        block, stmts, count = line.rsplit(" ", 2)
        if any(x in block for x in EXCLUDE):
            continue
        n, hit = int(stmts), int(count) > 0
        prev = blocks.get(block, (n, 0))
        blocks[block] = (n, n if hit else prev[1])
    return blocks


def percent(blocks: dict[str, tuple[int, int]], part: str | tuple[str, ...] = "") -> float:
    parts = (part,) if isinstance(part, str) else part
    total = sum(n for b, (n, _) in blocks.items() if any(p in b for p in parts))
    covered = sum(c for b, (_, c) in blocks.items() if any(p in b for p in parts))
    return round(100.0 * covered / total, 1) if total else 100.0


def main(argv: list[str]) -> int:
    blocks = load(Path(argv[1]))
    got = {"total": percent(blocks), "domain": percent(blocks, LAYERS["domain"])}
    for name, part in LAYERS.items():
        print(f"{name:10} {percent(blocks, part):5.1f}%")
    print(f"{'total':10} {got['total']:5.1f}%")

    if "--update" in argv:
        BASELINE.write_text(json.dumps(got) + "\n")
        print(f"baseline updated: {got}")
        return 0

    base = json.loads(BASELINE.read_text()) if BASELINE.exists() else {}
    failed = False
    for key, floor in (("domain", MIN_DOMAIN), ("total", MIN_TOTAL)):
        need = max(floor, float(base.get(key, 0)))
        if got[key] < need:
            print(f"FAIL: {key} coverage {got[key]}% is below {need}%")
            failed = True
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
