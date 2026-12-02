#!/usr/bin/env python3
"""Selective, fail-closed Align CI runner with ordered provider fallback.

The trusted workflow must execute this file from the PR base checkout, not from
untrusted PR code, whenever provider secrets are present.
"""
from __future__ import annotations

import argparse
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Callable

PROVIDERS = (
    ("groq", "GROQ_API_KEY"),
    ("gemini", "GEMINI_API_KEY"),
    ("openai", "OPENAI_API_KEY"),
)
LOW_RISK_EXACT = {
    "LICENSE",
    "README.md",
    "CONTRIBUTING.md",
    "CODE_OF_CONDUCT.md",
}
LOW_RISK_PREFIXES = (
    "docs/contributing/",
    "docs/community/",
)
DECISION_PREFIXES = (
    ".github/",
    "docs/adr/",
    "docs/vision/",
    "docs/specs/",
    "docs/playbooks/",
    "schemas/",
    "packages/contracts/",
    "apps/api/",
    "apps/web/",
    "apps/admin/",
    "apps/mobile-customer/",
    "apps/mobile-pro/",
    "services/",
    "infra/",
    "migrations/",
)
DECISION_NAMES = {
    "AGENTS.md",
    "Makefile",
    "go.mod",
    "go.sum",
    "package.json",
    "pnpm-lock.yaml",
    "package-lock.json",
    "yarn.lock",
    "pubspec.yaml",
    "pubspec.lock",
    "Dockerfile",
    "docker-compose.yml",
}
RESULT_LINE = re.compile(r"^\s*(?:(?:ALIGN|RESULT|STATUS)\s*[:=—-]\s*)?(PASS|CONFLICT|UNKNOWN)\b", re.IGNORECASE)


