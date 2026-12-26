"""Regression tests for consumer-specific pre-tool branch diagnostics."""
from __future__ import annotations

import unittest
from pathlib import Path

from agent_branch_name_hook import validate_requested_branch

ROOT = Path(__file__).resolve().parents[1]


class ConsumerBranchHookTests(unittest.TestCase):
    def test_accepts_reserved_issue_execution_ref(self) -> None:
        self.assertEqual(
            validate_requested_branch("work/issue-1107-execution", ROOT),
            (True, None),
        )

    def test_accepts_documented_recovery_ref(self) -> None:
        self.assertEqual(
            validate_requested_branch("work/issue-233-recovery-1", ROOT),
            (True, None),
        )

    def test_accepts_generated_bootstrap_ref(self) -> None:
        self.assertEqual(
            validate_requested_branch(
                "chore/issue-1093-bootstrap-update-9e297a267ea1",
                ROOT,
            ),
            (True, None),
        )

    def test_rejection_reports_consumer_specific_forms(self) -> None:
        accepted, reason = validate_requested_branch(
            "feature/issue-235-professional-credential-review",
            ROOT,
        )
        self.assertFalse(accepted)
        self.assertIsNotNone(reason)
        self.assertIn("work/issue-N-execution", reason)
        self.assertIn("work/issue-N-recovery-K", reason)
        self.assertNotIn("<type>", reason)

    def test_rejects_malformed_execution_ref(self) -> None:
        accepted, reason = validate_requested_branch("work/issue-0-execution", ROOT)
        self.assertFalse(accepted)
        self.assertIn("docs/governance/branch-naming.md", reason or "")


if __name__ == "__main__":
    unittest.main()
