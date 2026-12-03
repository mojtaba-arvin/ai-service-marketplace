#!/usr/bin/env python3
"""Selective, fail-closed Align CI runner with ordered provider fallback.

The trusted workflow must execute this file from the PR base checkout, not from
untrusted PR code, whenever provider secrets are present.
"""
from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Callable

PROVIDERS = (
    ("gemini", "GEMINI_API_KEY"),
    ("mistral", "MISTRAL_API_KEY"),
)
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


def run(command: list[str], *, env: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
    return subprocess.run(command, text=True, capture_output=True, check=False, env=env)


def changed_paths(base: str) -> list[str]:
    if not base or base.startswith("-"):
        raise ValueError("an explicit, non-empty PR base ref is required")
    result = run(["git", "diff", "--name-only", f"{base}...HEAD"])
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
        normalized = path[2:] if path.startswith("./") else path
        if normalized.startswith(LOW_RISK_PREFIXES):
            continue
        if normalized in DECISION_NAMES or normalized.startswith(DECISION_PREFIXES):
            relevant.append(normalized)
            continue
        # Unknown paths, including assets outside explicitly low-risk docs, fail safe.
        unknown.append(normalized)
    if relevant:
        return "run", "decision-relevant paths changed: " + ", ".join(relevant[:8])
    if unknown:
        return "run", "uncertain paths fail safe and require Align: " + ", ".join(unknown[:8])
    return "skip", "all changed paths are explicitly low-risk documentation"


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


def parse_align_result(output: str) -> dict[str, object] | None:
    """Read the machine-readable result emitted by Align --ci, never human prose."""
    for line in reversed(output.splitlines()):
        candidate = line.strip()
        if not candidate:
            continue
        try:
            payload = json.loads(candidate)
        except json.JSONDecodeError:
            continue
        if isinstance(payload, dict) and isinstance(payload.get("status"), str):
            return payload
    return None


def result_kind(output: str, returncode: int) -> str:
    """Require a valid Align JSON status as well as its documented exit code.

    A CLI usage error (for example an unsupported option) can also exit 1. Treating
    that as CONFLICT fabricates a semantic finding and sends the investigation to
    the wrong layer. Missing/malformed JSON is therefore always ERROR.
    """
    payload = parse_align_result(output)
    if payload is None:
        return "ERROR"
    status = payload["status"]
    if returncode == 0 and status in {"aligned", "conflicting"}:
        # Align deliberately exits 0 for non-blocking questions/warnings.
        return "PASS"
    if returncode == 1 and status == "conflicting":
        return "CONFLICT"
    if returncode == 2 and status in {"unknown", "retrieved"}:
        return "UNKNOWN"
    if returncode == 2 and status == "error":
        return "ERROR"
    return "ERROR"


def safe_diagnostic(result: subprocess.CompletedProcess[str]) -> str:
    """Return a short failure hint without echoing configured credentials."""
    payload = parse_align_result(result.stdout)
    if payload is not None:
        fields = []
        for key in ("reason", "message"):
            value = payload.get(key)
            if isinstance(value, str) and value.strip():
                fields.append(f"{key}={value.strip()}")
        raw = "; ".join(fields)
    else:
        raw = result.stderr.strip() or result.stdout.strip()
    for _, env_name in PROVIDERS:
        secret = os.environ.get(env_name)
        if secret:
            raw = raw.replace(secret, "[REDACTED]")
    raw = re.sub(
        r"(?i)(authorization|api[_ -]?key|access[_ -]?token)(\s*[:=]\s*)[^\s,;]+",
        r"\1\2[REDACTED]",
        raw,
    )
    raw = re.sub(r"(?i)bearer\s+[A-Za-z0-9._~+/-]+=*", "Bearer [REDACTED]", raw)
    return " ".join(raw.split())[:600]


def run_align(base: str, decisions_file: str, title: str = "", providers: tuple[tuple[str, str], ...] = PROVIDERS,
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
        if title:
            command.extend(["--title", title])
        try:
            result = command_runner(command, env=env)
        except OSError as exc:
            result = subprocess.CompletedProcess(command, 2, "", str(exc))
        kind = result_kind(result.stdout, result.returncode)
        detail = safe_diagnostic(result)
        suffix = f" - {detail}" if detail and kind in {"UNKNOWN", "ERROR"} else ""
        print(f"Align provider {provider}: {kind} (attempt {index}/{len(available)}){suffix}", file=sys.stderr if suffix else sys.stdout)
        if kind == "PASS":
            return 0
        # A genuine semantic conflict is a result, not a provider outage.
        # Never let another model override a conflict into PASS.
        if kind == "CONFLICT":
            return 1
        # No JSON means the CLI itself did not complete its machine contract
        # (unsupported flag, bad installation, usage error). Retrying another
        # provider cannot fix that, and would only hide the integration defect.
        if parse_align_result(result.stdout) is None:
            return 2
        # Structured UNKNOWN/ERROR results can be provider-specific; try the next key.
    print("UNKNOWN: all configured Align providers failed or returned incomplete results", file=sys.stderr)
    return 2


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", default=os.environ.get("ALIGN_BASE_REF", ""))
    parser.add_argument("--force", action="store_true", help="honor the align:required PR override")
    parser.add_argument("--title", default=os.environ.get("ALIGN_PR_TITLE", ""))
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
            return run_align(args.base, decisions_file, title=args.title)
        finally:
            Path(decisions_file).unlink(missing_ok=True)
    except (OSError, ValueError, RuntimeError) as exc:
        print(f"UNKNOWN: Align check could not be completed: {exc}", file=sys.stderr)
        return 2


def run_self_tests() -> None:
    assert classify_paths(["README.md"])[0] == "run"
    assert classify_paths(["LICENSE"])[0] == "run"
    assert classify_paths(["CODE_OF_CONDUCT.md"])[0] == "run"
    assert classify_paths(["docs/contributing/guide.md"])[0] == "skip"
    assert classify_paths(["docs/community/code-of-conduct.md"])[0] == "skip"
    assert classify_paths(["docs/adr/0001-test.md"])[0] == "run"
    assert classify_paths([".github/workflows/ci.yml"])[0] == "run"
    assert classify_paths(["./.github/workflows/ci.yml"])[0] == "run"
    assert classify_paths(["apps/api/internal/orders/service.go"])[0] == "run"
    assert classify_paths(["unknown/path.bin"])[0] == "run"
    assert classify_paths(["docs/community/guide.md", "README.md"])[0] == "run"
    assert classify_paths(["README.md"], forced=True)[0] == "run"
    assert result_kind('{"status":"aligned"}', 0) == "PASS"
    assert result_kind('{"status":"conflicting"}', 1) == "CONFLICT"
    assert result_kind('{"status":"conflicting"}', 0) == "PASS"  # non-blocking warning/question
    assert result_kind('{"status":"unknown"}', 2) == "UNKNOWN"
    assert result_kind('{"status":"retrieved"}', 2) == "UNKNOWN"
    assert result_kind('{"status":"error","message":"unknown option"}', 2) == "ERROR"
    assert result_kind('{"status":"error","message":"unknown option"}', 1) == "ERROR"
    assert result_kind('{"status":"aligned"}', 1) == "ERROR"
    assert result_kind("unknown option --decisions-file", 1) == "ERROR"
    assert result_kind("", 1) == "ERROR"

        attempts.clear()

        def cli_usage_error(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            return subprocess.CompletedProcess(command, 1, "", "error: unknown option '--decisions-file'")

        assert run_align("origin/main", "/tmp/unused", command_runner=cli_usage_error) == 2
        assert attempts == ["gemini"]  # a CLI contract error is not retried as a provider outage

    saved = {key: os.environ.get(key) for _, key in PROVIDERS}
    try:
        for _, key in PROVIDERS:
            os.environ.pop(key, None)
        assert run_align("origin/main", "/tmp/unused") == 2

        os.environ["GEMINI_API_KEY"] = "test-gemini"
        os.environ["MISTRAL_API_KEY"] = "test-mistral"
        attempts: list[str] = []
        captured_commands: list[list[str]] = []

        def transient_then_pass(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            captured_commands.append(command)
            if len(attempts) < 2:
                return subprocess.CompletedProcess(command, 2, "", "429 rate limit")
            return subprocess.CompletedProcess(command, 0, "PASS: decisions aligned", "")

        assert run_align("origin/main", "/tmp/unused", title="Review architecture", command_runner=transient_then_pass) == 0
        assert attempts == ["gemini", "mistral"]
        assert all(command[-2:] == ["--title", "Review architecture"] for command in captured_commands)

        attempts.clear()

        def conflict_is_terminal(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            if len(attempts) == 1:
                return subprocess.CompletedProcess(command, 1, "CONFLICT: accepted ADR contradiction", "")
            return subprocess.CompletedProcess(command, 0, "PASS: misleading fallback", "")

        assert run_align("origin/main", "/tmp/unused", command_runner=conflict_is_terminal) == 1
        assert attempts == ["gemini"]
    finally:
        for key, value in saved.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value
    print("PASS: Align routing, fallback and fail-closed self-tests")


if __name__ == "__main__":
    raise SystemExit(main())
