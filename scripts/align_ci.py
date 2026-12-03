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


def result_kind(output: str, returncode: int) -> str:
    """Map Align's documented --ci exit contract, never prose or JSON heuristics."""
    del output  # --ci emits JSON; the exit code is the stable contract.
    if returncode == 0:
        return "PASS"
    if returncode == 1:
        return "CONFLICT"
    if returncode == 2:
        return "UNKNOWN"
    return "ERROR"


MAX_DIAGNOSTIC_LINES = 3
MAX_DIAGNOSTIC_CHARS = 240

ANSI_ESCAPE = re.compile(r"\\x1b\\[[0-?]*[ -/]*[@-~]")
SECRET_ASSIGNMENT = re.compile(
    r"(?i)(api[_ -]?key|authorization|access[_ -]?token|refresh[_ -]?token|"
    r"client[_ -]?secret|password|secret)(\\s*[:=]\\s*)(['\\"]?)[^,\\s'\\"]+"
)
BEARER_TOKEN = re.compile(r"(?i)\\bBearer\\s+[^\\s,;]+")
COMMON_KEY = re.compile(r"(?i)\\b(?:AIza[0-9A-Za-z_-]{20,}|sk-[0-9A-Za-z_-]{16,}|"
                        r"ya29\\.[0-9A-Za-z_-]{16,}|gh[pousr]_[0-9A-Za-z_]{20,})\\b")
DIAGNOSTIC_MARKERS = re.compile(
    r"(?i)(error|conflict|reason|status|http|quota|rate.?limit|timeout|"
    r"unsupported|model|permission|authori[sz]|denied|forbidden|request.?id|"
    r"ECONN|ENOTFOUND|ETIMEDOUT|network|invalid)"
)


def sanitize_diagnostic(value: str, secrets: tuple[str, ...] = ()) -> str:
    """Redact credentials and bound provider text before it reaches CI logs."""
    cleaned = ANSI_ESCAPE.sub("", value).replace("\\r", " ").replace("\\x00", "")
    for secret in sorted((item for item in secrets if item), key=len, reverse=True):
        cleaned = cleaned.replace(secret, "[REDACTED]")
    cleaned = BEARER_TOKEN.sub("Bearer [REDACTED]", cleaned)
    cleaned = SECRET_ASSIGNMENT.sub(r"\\1\\2[REDACTED]", cleaned)
    cleaned = COMMON_KEY.sub("[REDACTED_KEY]", cleaned)
    return " ".join(cleaned.split())


def diagnostic_category(output: str, returncode: int) -> str:
    """Classify only evidence present in the CLI output; never change its exit result."""
    if returncode == 1:
        return "POLICY_CONFLICT"
    value = output.lower()
    if any(token in value for token in ("401", "unauthorized", "invalid api key", "invalid_api_key")):
        return "AUTHENTICATION"
    if any(token in value for token in ("403", "forbidden", "permission denied", "not authorized")):
        return "AUTHORIZATION"
    if any(token in value for token in ("404", "model not found", "unsupported model", "unknown model")):
        return "MODEL_UNAVAILABLE"
    if any(token in value for token in ("429", "quota", "rate limit", "resource_exhausted")):
        return "QUOTA_OR_RATE_LIMIT"
    if any(token in value for token in ("timeout", "timed out", "econn", "enotfound", "network", "connection refused")):
        return "NETWORK"
    if returncode == 2:
        return "INCOMPLETE_OR_PROVIDER_ERROR"
    return "CLI_ERROR"


def diagnostic_summary(output: str, secrets: tuple[str, ...] = ()) -> list[str]:
    """Return a few redacted diagnostic lines, never the complete provider response."""
    selected: list[str] = []
    for line in output.splitlines():
        if not DIAGNOSTIC_MARKERS.search(line):
            continue
        safe = sanitize_diagnostic(line, secrets)
        if not safe:
            continue
        selected.append(safe[:MAX_DIAGNOSTIC_CHARS])
        if len(selected) >= MAX_DIAGNOSTIC_LINES:
            break
    return selected


def print_provider_diagnostics(provider: str, result: subprocess.CompletedProcess[str], env: dict[str, str]) -> None:
    output = "\\n".join(part for part in (result.stdout, result.stderr) if part)
    secrets = tuple(env.get(key, "") for _, key in PROVIDERS)
    print(f"Align provider {provider} diagnostic: {diagnostic_category(output, result.returncode)}")
    details = diagnostic_summary(output, secrets)
    if details:
        for detail in details:
            print(f"Align provider {provider} detail: {detail}")
    else:
        print(f"Align provider {provider} detail: no safe diagnostic text supplied by the CLI")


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
        output = "\\n".join(part for part in (result.stdout, result.stderr) if part)
        kind = result_kind(output, result.returncode)
        print(f"Align provider {provider}: {kind} (attempt {index}/{len(available)})")
        if kind == "PASS":
            return 0
        print_provider_diagnostics(provider, result, env)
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
    assert result_kind('{"status":"unknown"}', 2) == "UNKNOWN"
    assert result_kind("any output", 3) == "ERROR"
    assert diagnostic_category("HTTP 401 invalid API key", 2) == "AUTHENTICATION"
    assert diagnostic_category("HTTP 403 permission denied", 2) == "AUTHORIZATION"
    assert diagnostic_category("HTTP 404 unsupported model", 2) == "MODEL_UNAVAILABLE"
    assert diagnostic_category("HTTP 429 quota exceeded", 2) == "QUOTA_OR_RATE_LIMIT"
    assert diagnostic_category("connection timeout", 2) == "NETWORK"
    assert diagnostic_category("accepted ADR contradiction", 1) == "POLICY_CONFLICT"
    secret_sample = "HTTP 429 quota exceeded api_key=unit-test-secret Bearer unit-test-bearer"
    redacted = sanitize_diagnostic(secret_sample, ("unit-test-secret",))
    assert "unit-test-secret" not in redacted and "unit-test-bearer" not in redacted
    assert "api_key=[REDACTED]" in redacted and "Bearer [REDACTED]" in redacted
    assert diagnostic_summary("irrelevant output\\nHTTP 429 quota exceeded", ("unit-test-secret",)) == ["HTTP 429 quota exceeded"]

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
