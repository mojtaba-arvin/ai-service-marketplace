#!/usr/bin/env python3
"""Focused regression tests for Align exit classification and safe diagnostics."""
from __future__ import annotations

import importlib.util
import os
import subprocess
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
        self.assertEqual(align_ci.result_kind("aligned", 0), "PASS")
        self.assertEqual(align_ci.result_kind("conflicting", 1), "CONFLICT")
        self.assertEqual(align_ci.result_kind("unknown", 2), "UNKNOWN")
        self.assertEqual(align_ci.result_kind("anything", 7), "ERROR")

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

    def test_diagnostics_are_bounded(self) -> None:
        safe = align_ci.sanitize_diagnostics("x" * 20000, {})
        self.assertLessEqual(len(safe), 8000)

    def test_provider_error_falls_back_but_conflict_is_terminal(self) -> None:
        with patch.dict(os.environ, {"GEMINI_API_KEY": "g", "MISTRAL_API_KEY": "m"}, clear=True):
            attempts: list[str] = []

            def transient_then_pass(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
                attempts.append(env["ALIGN_LLM_PROVIDER"])
                code = 2 if len(attempts) == 1 else 0
                return subprocess.CompletedProcess(command, code, "diagnostic", "")

            self.assertEqual(
                align_ci.run_align("base", "decisions.md", command_runner=transient_then_pass),
                0,
            )
            self.assertEqual(attempts, ["gemini", "mistral"])

            attempts.clear()

            def conflict(command: list[str], *, env: dict[str, str]) -> subprocess.CompletedProcess[str]:
                attempts.append(env["ALIGN_LLM_PROVIDER"])
                return subprocess.CompletedProcess(command, 1, "confirmed conflict", "")

            self.assertEqual(
                align_ci.run_align("base", "decisions.md", command_runner=conflict),
                1,
            )
            self.assertEqual(attempts, ["gemini"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
