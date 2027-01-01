"""Tests for the ai-service-marketplace consumer branch-name policy."""
from __future__ import annotations

import subprocess
import sys
import unittest
from pathlib import Path

from validate_branch_name import is_valid_branch_name
from enforce_branch_name import enforce_created_ref


class ConsumerBranchNamePolicyTests(unittest.TestCase):
    def test_accepts_stable_issue_execution_refs(self) -> None:
        self.assertTrue(is_valid_branch_name("work/issue-233-execution"))
        self.assertTrue(is_valid_branch_name("work/issue-1072-execution"))
        self.assertTrue(is_valid_branch_name("work/issue-1005-execution"))

    def test_accepts_recovery_only_shape(self) -> None:
        self.assertTrue(is_valid_branch_name("work/issue-233-recovery-1"))
        self.assertFalse(is_valid_branch_name("work/issue-233-recovery-zero"))

    def test_accepts_only_issue_scoped_feature_acceptance_refs(self) -> None:
        self.assertTrue(is_valid_branch_name("docs/issue-341-acceptance"))
        self.assertFalse(is_valid_branch_name("docs/issue-341-implementation"))
        self.assertFalse(is_valid_branch_name("docs/issue-0-acceptance"))

    def test_accepts_generated_bootstrap_source_refs(self) -> None:
        self.assertTrue(is_valid_branch_name("chore/issue-1093-bootstrap-update-9e297a267ea1"))
        self.assertTrue(is_valid_branch_name("chore/issue-1093-template-update-9e297a267ea1"))
        self.assertTrue(is_valid_branch_name("feat/issue-1093-bootstrap-adoption-9e297a267ea1"))

    def test_accepts_only_named_legacy_open_refs(self) -> None:
        self.assertTrue(is_valid_branch_name("chore/issue-962-template-update-0-2-23"))
        self.assertTrue(is_valid_branch_name("docs/issue-1019-accept-price-004"))
        self.assertFalse(is_valid_branch_name("chore/issue-962-template-update-0-2-24"))

    def test_rejects_arbitrary_slugs_and_invalid_types(self) -> None:
        self.assertFalse(is_valid_branch_name("feature/issue-233-device-security-privacy"))
        self.assertFalse(is_valid_branch_name("docs/issue-341-random-docs"))
        self.assertFalse(is_valid_branch_name("feat/issue-233"))
        self.assertFalse(is_valid_branch_name("work/issue-233-device-security-privacy"))
        self.assertFalse(is_valid_branch_name("chore/issue-1093-bootstrap-update-not-a-sha"))
        self.assertFalse(is_valid_branch_name("chore/issue-1093-bootstrap-update-9e297a267ea"))
        self.assertFalse(is_valid_branch_name("work/issue-0-execution"))
        self.assertFalse(is_valid_branch_name("main/issue-233"))

    def test_accepts_exact_reserved_guard_bootstrap_ref(self) -> None:
        self.assertTrue(is_valid_branch_name("ci/issue-581-maintainer-authorized-workflow-change-path"))
        self.assertFalse(is_valid_branch_name("ci/issue-582-maintainer-authorized-workflow-change-path"))

    def test_rejects_malformed_execution_refs(self) -> None:
        for name in (
            "WORK/issue-233-execution",
            "work/issue_233-execution",
            "work/issue-233-execution ",
            " work/issue-233-execution",
            "work//issue-233-execution",
            "work/issue-233-execution/extra",
            "work/issue-233-execution\n",
            "work/issue-233-recovery-0",
            "work/issue-233-recovery-01",
        ):
            with self.subTest(name=name):
                self.assertFalse(is_valid_branch_name(name))

    def test_cli_accepts_and_rejects_with_exit_codes(self) -> None:
        validator = Path(__file__).with_name("validate_branch_name.py")
        accepted = subprocess.run(
            [sys.executable, str(validator), "work/issue-233-execution"],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(accepted.returncode, 0, accepted.stderr)
        self.assertIn("Accepted branch name", accepted.stdout)

        rejected = subprocess.run(
            [sys.executable, str(validator), "feature/issue-233-slug"],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(rejected.returncode, 1)
        self.assertIn("work/issue-N-execution", rejected.stderr)

    def test_accepts_default_branch(self) -> None:
        self.assertTrue(is_valid_branch_name("main"))

    def test_dependabot_pull_request_requires_exact_bot_and_safe_shape(self) -> None:
        branch = "dependabot/go_modules/apps/api/golang.org/x/text-0.39.0"
        self.assertFalse(is_valid_branch_name(branch))
        event = {
            "repository": {"default_branch": "main"},
            "pull_request": {
                "head": {"ref": branch, "sha": "a" * 40},
                "user": {"login": "dependabot[bot]"},
            },
        }
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", repository_root=Path(__file__).parents[1], event_name="pull_request"),
            0,
        )
        event["pull_request"]["user"]["login"] = "human-user"
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", repository_root=Path(__file__).parents[1], event_name="pull_request"),
            1,
        )
        event["pull_request"]["user"]["login"] = "unrelated[bot]"
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", repository_root=Path(__file__).parents[1], event_name="pull_request"),
            1,
        )
        event["pull_request"]["user"]["login"] = "dependabot[bot]"
        event["pull_request"]["head"]["ref"] = "dependabot/not-a-safe-shape/../escape"
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", repository_root=Path(__file__).parents[1], event_name="pull_request"),
            1,
        )

    def test_dependabot_create_requires_sender_and_exact_ref_readback(self) -> None:
        branch = "dependabot/go_modules/apps/api/golang.org/x/text-0.39.0"
        event = {
            "repository": {"default_branch": "main"},
            "ref_type": "branch",
            "ref": branch,
            "sender": {"login": "dependabot[bot]"},
        }
        def read_ref(method: str, path: str, repository: str, token: str) -> dict:
            self.assertEqual(method, "GET")
            return {"ref": f"refs/heads/{branch}", "object": {"sha": "b" * 40}}
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", read_ref, repository_root=Path(__file__).parents[1]),
            0,
        )
        event["sender"]["login"] = "human-user"
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", read_ref, repository_root=Path(__file__).parents[1]),
            1,
        )
        event["sender"]["login"] = "unrelated[bot]"
        self.assertEqual(
            enforce_created_ref(event, "owner/repo", "token", read_ref, repository_root=Path(__file__).parents[1]),
            1,
        )


if __name__ == "__main__":
    unittest.main()