def run(command: list[str], *, env: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
    return subprocess.run(command, text=True, capture_output=True, check=False, env=env)


def changed_paths(base: str) -> list[str]:
    if not base or base.startswith("-"):
        raise ValueError("an explicit, non-empty PR base ref is required")
    result = run(["git", "diff", "--name-only", "--diff-filter=ACMRT", f"{base}...HEAD"])
    if result.returncode:
        raise RuntimeError("could not calculate the PR diff against its exact base: " + result.stderr.strip())
    return sorted({line.strip() for line in result.stdout.splitlines() if line.strip()})


def classify_paths(paths: list[str], forced: bool = False) -> tuple[str, str]:
    """Return (run|skip, reason); uncertainty always routes to Align."""
    if forced:
        return "run", "explicit align:required override"
    if not paths:
        return "skip", "no changed paths were supplied"
    unknown: list[str] = []
    relevant: list[str] = []
    for path in paths:
        normalized = path.lstrip("./")
        if normalized in LOW_RISK_EXACT or normalized.startswith(LOW_RISK_PREFIXES):
            continue
        if normalized in DECISION_NAMES or normalized.startswith(DECISION_PREFIXES):
            relevant.append(normalized)
            continue
        # Only clearly presentational/static assets are safe to skip.
        suffix = Path(normalized).suffix.lower()
        if suffix in {".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico"} and not any(
            marker in normalized.lower() for marker in ("security", "auth", "tenant", "payment", "ledger")
        ):
            continue
        unknown.append(normalized)
    if relevant:
        return "run", "decision-relevant paths changed: " + ", ".join(relevant[:8])
    if unknown:
        return "run", "uncertain paths fail safe and require Align: " + ", ".join(unknown[:8])
    return "skip", "all changed paths are explicitly low-risk documentation or static assets"


def trusted_decisions_file(base: str) -> str:
    """Build deterministic decision input exclusively from the trusted base commit."""
    result = run(["git", "ls-tree", "-r", "--name-only", base, "--", "AGENTS.md", "docs/adr", "docs/vision", ".github/workflows", "scripts/work_item_guard.py", "scripts/verify.sh", "scripts/check_commit_identity.py", "Makefile"])
    if result.returncode:
        raise RuntimeError("could not enumerate trusted decision sources: " + result.stderr.strip())
    paths = sorted(line for line in result.stdout.splitlines() if line)
    required = {"AGENTS.md", "docs/vision/tech-plan.md", ".github/workflows/ci.yml", ".github/workflows/work-item-guard.yml", "scripts/work_item_guard.py", "scripts/verify.sh"}
    if not required.issubset(paths):
        raise RuntimeError("trusted decision sources are incomplete: missing " + ", ".join(sorted(required - set(paths))))
    sections: list[str] = [
        "# Trusted architecture and policy baseline",
        "",
        f"Source commit: {base}",
        "",
        "The following documents are read from the PR base commit, not the untrusted PR head.",
        "Accepted ADRs remain authoritative; proposed ADRs are context, not accepted policy.",
        "",
    ]
    for path in paths:
        if path != "AGENTS.md" and not path.startswith(("docs/adr/", "docs/vision/", ".github/workflows/")) and path not in {"scripts/work_item_guard.py", "scripts/verify.sh", "scripts/check_commit_identity.py", "Makefile"}:
            continue
        blob = run(["git", "show", f"{base}:{path}"])
        if blob.returncode:
            raise RuntimeError(f"could not read trusted decision source {path}: {blob.stderr.strip()}")
        sections.extend([f"## Source: {path}", "", blob.stdout.rstrip(), ""])
    handle = tempfile.NamedTemporaryFile("w", encoding="utf-8", suffix=".md", prefix="align-decisions-", delete=False)
    try:
        handle.write("\n".join(sections))
        return handle.name
    finally:
        handle.close()


def result_kind(output: str, returncode: int) -> str:
    statuses = {
        match.group(1).upper()
        for line in output.splitlines()
        if (match := RESULT_LINE.match(line))
    }
    # Conflicting or mixed status output is never accepted as a pass.
    if "CONFLICT" in statuses:
        return "CONFLICT"
    if "UNKNOWN" in statuses or len(statuses) > 1:
        return "UNKNOWN"
    if returncode == 0 and statuses == {"PASS"}:
        return "PASS"
    return "ERROR"


def run_align(base: str, decisions_file: str, providers: tuple[tuple[str, str], ...] = PROVIDERS,
              command_runner: Callable[..., subprocess.CompletedProcess[str]] = run) -> int:
    available = [(name, key) for name, key in providers if os.environ.get(key)]
    if not available:
        print("UNKNOWN: no configured Align provider key; refusing to report PASS", file=sys.stderr)
        return 2
    for index, (provider, _) in enumerate(available, start=1):
        env = os.environ.copy()
        env["ALIGN_LLM_PROVIDER"] = provider
        command = [
            "align", "check", "--ci", "--base", base,
            "--decisions-file", decisions_file,
        ]
        result = command_runner(command, env=env)
        output = (result.stdout or "") + "\n" + (result.stderr or "")
        kind = result_kind(output, result.returncode)
        print(f"Align provider {provider}: {kind} (attempt {index}/{len(available)})")
        if output.strip():
            print(output.rstrip())
        if kind == "PASS":
            return 0
        # A genuine semantic conflict is a result, not a provider outage.
        # Never let another model override a conflict into PASS.
        if kind == "CONFLICT":
            return 1
        # For UNKNOWN/transport/provider errors, try the next configured provider.
    print("UNKNOWN: all configured Align providers failed or returned incomplete results", file=sys.stderr)
    return 2


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", default=os.environ.get("ALIGN_BASE_REF", ""))
    parser.add_argument("--force", action="store_true", help="honor the align:required PR override")
    parser.add_argument("--self-test", action="store_true")
    args = parser.parse_args(argv)
    if args.self_test:
        run_self_tests()
        return 0
    try:
        paths = changed_paths(args.base)
        forced = args.force or os.environ.get("ALIGN_REQUIRED", "").lower() in {"1", "true", "yes"}
        decision, reason = classify_paths(paths, forced)
        print(f"Align routing: {decision.upper()} — {reason}")
        if decision == "skip":
            return 0
        decisions_file = trusted_decisions_file(args.base)
        try:
            return run_align(args.base, decisions_file)
        finally:
            Path(decisions_file).unlink(missing_ok=True)
    except (OSError, ValueError, RuntimeError) as exc:
        print(f"UNKNOWN: Align check could not be completed: {exc}", file=sys.stderr)
        return 2


def run_self_tests() -> None:
    assert classify_paths(["README.md"])[0] == "skip"
    assert classify_paths(["docs/contributing/guide.md"])[0] == "skip"
    assert classify_paths(["docs/adr/0001-test.md"])[0] == "run"
    assert classify_paths(["apps/api/internal/orders/service.go"])[0] == "run"
    assert classify_paths(["unknown/path.bin"])[0] == "run"
    assert classify_paths(["README.md", "unknown/path.bin"])[0] == "run"
    assert classify_paths(["README.md"], forced=True)[0] == "run"
    assert result_kind("PASS: decisions aligned", 0) == "PASS"
    assert result_kind("CONFLICT: ADR contradiction", 1) == "CONFLICT"
    assert result_kind("UNKNOWN: missing evidence", 2) == "UNKNOWN"
    assert result_kind("network timeout", 1) == "ERROR"
    assert result_kind("the report mentions PASS in prose", 0) == "ERROR"
    assert result_kind("STATUS: PASS", 0) == "PASS"
    assert result_kind("PASS: done\nCONFLICT: found", 0) == "CONFLICT"

    saved = {key: os.environ.get(key) for _, key in PROVIDERS}
    try:
        for _, key in PROVIDERS:
            os.environ.pop(key, None)
        assert run_align("origin/main", "/tmp/unused") == 2

        os.environ["GROQ_API_KEY"] = "test-groq"
        os.environ["GEMINI_API_KEY"] = "test-gemini"
        attempts: list[str] = []

        def transient_then_pass(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            if len(attempts) == 1:
                return subprocess.CompletedProcess(command, 1, "", "429 rate limit")
            return subprocess.CompletedProcess(command, 0, "PASS: decisions aligned", "")

        assert run_align("origin/main", "/tmp/unused", command_runner=transient_then_pass) == 0
        assert attempts == ["groq", "gemini"]

        attempts.clear()

        def conflict_is_terminal(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            if len(attempts) == 1:
                return subprocess.CompletedProcess(command, 1, "CONFLICT: accepted ADR contradiction", "")
            return subprocess.CompletedProcess(command, 0, "PASS: misleading fallback", "")

        assert run_align("origin/main", "/tmp/unused", command_runner=conflict_is_terminal) == 1
        assert attempts == ["groq"]
    finally:
        for key, value in saved.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value
    print("PASS: Align routing, fallback and fail-closed self-tests")


if __name__ == "__main__":
    raise SystemExit(main())
