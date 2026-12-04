#!/usr/bin/env python3
"""Focused regression tests for Align exit classification and safe diagnostics."""
from __future__ import annotations

import contextlib
import importlib.util
import io
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

MODULE_PATH = Path(__file__).with_name("align_ci.py")
SPEC = importlib.util.spec_from_file_location("align_ci", MODULE_PATH)
assert SPEC and SPEC.loader
align_ci = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(align_ci)


class AlignDiagnosticsTests(unittest.TestCase):
    def test_exit_codes_are_authoritative(self) -> None:
        self.assertEqual(align_ci.result_kind('{"status":"aligned"}', 0), "PASS")
        self.assertEqual(align_ci.result_kind('{"status":"question"}', 0), "PASS")
        self.assertEqual(align_ci.result_kind('{"status":"conflicting"}', 1), "CONFLICT")
        self.assertEqual(align_ci.result_kind('{"status":"unknown"}', 2), "UNKNOWN")
        self.assertEqual(align_ci.result_kind('{"status":"error"}', 2), "ERROR")
        # An unsupported CLI option exits 1 before a provider call and emits no CI JSON.
        self.assertEqual(align_ci.result_kind("error: unknown option '--decisions-file'", 1), "ERROR")
        self.assertEqual(align_ci.result_kind('{"status":"conflicting"}', 0), "ERROR")
        self.assertEqual(align_ci.result_kind("anything", 7), "ERROR")

    def test_trusted_decision_extraction_uses_only_accepted_adr_decision_section(self) -> None:
        accepted = """# ADR 0001: Record Architecture Decisions

- **Status:** Accepted

## Context
Do not copy this context into the decision.

## Decision
Record material architecture decisions as numbered ADRs.
Do not silently rewrite accepted decisions.

## Consequences
Do not copy consequences as independent decisions.
"""
        proposed = accepted.replace("Accepted", "Proposed")
        parsed = align_ci._accepted_adr_decision("docs/adr/0001.md", accepted)
        self.assertIsNotNone(parsed)
        assert parsed is not None
        self.assertIn("ADR 0001: Record Architecture Decisions", parsed[0])
        self.assertIn("Record material architecture decisions", parsed[1])
        self.assertNotIn("Do not copy this context", parsed[1])
        self.assertNotIn("Do not copy consequences", parsed[1])
        self.assertIsNone(align_ci._accepted_adr_decision("docs/adr/0002.md", proposed))

    def test_trusted_decision_file_helpers_extract_only_named_policy_sections(self) -> None:
        agents = """# Agent Guide

## Non-negotiable engineering rules
- Keep module internals private.
  Cross-module access must use documented interfaces.
- Never log secrets or authentication tokens.

## Agent permissions
- Implementers may not modify protected workflows without maintainer authorization.

## Issue title contract
- Every issue title uses a conventional type and scope.

## Workflow
- Create an issue before a branch.
"""
        rules = align_ci._section_bullets(agents, "Non-negotiable engineering rules")
        self.assertEqual(len(rules), 2)
        self.assertIn("documented interfaces", rules[0])
        permissions = align_ci._section_bullets(agents, "Agent permissions")
        title_rules = align_ci._section_bullets(agents, "Issue title contract")
        self.assertIn("maintainer authorization", permissions[0])
        self.assertIn("conventional type", title_rules[0])
        self.assertNotIn("Create an issue", " ".join(rules + permissions + title_rules))
        sections = align_ci._top_level_sections(
            "# Technical Plan\n\n## Architecture\nUse a modular monolith.\n\n## Events\nUse versioned events.\n"
        )
        self.assertEqual([name for name, _ in sections], ["Architecture", "Events"])
        self.assertIn("modular monolith", sections[0][1])

    def test_trusted_decisions_file_is_canonical_and_excludes_proposals(self) -> None:
        accepted_adr = """# ADR 0001: Record Architecture Decisions

- **Status:** Accepted

## Context
Context is not itself a decision.

## Decision
Record architecture decisions as numbered ADRs.

## Consequences
Consequences are not separate decisions.
"""
        proposed_adr = accepted_adr.replace("Accepted", "Proposed").replace(
            "Record architecture decisions as numbered ADRs.",
            "A proposed rule that must not govern.",
        )
        sources = {
            "AGENTS.md": "# Agent Guide\n\n## Non-negotiable engineering rules\n- Never log secrets.\n",
            "docs/vision/tech-plan.md": "# Technical Plan\n\n## Architecture\nUse a modular monolith.\n",
            "docs/vision/business-plan.md": "# Business Plan\n\n## Markets\nSupport multiple local markets.\n",
            ".github/workflows/ci.yml": "name: CI\n",
            ".github/workflows/work-item-guard.yml": "name: Guard\n",
            "docs/adr/0001-record-architecture-decisions.md": accepted_adr,
            "docs/adr/0011-proposed.md": proposed_adr,
        }
        paths = "\n".join(sorted(sources))

        def fake_run(command: list[str], *, env: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
            if command[:3] == ["git", "ls-tree", "-r"]:
                return subprocess.CompletedProcess(command, 0, paths, "")
            path = command[2].split(":", 1)[1]
            return subprocess.CompletedProcess(command, 0, sources[path], "")

        with patch.object(align_ci, "run", side_effect=fake_run):
            generated = Path(align_ci.trusted_decisions_file("base"))
        try:
            rendered = generated.read_text(encoding="utf-8")
            self.assertIn("## Rules written in this repo", rendered)
            self.assertIn("## Decisions written in this repo", rendered)
            self.assertIn("- ADR 0001: Record Architecture Decisions", rendered)
            self.assertIn("Never log secrets", rendered)
            self.assertIn("Use a modular monolith", rendered)
            self.assertLess(rendered.index("Never log secrets"), rendered.index("## Decisions written in this repo"))
            self.assertGreater(rendered.index("- ADR 0001: Record Architecture Decisions"), rendered.index("## Decisions written in this repo"))
            self.assertIn("Support multiple local markets", rendered)
            self.assertNotIn("A proposed rule that must not govern", rendered)
            self.assertNotIn("Context is not itself a decision", rendered)
            self.assertNotIn("Consequences are not separate decisions", rendered)
        finally:
            generated.unlink(missing_ok=True)

    def test_diagnostics_redact_secret_values_and_common_tokens(self) -> None:
        output = "provider detail test-gemini-secret; Authorization: Bearer abc123; api_key=xyz789"
        safe = align_ci.sanitize_diagnostics(
            output,
            {"GEMINI_API_KEY": "test-gemini-secret"},
        )
        self.assertNotIn("test-gemini-secret", safe)
        self.assertNotIn("abc123", safe)
        self.assertNotIn("xyz789", safe)
        self.assertEqual(safe.count("[REDACTED]"), 3)
        self.assertNotIn("::error::", align_ci.sanitize_diagnostics("::error::provider-controlled"))

    def test_diagnostics_are_bounded(self) -> None:
        safe = align_ci.sanitize_diagnostics("x" * 20000, {})
        self.assertLessEqual(len(safe), 8000)

    def test_structured_provider_error_falls_back(self) -> None:
        with patch.dict(os.environ, {"GEMINI_API_KEY": "g", "MISTRAL_API_KEY": "m"}, clear=True):
            attempts: list[str] = []

            def error_then_pass(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
                provider = env["ALIGN_LLM_PROVIDER"]
                attempts.append(provider)
                if provider == "gemini":
                    self.assertNotIn("MISTRAL_API_KEY", env)
                    return subprocess.CompletedProcess(command, 2, '{"status":"error"}', "temporary provider error")
                self.assertNotIn("GEMINI_API_KEY", env)
                return subprocess.CompletedProcess(command, 0, '{"status":"aligned"}', "")

            self.assertEqual(
                align_ci.run_align("base", "decisions.md", command_runner=error_then_pass),
                0,
            )
            self.assertEqual(attempts, ["gemini", "mistral"])

    def test_unknown_falls_back_but_conflict_is_terminal(self) -> None:
        with patch.dict(os.environ, {"GEMINI_API_KEY": "g", "MISTRAL_API_KEY": "m"}, clear=True):
            attempts: list[str] = []

            def transient_then_pass(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
                attempts.append(env["ALIGN_LLM_PROVIDER"])
                if env["ALIGN_LLM_PROVIDER"] == "gemini":
                    self.assertNotIn("MISTRAL_API_KEY", env)
                    return subprocess.CompletedProcess(command, 2, '{"status":"unknown"}', "diagnostic")
                self.assertNotIn("GEMINI_API_KEY", env)
                return subprocess.CompletedProcess(command, 0, '{"status":"aligned"}', "diagnostic")

            self.assertEqual(
                align_ci.run_align("base", "decisions.md", command_runner=transient_then_pass),
                0,
            )
            self.assertEqual(attempts, ["gemini", "mistral"])

            attempts.clear()

            def conflict(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
                attempts.append(env["ALIGN_LLM_PROVIDER"])
                return subprocess.CompletedProcess(command, 1, '{"status":"conflicting"}', "")

            self.assertEqual(
                align_ci.run_align("base", "decisions.md", command_runner=conflict),
                1,
            )
            self.assertEqual(attempts, ["gemini"])


    def test_real_subprocess_exit_codes_and_diagnostics_drive_fallback(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            executable = Path(directory) / "align"
            executable.write_text(
                "#!/usr/bin/env python3\n"
                "import os, sys\n"
                "provider = os.environ['ALIGN_LLM_PROVIDER']\n"
                "if provider == 'gemini':\n"
                "    print('Gemini diagnostic ' + os.environ['GEMINI_API_KEY'], file=sys.stderr)\n"
                "    print('{\"status\":\"unknown\"}')\n"
                "    raise SystemExit(2)\n"
                "print('Mistral diagnostic ' + os.environ['MISTRAL_API_KEY'], file=sys.stderr)\n"
                "print('{\"status\":\"aligned\"}')\n"
                "raise SystemExit(0)\n",
                encoding="utf-8",
            )
            executable.chmod(0o755)
            with patch.dict(
                os.environ,
                {
                    "PATH": directory + os.pathsep + os.environ.get("PATH", ""),
                    "GEMINI_API_KEY": "gemini-test-secret",
                    "MISTRAL_API_KEY": "mistral-test-secret",
                },
                clear=True,
            ):
                stdout = io.StringIO()
                stderr = io.StringIO()
                with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                    result = align_ci.run_align("base", "decisions.md")
            self.assertEqual(result, 0)
            log = stdout.getvalue() + stderr.getvalue()
            self.assertIn("Align provider gemini: UNKNOWN (exit 2;", log)
            self.assertIn("Gemini diagnostic [REDACTED]", log)
            self.assertIn("Align provider mistral: PASS (exit 0;", log)
            self.assertIn("Mistral diagnostic [REDACTED]", log)
            self.assertNotIn("gemini-test-secret", log)
            self.assertNotIn("mistral-test-secret", log)


if __name__ == "__main__":
    unittest.main(verbosity=2)
