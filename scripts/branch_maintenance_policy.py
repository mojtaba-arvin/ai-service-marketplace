#!/usr/bin/env python3
"""Classify open PRs for read-only branch lifecycle reporting."""
from __future__ import annotations

import json
import sys
from pathlib import Path
from typing import Any


def normalized_labels(pr: dict[str, Any]) -> set[str]:
    return {
        str(item.get("name", "")).strip().casefold().replace("-", "_")
        for item in (pr.get("labels") or [])
        if isinstance(item, dict)
    }


def disposition(pr: dict[str, Any]) -> tuple[str, str]:
    labels = normalized_labels(pr)
    if pr.get("draft") is True:
        return "PRESERVE_DRAFT", "Draft work is never rewritten by scheduled maintenance."
    if labels & {"needs_human", "external_compatibility", "external_compatibility_gated", "blocked"}:
        return "PRESERVE_GATED", "Human or external dependency gate; report only."
    if labels & {"preserve_active", "preserve_historical", "no_delete", "do_not_update"}:
        return "PRESERVE_POLICY", "Explicit lifecycle preservation policy; report only."
    return "REVIEW_ONLY", "No automatic branch mutation is performed by this workflow."


def render(prs: list[dict[str, Any]]) -> str:
    rows = [
        "# Branch lifecycle maintenance inventory",
        "",
        "This workflow is read-only. It does not rebase, merge, push, force-push, delete, or dispatch checks for PR branches.",
        "",
        "| PR | Branch | Head SHA | Draft | Labels | Disposition | Reason |",
        "|---:|---|---|:---:|---|---|---|",
    ]
    for pr in sorted(prs, key=lambda item: int(item.get("number", 0))):
        number = pr.get("number", "?")
        head = pr.get("head") or {}
        branch = str(head.get("ref") or "unknown").replace("|", "\\|")
        sha = str(head.get("sha") or "unknown")
        labels = sorted(normalized_labels(pr))
        label_text = ", ".join(labels) if labels else "—"
        status, reason = disposition(pr)
        rows.append(
            f"| [#{number}](https://github.com/{pr.get('base', {}).get('repo', {}).get('full_name', '')}/pull/{number}) | `{branch}` | `{sha}` | {'yes' if pr.get('draft') else 'no'} | {label_text} | **{status}** | {reason} |"
        )
    rows.extend(["", f"Total open PRs: {len(prs)}", ""])
    return "\n".join(rows)


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: branch_maintenance_policy.py PULL_REQUESTS.json", file=sys.stderr)
        return 2
    data = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    if not isinstance(data, list) or not all(isinstance(item, dict) for item in data):
        print("expected a JSON array of pull requests", file=sys.stderr)
        return 2
    print(render(data))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
