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


def _h2_section(text: str, heading_pattern: str) -> str:
    lines = text.splitlines()
    for index, line in enumerate(lines):
        match = re.match(r"^##\s+(.+?)\s*$", line)
        if match and re.fullmatch(heading_pattern, match.group(1).strip(), re.IGNORECASE):
            section: list[str] = []
            for candidate in lines[index + 1:]:
                if re.match(r"^##\s+", candidate):
                    break
                section.append(candidate)
            return "\n".join(section).strip()
    return ""


def _compact_markdown(text: str, limit: int = 800) -> str:
    parts: list[str] = []
    in_fence = False
    for raw in text.splitlines():
        if raw.strip().startswith(chr(96) * 3):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        line = raw.strip()
        if not line:
            continue
        line = re.sub(r"^#{1,6}\s+", "", line)
        line = re.sub(r"^(?:[-*]\s+|\d+\.\s+)", "", line)
        parts.append(line)
    compact = re.sub(r"\s+", " ", " ".join(parts)).strip()
    if len(compact) <= limit:
        return compact
    cut = compact.rfind(" ", 0, limit - 3)
    return compact[:cut if cut > limit // 2 else limit - 3].rstrip() + "..."


def _accepted_adr_decision(path: str, text: str) -> tuple[str, str] | None:
    status = re.search(r"(?im)^-\s+\*{0,2}Status:\*{0,2}\s*(.+?)\s*$", text)
    if not status or not status.group(1).strip().lower().startswith("accepted"):
        return None
    heading = re.search(r"(?m)^#\s+(.+?)\s*$", text)
    decision = _h2_section(text, r"Decisions?")
    if not heading or not decision:
        raise ValueError(f"accepted ADR has no title or Decision section: {path}")
    return f"{heading.group(1)} ({path})", _compact_markdown(decision, 900)


def _section_bullets(text: str, heading: str) -> list[str]:
    section = _h2_section(text, re.escape(heading))
    items: list[str] = []
    current = ""
    for line in section.splitlines():
        if line.startswith("- "):
            if current:
                items.append(current)
            current = line[2:].strip()
        elif current and line.startswith(("  ", "\t")):
            current += " " + line.strip()
        elif current and not line.strip():
            continue
        elif current:
            items.append(current)
            current = ""
    if current:
        items.append(current)
    return items


def _top_level_sections(text: str) -> list[tuple[str, str]]:
    result: list[tuple[str, str]] = []
    title: str | None = None
    body: list[str] = []
    for line in text.splitlines():
        match = re.match(r"^##\s+(.+?)\s*$", line)
        if match:
            if title:
                result.append((title, "\n".join(body).strip()))
            title, body = match.group(1).strip(), []
        elif title:
            body.append(line)
    if title:
        result.append((title, "\n".join(body).strip()))
    return result


def trusted_decisions_file(base: str) -> str:
    """Build Align's canonical decisions-file format from accepted, trusted-base policy only."""
    result = run(["git", "ls-tree", "-r", "--name-only", base, "--", "AGENTS.md", "docs/adr", "docs/vision/tech-plan.md", "docs/vision/business-plan.md", ".github/workflows/ci.yml", ".github/workflows/work-item-guard.yml"])
    if result.returncode:
        raise RuntimeError("could not enumerate trusted decision sources: " + result.stderr.strip())
    paths = sorted(line for line in result.stdout.splitlines() if line)
    required = {"AGENTS.md", "docs/vision/tech-plan.md", "docs/vision/business-plan.md", ".github/workflows/ci.yml", ".github/workflows/work-item-guard.yml"}
    if not required.issubset(paths):
        raise RuntimeError("trusted decision sources are incomplete: missing " + ", ".join(sorted(required - set(paths))))

    contents: dict[str, str] = {}
    for path in paths:
        blob = run(["git", "show", f"{base}:{path}"])
        if blob.returncode:
            raise RuntimeError(f"could not read trusted decision source {path}: {blob.stderr.strip()}")
        contents[path] = blob.stdout

    rules: list[tuple[str, str]] = []
    decisions: list[tuple[str, str]] = []
    accepted_adrs = 0
    for path in paths:
        if not path.startswith("docs/adr/") or not path.endswith(".md"):
            continue
        parsed = _accepted_adr_decision(path, contents[path])
        if parsed:
            decisions.append(parsed)
            accepted_adrs += 1
    if accepted_adrs == 0:
        raise RuntimeError("no accepted ADR decisions were found in the trusted base")

    for section_name in ("Non-negotiable engineering rules", "Agent permissions", "Issue title contract"):
        for rule in _section_bullets(contents["AGENTS.md"], section_name):
            compact = _compact_markdown(rule, 500)
            if compact:
                rules.append((f"AGENTS.md {section_name}: {compact[:120]}", compact))

    for plan_name in ("tech-plan.md", "business-plan.md"):
        plan_path = f"docs/vision/{plan_name}"
        for heading, body in _top_level_sections(contents[plan_path]):
            compact = _compact_markdown(body, 650)
            if compact:
                decisions.append((f"{plan_name}: {heading}", compact))

    rules.append((
        "CI security boundary: privileged pull-request workflows use trusted base policy and never execute PR-head code with provider secrets",
        "The Work Item Guard checks the PR using scripts checked out from the trusted base commit. The PR head is fetched and materialized only as untrusted data for diff analysis; do not run PR scripts, hooks, build steps or other PR-controlled code in the secret-bearing job.",
    ))

    # Align's parser accepts the canonical align-up output shape: one decision per
    # bullet, with an optional indented Why line. Raw ADR/workflow Markdown is not a
    # valid decisions file because its incidental lists would be treated as decisions.
    lines = [
        "# Trusted decisions",
        "",
        f"Source commit: {base}",
        "",
        "## Rules written in this repo",
        "",
    ]
    for title, why in rules:
        lines.extend([f"- {title}", f"  Why: {why}", ""])
    lines.extend(["## Decisions written in this repo", ""])
    for title, why in decisions:
        lines.extend([f"- {title}", f"  Why: {why}", ""])
    handle = tempfile.NamedTemporaryFile("w", encoding="utf-8", suffix=".md", prefix="align-decisions-", delete=False)
    try:
        handle.write("\n".join(lines))
        return handle.name
    finally:
        handle.close()


def parse_align_result(output: str) -> dict[str, object] | None:
    """Parse Align's single-document --ci JSON contract."""
    try:
        payload = json.loads(output)
    except (TypeError, ValueError):
        return None
    if not isinstance(payload, dict) or not isinstance(payload.get("status"), str):
        return None
    return payload


def result_kind(output: str, returncode: int) -> str:
    """Require a valid JSON status and a matching documented exit code.

    Align exits 0 for non-blocking warning/question conflicts as well as aligned
    results. Exit 1 is a terminal conflict only when the JSON confirms it. Exit
    2 distinguishes an incomplete verdict from an execution error.
    """
    payload = parse_align_result(output)
    if payload is None:
        return "ERROR"
    status = payload["status"]
    if returncode == 0 and status in {"aligned", "conflicting", "question"}:
        return "PASS"
    if returncode == 1 and status == "conflicting":
        return "CONFLICT"
    if returncode == 2 and status in {"unknown", "retrieved"}:
        return "UNKNOWN"
    if returncode == 2 and status == "error":
        return "ERROR"
    return "ERROR"


def sanitize_diagnostics(output: str, environ: dict[str, str] | None = None) -> str:
    """Redact credentials and bound provider diagnostics before writing CI logs."""
    import re

    env = os.environ if environ is None else environ
    redacted = output
    for name, value in env.items():
        if value and (name.endswith(("_KEY", "_TOKEN", "_SECRET", "_PASSWORD")) or name in {"GITHUB_TOKEN"}):
            redacted = redacted.replace(value, "[REDACTED]")
    redacted = re.sub(r"(?i)(authorization\s*[:=]\s*bearer\s+)\S+", r"\1[REDACTED]", redacted)
    redacted = re.sub(r"(?i)(api[_-]?key\s*[:=]\s*)[^\s,;]+", r"\1[REDACTED]", redacted)
    redacted = re.sub(r"(?i)\b(?:AIza[0-9A-Za-z_-]{20,}|sk-[0-9A-Za-z_-]{16,})\b", "[REDACTED]", redacted)
    # Prevent provider-controlled text from being interpreted as GitHub workflow commands.
    redacted = redacted.replace("::", ": :")
    lines = [line[:1000] for line in redacted.splitlines()[:30]]
    rendered = "\n".join(lines).strip()
    return rendered[:8000]


def run_align(base: str, decisions_file: str, title: str = "", providers: tuple[tuple[str, str], ...] = PROVIDERS,
              command_runner: Callable[..., subprocess.CompletedProcess[str]] = run) -> int:
    available = [(name, key) for name, key in providers if os.environ.get(key)]
    if not available:
        print("UNKNOWN: no configured Align provider key; refusing to report PASS", file=sys.stderr)
        return 2
    for index, (provider, _) in enumerate(available, start=1):
        env = os.environ.copy()
        selected_key = next(key for name, key in providers if name == provider)
        # Keep each CLI invocation provider-isolated. Align has its own internal
        # provider fallback chain; do not let a Gemini attempt consume the Mistral
        # key (or vice versa) before this wrapper records a distinct attempt.
        for _, key in providers:
            if key != selected_key:
                env.pop(key, None)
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
        print(f"Align provider {provider}: {kind} (exit {result.returncode}; attempt {index}/{len(available)})")
        diagnostics = sanitize_diagnostics("\n".join(part for part in (result.stdout, result.stderr) if part))
        if diagnostics:
            print(f"Align provider {provider} diagnostics (redacted, max 8 KiB):")
            print(diagnostics)
        else:
            print(f"Align provider {provider}: CLI returned no diagnostic text")
        if kind == "PASS":
            return 0
        # A genuine semantic conflict is a result, not a provider outage.
        # Never let another model override a conflict into PASS.
        if kind == "CONFLICT":
            return 1
        # No machine-readable result means Align did not reach provider evaluation
        # (for example an unsupported CLI option or a usage/install error). Another
        # provider cannot repair the CLI contract, so stop instead of hiding it.
        if parse_align_result(result.stdout) is None:
            return 2
        # Structured UNKNOWN/ERROR results may be provider-specific; try the next key.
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
    assert result_kind('{"status":"question"}', 0) == "PASS"
    assert result_kind('{"status":"conflicting"}', 1) == "CONFLICT"
    assert result_kind('{"status":"unknown"}', 2) == "UNKNOWN"
    assert result_kind('{"status":"error"}', 2) == "ERROR"
    # Commander rejects an unsupported option before Align emits CI JSON or calls a provider.
    assert result_kind("error: unknown option '--decisions-file'", 1) == "ERROR"
    assert result_kind('{"status":"conflicting"}', 0) == "PASS"  # non-blocking warning/question
    assert result_kind("any output", 3) == "ERROR"
    assert sanitize_diagnostics("safe detail", {}) == "safe detail"
    assert "test-secret" not in sanitize_diagnostics("provider echoed test-secret", {"GEMINI_API_KEY": "test-secret"})
    assert "[REDACTED]" in sanitize_diagnostics("Authorization: Bearer abc123", {})
    assert "[REDACTED]" in sanitize_diagnostics("api_key=abc123", {})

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
            if env["ALIGN_LLM_PROVIDER"] == "gemini":
                assert "MISTRAL_API_KEY" not in env
                return subprocess.CompletedProcess(command, 2, '{"status":"unknown"}', "429 rate limit")
            assert "GEMINI_API_KEY" not in env
            return subprocess.CompletedProcess(command, 0, '{"status":"aligned"}', "")

        assert run_align("origin/main", "/tmp/unused", title="Review architecture", command_runner=transient_then_pass) == 0
        assert attempts == ["gemini", "mistral"]
        assert all(command[-2:] == ["--title", "Review architecture"] for command in captured_commands)

        attempts.clear()

        def conflict_is_terminal(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            if len(attempts) == 1:
                return subprocess.CompletedProcess(command, 1, '{"status":"conflicting"}', "")
            return subprocess.CompletedProcess(command, 0, "PASS: misleading fallback", "")

        assert run_align("origin/main", "/tmp/unused", command_runner=conflict_is_terminal) == 1
        assert attempts == ["gemini"]

        attempts.clear()

        def cli_usage_error(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
            attempts.append(env["ALIGN_LLM_PROVIDER"])
            return subprocess.CompletedProcess(command, 1, "", "error: unknown option '--decisions-file'")

        assert run_align("origin/main", "/tmp/unused", command_runner=cli_usage_error) == 2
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
