#!/usr/bin/env python3
"""Offline positive and adversarial tests for Bootstrap adoption authorization."""
from __future__ import annotations

import base64
import json
import unittest
from typing import Any

from bootstrap_adoption_authorization import (
    AUTHORIZED_BRANCH,
    BOOTSTRAP_SOURCE_REPOSITORY,
    BOOTSTRAP_SOURCE_SHA,
    authorized_paths,
)

REPOSITORY = "mojtaba-arvin/ai-service-marketplace"
BASE_SHA = "a" * 40
HEAD_SHA = "b" * 40
APPROVAL_TIME = "2026-12-10T12:00:00Z"


class BootstrapAdoptionAuthorizationTests(unittest.TestCase):
    def setUp(self) -> None:
        self.pr = {
            "number": 42,
            "state": "open",
            "body": (
                "Bootstrap-Adoption: v1\n"
                f"Bootstrap-Source-SHA: {BOOTSTRAP_SOURCE_SHA}\n"
                "Bootstrap-Plan-Digest: " + ("c" * 64) + "\n"
                "Refs #764\n"
            ),
            "base": {
                "ref": "main",
                "sha": BASE_SHA,
                "repo": {"full_name": REPOSITORY},
            },
            "head": {
                "ref": AUTHORIZED_BRANCH,
                "sha": HEAD_SHA,
                "repo": {"full_name": REPOSITORY},
            },
            "labels": [{"name": "needs-human"}],
        }
        self.issue = {"state": "open"}
        self.files = [
            {"filename": ".github/agent-policy.json", "status": "added"},
            {"filename": "bootstrap-manifest.json", "status": "added"},
        ]
        manifest = {
            "schema_version": 2,
            "repository": BOOTSTRAP_SOURCE_REPOSITORY,
            "profile": "standard-agent",
            "desired_state": {
                "managed_paths": {
                    ".github/agent-policy.json": {"owner": "bootstrap-managed"},
                    "scripts/work_item_guard.py": {"owner": "bootstrap-managed"},
                    "scripts/check_trusted_actor_policy.py": {"owner": "bootstrap-managed"},
                    ".agents/skills/bootstrap-adoption/SKILL.md": {"owner": "bootstrap-managed"},
                    "docs/": {"owner": "repository-owned"},
                }
            },
        }
        encoded = base64.b64encode(json.dumps(manifest).encode()).decode()
        self.manifest_response = {
            "path": "bootstrap-manifest.json",
            "encoding": "base64",
            "content": encoded,
        }
        self.events = [{
            "id": 10,
            "event": "labeled",
            "label": {"name": "needs-human"},
            "actor": {"login": "mojtaba-arvin"},
            "created_at": APPROVAL_TIME,
        }]
        self.permission = {"permission": "maintain"}

    def get_json(self, url: str, token: str) -> Any:
        self.assertEqual(token, "test-token")
        if url.endswith("/pulls/42"):
            return self.pr
        if url.endswith("/issues/764"):
            return self.issue
        if "/pulls/42/files?" in url:
            return self.files
        if url.endswith(f"/contents/bootstrap-manifest.json?ref={BOOTSTRAP_SOURCE_SHA}"):
            return self.manifest_response
        if url.endswith("/issues/42/events?per_page=100&page=1"):
            return self.events
        if url.endswith(f"/commits/{HEAD_SHA}"):
            return {"commit": {"committer": {"date": "2026-12-10T11:00:00Z"}}}
        if url.endswith(f"/commits/{BASE_SHA}"):
            return {"commit": {"committer": {"date": "2026-12-10T10:00:00Z"}}}
        if url.endswith("/collaborators/mojtaba-arvin/permission"):
            return self.permission
        raise AssertionError(f"unexpected API request: {url}")

    def authorize(self, changed: list[str] | None = None, **kwargs: Any) -> list[str]:
        values = {
            "repository": REPOSITORY,
            "pr_number": 42,
            "head_ref": AUTHORIZED_BRANCH,
            "base_ref": "main",
            "changed": changed or [".github/agent-policy.json", "bootstrap-manifest.json"],
            "token": "test-token",
            "get_json": self.get_json,
            "base_sha": BASE_SHA,
            "head_sha": HEAD_SHA,
        }
        values.update(kwargs)
        return authorized_paths(**values)

    def test_exact_pinned_manifest_path_with_fresh_maintainer_approval_passes(self) -> None:
        self.assertEqual(self.authorize(), [".github/agent-policy.json", "bootstrap-manifest.json"])

    def test_repository_owned_or_unlisted_path_is_rejected(self) -> None:
        self.files = [
            {"filename": "docs/ROADMAP.md", "status": "added"},
            {"filename": "bootstrap-manifest.json", "status": "added"},
        ]
        self.assertEqual(self.authorize(["docs/ROADMAP.md", "bootstrap-manifest.json"]), [])

    def test_template_initialization_is_excluded_and_adoption_skill_is_allowed(self) -> None:
        path = "scripts/check_trusted_actor_policy.py"
        self.files = [
            {"filename": path, "status": "added"},
            {"filename": "bootstrap-manifest.json", "status": "added"},
        ]
        self.assertEqual(self.authorize([path, "bootstrap-manifest.json"]), [])

        skill_path = ".agents/skills/bootstrap-adoption/SKILL.md"
        self.files = [
            {"filename": skill_path, "status": "added"},
            {"filename": "bootstrap-manifest.json", "status": "added"},
        ]
        self.assertEqual(
            self.authorize([skill_path, "bootstrap-manifest.json"]),
            [skill_path, "bootstrap-manifest.json"],
        )

    def test_guard_and_authorization_implementation_cannot_be_adopted(self) -> None:
        self.files = [
            {"filename": "scripts/work_item_guard.py", "status": "added"},
            {"filename": "bootstrap-manifest.json", "status": "added"},
        ]
        self.assertEqual(self.authorize(["scripts/work_item_guard.py", "bootstrap-manifest.json"]), [])

    def test_manifest_is_required_for_an_adoption_pr(self) -> None:
        self.files = [{"filename": ".github/agent-policy.json", "status": "added"}]
        self.assertEqual(self.authorize([".github/agent-policy.json"]), [])

    def test_changed_paths_must_match_github_pr_files_exactly(self) -> None:
        self.assertEqual(self.authorize([".github/agent-policy.json", "README.md"]), [])

    def test_deleted_or_renamed_paths_are_rejected(self) -> None:
        self.files = [{"filename": ".github/agent-policy.json", "status": "removed"}]
        self.assertEqual(self.authorize(), [])
        self.files = [{
            "filename": ".github/agent-policy.json",
            "status": "renamed",
            "previous_filename": "old.json",
        }]
        self.assertEqual(self.authorize(), [])

    def test_fork_pr_is_rejected(self) -> None:
        self.pr["head"]["repo"]["full_name"] = "attacker/fork"
        self.assertEqual(self.authorize(), [])

    def test_wrong_branch_or_base_is_rejected(self) -> None:
        self.assertEqual(self.authorize(head_ref="ci/issue-764-other"), [])
        self.assertEqual(self.authorize(base_ref="develop"), [])

    def test_missing_exact_commit_binding_is_rejected(self) -> None:
        self.assertEqual(self.authorize(head_sha=None), [])
        self.assertEqual(self.authorize(base_sha="d" * 40), [])

    def test_closed_tracking_issue_is_rejected(self) -> None:
        self.issue["state"] = "closed"
        self.assertEqual(self.authorize(), [])

    def test_missing_intent_source_pin_or_plan_digest_is_rejected(self) -> None:
        self.pr["body"] = "Refs #764"
        self.assertEqual(self.authorize(), [])

    def test_stale_or_removed_maintainer_label_is_rejected(self) -> None:
        self.events[0]["created_at"] = "2026-12-10T09:00:00Z"
        self.assertEqual(self.authorize(), [])
        self.events[0]["event"] = "unlabeled"
        self.events[0]["created_at"] = APPROVAL_TIME
        self.assertEqual(self.authorize(), [])

    def test_non_maintainer_actor_is_rejected(self) -> None:
        self.permission = {"permission": "write"}
        self.assertEqual(self.authorize(), [])

    def test_api_failure_fails_closed(self) -> None:
        def unavailable(url: str, token: str) -> Any:
            raise RuntimeError("API unavailable")
        with self.assertRaisesRegex(RuntimeError, "API unavailable"):
            authorized_paths(
                REPOSITORY, 42, AUTHORIZED_BRANCH, "main",
                [".github/agent-policy.json"], "test-token",
                unavailable, base_sha=BASE_SHA, head_sha=HEAD_SHA,
            )


if __name__ == "__main__":
    unittest.main(verbosity=2)
