#!/usr/bin/env python3
"""Offline positive and adversarial tests for Bootstrap adoption authorization."""
from __future__ import annotations

import base64
import json
import unittest
from typing import Any

from bootstrap_adoption_authorization import (
    BOOTSTRAP_SOURCE_REPOSITORY,
    BOOTSTRAP_SOURCE_SHA,
    authorized_paths,
    is_bootstrap_adoption_branch,
)

REPOSITORY = "mojtaba-arvin/ai-service-marketplace"
BASE_SHA = "a" * 40
HEAD_SHA = "b" * 40
TRACKING_ISSUE = 123
HEAD_REF = f"feat/issue-{TRACKING_ISSUE}-bootstrap-adoption-{BOOTSTRAP_SOURCE_SHA[:12]}"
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
                f"Bootstrap-Destination-Base-SHA: {BASE_SHA}\n"
                "Bootstrap-Profile: standard-agent\n"
                f"Process issue: #{TRACKING_ISSUE}\n"
                f"Closes #{TRACKING_ISSUE}\n"
                "Refs #764\n"
            ),
            "updated_at": APPROVAL_TIME,
            "base": {
                "ref": "main",
                "sha": BASE_SHA,
                "repo": {"full_name": REPOSITORY},
            },
            "head": {
                "ref": HEAD_REF,
                "sha": HEAD_SHA,
                "repo": {"full_name": REPOSITORY},
            },
            "labels": [{"name": "needs-human"}],
        }
        self.issue = {"number": 764, "state": "open"}
        marker = (
            f"bootstrap-adoption-source:{BOOTSTRAP_SOURCE_SHA}:"
            f"destination:{BASE_SHA}:profile:standard-agent"
        )
        self.tracking_issue = {
            "number": TRACKING_ISSUE,
            "state": "open",
            "title": f"[Bootstrap adoption] Add shared baseline ({BOOTSTRAP_SOURCE_SHA[:12]})",
            "body": f"Machine correlation marker: {marker}",
            "labels": [{"name": "kind:process"}],
        }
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
        if url.endswith(f"/issues/{TRACKING_ISSUE}"):
            return self.tracking_issue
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
            "head_ref": HEAD_REF,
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
        self.assertEqual(self.authorize(head_ref="feat/issue-123-bootstrap-adoption-aaaaaaaaaaaa"), [])
        self.assertEqual(self.authorize(base_ref="develop"), [])

    def test_missing_exact_commit_binding_is_rejected(self) -> None:
        self.assertEqual(self.authorize(head_sha=None), [])
        self.assertEqual(self.authorize(base_sha="d" * 40), [])

    def test_closed_authorization_issue_is_rejected(self) -> None:
        self.issue["state"] = "closed"
        self.assertEqual(self.authorize(), [])

    def test_closed_tracking_issue_is_rejected(self) -> None:
        self.tracking_issue["state"] = "closed"
        self.assertEqual(self.authorize(), [])

    def test_tracking_issue_marker_must_bind_source_and_destination(self) -> None:
        self.tracking_issue["body"] = "Machine correlation marker: mismatched"
        self.assertEqual(self.authorize(), [])

    def test_process_issue_and_branch_number_must_match(self) -> None:
        self.pr["body"] = self.pr["body"].replace(
            f"Process issue: #{TRACKING_ISSUE}",
            "Process issue: #124",
        )
        self.assertEqual(self.authorize(), [])

    def test_destination_base_marker_must_match_live_base(self) -> None:
        self.pr["body"] = self.pr["body"].replace(
            f"Bootstrap-Destination-Base-SHA: {BASE_SHA}",
            "Bootstrap-Destination-Base-SHA: " + ("d" * 40),
        )
        self.assertEqual(self.authorize(), [])

    def test_pr_metadata_edit_after_approval_requires_new_label_event(self) -> None:
        self.pr["updated_at"] = "2026-12-10T12:01:00Z"
        self.assertEqual(self.authorize(), [])

    def test_generated_branch_must_encode_the_pinned_source(self) -> None:
        self.assertTrue(is_bootstrap_adoption_branch(HEAD_REF))
        self.assertFalse(is_bootstrap_adoption_branch(
            "feat/issue-123-bootstrap-adoption-aaaaaaaaaaaa"
        ))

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
                REPOSITORY, 42, HEAD_REF, "main",
                [".github/agent-policy.json"], "test-token",
                unavailable, base_sha=BASE_SHA, head_sha=HEAD_SHA,
            )


if __name__ == "__main__":
    unittest.main(verbosity=2)
