#!/usr/bin/env python3
"""Regression tests for read-only branch maintenance policy."""
from __future__ import annotations

import unittest
from pathlib import Path

from branch_maintenance_policy import disposition


class BranchMaintenancePolicyTests(unittest.TestCase):
    def test_draft_pr_is_preserved(self) -> None:
        self.assertEqual(disposition({"draft": True, "labels": []})[0], "PRESERVE_DRAFT")

    def test_human_and_external_gates_are_preserved(self) -> None:
        for label in ("needs-human", "external-compatibility", "external-compatibility-gated", "blocked"):
            with self.subTest(label=label):
                self.assertEqual(disposition({"draft": False, "labels": [{"name": label}]})[0], "PRESERVE_GATED")

    def test_explicit_lifecycle_preservation_is_honored(self) -> None:
        for label in ("PRESERVE_ACTIVE", "PRESERVE_HISTORICAL", "no-delete", "do-not-update"):
            with self.subTest(label=label):
                self.assertEqual(disposition({"draft": False, "labels": [{"name": label}]})[0], "PRESERVE_POLICY")

    def test_ordinary_pr_is_reported_not_mutated(self) -> None:
        self.assertEqual(disposition({"draft": False, "labels": []})[0], "REVIEW_ONLY")

    def test_workflow_has_no_branch_write_capability(self) -> None:
        workflow = Path(__file__).parents[1] / ".github/workflows/branch-maintenance.yml"
        content = workflow.read_text(encoding="utf-8").casefold()
        self.assertNotIn("contents: write", content)
        self.assertNotIn("git push", content)
        self.assertNotIn("force-with-lease", content)
        self.assertNotIn("git rebase", content)
        self.assertNotIn("marketplace_automation_token", content)


if __name__ == "__main__":
    unittest.main(verbosity=2)
