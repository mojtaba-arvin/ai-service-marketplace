#!/usr/bin/env python3
"""Offline regression tests for trusted maintainer authorization."""
from __future__ import annotations

import unittest
from typing import Any
from unittest.mock import patch

from bootstrap_adoption_authorization import BOOTSTRAP_SOURCE_SHA

from work_item_guard_authorization import (
    AUTHORIZATION_LABEL,
    AUTHORIZED_BRANCH,
    BRANCH_MAINTENANCE_BRANCH,
    FORMATTER_PREVIEW_BRANCH,
    FORMATTER_PREVIEW_PATH,
    FORMATTER_PREVIEW_PR,
    BRANCH_MAINTENANCE_PATH,
    authorized_paths,
    parse_issue_scoped_authorization,
    protected_paths,
)


class AuthorizationTests(unittest.TestCase):
    repository = "mojtaba-arvin/ai-service-marketplace"
    allowed = [
        ".github/workflows/work-item-guard.yml",
        ".github/workflows/ci.yml",
        "scripts/work_item_guard.py",
        "scripts/work_item_guard_authorization.py",
        "scripts/bootstrap_adoption_authorization.py",
        "scripts/template_update_authorization.py",
    ]

    def fixture(self, *, permission: str = "admin", event: str = "labeled",
                has_label: bool = True, branch: str = AUTHORIZED_BRANCH,
                base: str = "main", body: str = "Refs #581",
                event_actor: str = "mojtaba-arvin") -> tuple[dict[str, Any], list[str]]:
        pr = {
            "number": 736,
            "state": "open",
            "body": body,
            "base": {"ref": base},
            "head": {"ref": branch, "repo": {"full_name": self.repository}},
            "labels": ([{"name": AUTHORIZATION_LABEL}] if has_label else []),
        }
        events = [{
            "event": event,
            "label": {"name": AUTHORIZATION_LABEL},
            "actor": {"login": event_actor},
            "created_at": "2026-12-02T18:00:00Z",
        }]

        def get_json(url: str, token: str) -> Any:
            self.assertEqual(token, "test-token")
            if url.endswith("/pulls/736"):
                return pr
            if url.endswith("/issues/736/events?per_page=100&page=1"):
                return events
            if url.endswith(f"/collaborators/{event_actor}/permission"):
                return {"permission": permission}
            raise AssertionError(f"unexpected API request: {url}")

        return get_json, events

    def authorize(self, changed: list[str], *, permission: str = "admin",
                  event: str = "labeled", has_label: bool = True,
                  branch: str = AUTHORIZED_BRANCH, base: str = "main",
                  body: str = "Refs #581", event_actor: str = "mojtaba-arvin",
                  head_repository: str | None = None) -> list[str]:
        get_json, _ = self.fixture(
            permission=permission, event=event, has_label=has_label,
            branch=branch, base=base, body=body, event_actor=event_actor,
        )
        if head_repository is not None:
            original = get_json
            def get_json(url: str, token: str) -> Any:
                result = original(url, token)
                if url.endswith("/pulls/736"):
                    result["head"]["repo"]["full_name"] = head_repository
                return result
        return authorized_paths(
            self.repository, 736, branch, base, changed, "test-token", get_json
        )

    def test_bootstrap_adoption_authorization_is_classified_as_protected(self) -> None:
        path = "scripts/bootstrap_adoption_authorization.py"
        self.assertEqual(protected_paths([path]), [path])

    def test_template_update_authorization_is_classified_as_protected(self) -> None:
        path = "scripts/template_update_authorization.py"
        self.assertEqual(protected_paths([path]), [path])

    def test_template_update_branch_uses_preview_authorizer_before_other_routes(self) -> None:
        branch = "chore/issue-962-template-update-76f2b3281fd-linear"
        changed = [".github/agent-capabilities.md", "bootstrap-manifest.json"]
        with patch(
            "work_item_guard_authorization.authorize_template_update_paths",
            return_value=changed,
        ) as authorize:
            with patch(
                "work_item_guard_authorization.authorize_bootstrap_adoption_paths"
            ) as bootstrap:
                result = authorized_paths(
                    self.repository, 983, branch, "main", changed, "test-token",
                    lambda url, token: None,
                    base_sha="b" * 40,
                    head_sha="h" * 40,
                )
        self.assertEqual(result, changed)
        authorize.assert_called_once()
        bootstrap.assert_not_called()

    def test_gateway_generated_bootstrap_branch_uses_pinned_adoption_authorizer(self) -> None:
        branch = f"feat/issue-123-bootstrap-adoption-{BOOTSTRAP_SOURCE_SHA[:12]}"
        with patch(
            "work_item_guard_authorization.authorize_bootstrap_adoption_paths",
            return_value=[".github/agent-gateway.json", "bootstrap-manifest.json"],
        ) as authorize:
            result = authorized_paths(
                self.repository, 812, branch, "main",
                [".github/agent-gateway.json", "bootstrap-manifest.json"], "test-token",
                lambda url, token: None,
            )
        self.assertEqual(result, [".github/agent-gateway.json", "bootstrap-manifest.json"])
        authorize.assert_called_once()

    def test_unpinned_bootstrap_branch_is_not_routed_to_adoption_authorizer(self) -> None:
        branch = "feat/issue-123-bootstrap-adoption-aaaaaaaaaaaa"
        with patch(
            "work_item_guard_authorization.authorize_bootstrap_adoption_paths"
        ) as authorize:
            result = authorized_paths(
                self.repository, 812, branch, "main",
                ["bootstrap-manifest.json"], "test-token",
                lambda url, token: None,
            )
        self.assertEqual(result, [])
        authorize.assert_not_called()

    def test_parse_issue_scoped_authorization_requires_matching_issue_pr_sha_and_paths(self) -> None:
        protected = [".github/workflows/bootstrap-cancel-closed-pr-runs.yml"]
        pr_body = """Refs #1005
Protected-Path-Authorization: v1
Protected-Path-Issue: #1005
Protected-Path-Base-SHA: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
Protected-Path-Head-SHA: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
Protected-Path-Paths: .github/workflows/bootstrap-cancel-closed-pr-runs.yml
"""
        issue_body = """Protected-Path-Authorization: v1
Protected-Path-PR: #1006
Protected-Path-Base-SHA: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
Protected-Path-Head-SHA: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
Protected-Path-Paths: .github/workflows/bootstrap-cancel-closed-pr-runs.yml
"""
        self.assertEqual(
            parse_issue_scoped_authorization(
                pr_body, issue_body, pr_number=1006,
                head_ref="work/issue-1005-execution", protected=protected,
                base_sha="a" * 40, head_sha="b" * 40,
            ),
            1005,
        )

    def test_parse_issue_scoped_authorization_rejects_mismatched_or_broad_paths(self) -> None:
        protected = [".github/workflows/bootstrap-cancel-closed-pr-runs.yml"]
        pr_body = """Refs #1005
Protected-Path-Authorization: v1
Protected-Path-Issue: #1005
Protected-Path-Base-SHA: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
Protected-Path-Head-SHA: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
Protected-Path-Paths: .github/workflows/bootstrap-cancel-closed-pr-runs.yml;*
"""
        issue_body = """Protected-Path-Authorization: v1
Protected-Path-PR: #1006
Protected-Path-Base-SHA: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
Protected-Path-Head-SHA: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
Protected-Path-Paths: .github/workflows/bootstrap-cancel-closed-pr-runs.yml;*
"""
        self.assertIsNone(
            parse_issue_scoped_authorization(
                pr_body, issue_body, pr_number=1006,
                head_ref="work/issue-1005-execution", protected=protected,
                base_sha="a" * 40, head_sha="b" * 40,
            )
        )

    def test_parse_issue_scoped_authorization_rejects_wrong_branch_issue(self) -> None:
        pr_body = """Refs #1005
Protected-Path-Authorization: v1
Protected-Path-Issue: #1005
Protected-Path-Base-SHA: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
Protected-Path-Head-SHA: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
Protected-Path-Paths: .github/workflows/bootstrap-cancel-closed-pr-runs.yml
"""
        issue_body = """Protected-Path-Authorization: v1
Protected-Path-PR: #1006
Protected-Path-Base-SHA: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
Protected-Path-Head-SHA: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
Protected-Path-Paths: .github/workflows/bootstrap-cancel-closed-pr-runs.yml
"""
        self.assertIsNone(
            parse_issue_scoped_authorization(
                pr_body, issue_body, pr_number=1006,
                head_ref="work/issue-1004-execution",
                protected=[".github/workflows/bootstrap-cancel-closed-pr-runs.yml"],
                base_sha="a" * 40, head_sha="b" * 40,
            )
        )

    def test_exact_owner_authorization_allows_only_the_allowlisted_paths(self) -> None:
        self.assertEqual(self.authorize(self.allowed), sorted(self.allowed))

    def test_exact_formatter_preview_pr_authorization_is_sha_and_path_bound(self) -> None:
        pr_number = FORMATTER_PREVIEW_PR
        base_sha = "base-sha"
        head_sha = "head-sha"
        pr = {
            "number": pr_number,
            "state": "open",
            "body": "Closes #914",
            "base": {"ref": "main", "sha": base_sha},
            "head": {
                "ref": FORMATTER_PREVIEW_BRANCH,
                "sha": head_sha,
                "repo": {"full_name": self.repository},
            },
            "labels": [{"name": AUTHORIZATION_LABEL}],
        }
        events = [{
            "event": "labeled",
            "label": {"name": AUTHORIZATION_LABEL},
            "actor": {"login": "mojtaba-arvin"},
            "created_at": "2026-12-17T06:00:00Z",
        }]

        def get_json(url: str, token: str) -> Any:
            if url.endswith(f"/pulls/{pr_number}"):
                return pr
            if url.endswith(f"/issues/{pr_number}/events?per_page=100&page=1"):
                return events
            if url.endswith("/collaborators/mojtaba-arvin/permission"):
                return {"permission": "admin"}
            raise AssertionError(f"unexpected API request: {url}")

        self.assertEqual(
            authorized_paths(
                self.repository, pr_number, FORMATTER_PREVIEW_BRANCH, "main",
                [FORMATTER_PREVIEW_PATH], "test-token", get_json,
                base_sha=base_sha, head_sha=head_sha,
            ),
            [FORMATTER_PREVIEW_PATH],
        )
        self.assertEqual(
            authorized_paths(
                self.repository, pr_number, FORMATTER_PREVIEW_BRANCH, "main",
                [FORMATTER_PREVIEW_PATH, ".github/workflows/security.yml"],
                "test-token", get_json, base_sha=base_sha, head_sha=head_sha,
            ),
            [],
        )
        self.assertEqual(
            authorized_paths(
                self.repository, pr_number + 1, FORMATTER_PREVIEW_BRANCH, "main",
                [FORMATTER_PREVIEW_PATH], "test-token", get_json,
                base_sha=base_sha, head_sha=head_sha,
            ),
            [],
        )
        self.assertEqual(
            authorized_paths(
                self.repository, pr_number, FORMATTER_PREVIEW_BRANCH, "main",
                [FORMATTER_PREVIEW_PATH], "test-token", get_json,
                base_sha="stale-base", head_sha=head_sha,
            ),
            [],
        )
        self.assertEqual(
            authorized_paths(
                self.repository, pr_number, FORMATTER_PREVIEW_BRANCH, "main",
                [FORMATTER_PREVIEW_PATH], "test-token", get_json,
                base_sha=base_sha, head_sha="stale-head",
            ),
            [],
        )
        self.assertEqual(
            authorized_paths(
                self.repository, pr_number, FORMATTER_PREVIEW_BRANCH, "main",
                [FORMATTER_PREVIEW_PATH], "test-token", get_json,
            ),
            [],
        )

    def test_ordinary_paths_need_no_authorization_and_make_no_api_call(self) -> None:
        def unexpected(url: str, token: str) -> Any:
            raise AssertionError("ordinary paths must not call GitHub")
        self.assertEqual(
            authorized_paths(self.repository, 736, AUTHORIZED_BRANCH, "main",
                             ["scripts/verify.sh"], "test-token", unexpected),
            [],
        )

    def test_wrong_branch_is_not_authorized(self) -> None:
        self.assertEqual(self.authorize(self.allowed, branch="ci/issue-734-other"), [])

    def test_non_main_base_is_not_authorized(self) -> None:
        self.assertEqual(self.authorize(self.allowed, base="develop"), [])

    def test_missing_label_is_not_authorized(self) -> None:
        self.assertEqual(self.authorize(self.allowed, has_label=False), [])

    def test_unlabel_event_does_not_authorize(self) -> None:
        self.assertEqual(self.authorize(self.allowed, event="unlabeled", has_label=True), [])

    def test_non_maintainer_label_actor_is_not_authorized(self) -> None:
        self.assertEqual(self.authorize(self.allowed, permission="write"), [])

    def test_wrong_issue_reference_is_not_authorized(self) -> None:
        self.assertEqual(self.authorize(self.allowed, body="Refs #734"), [])

    def test_fork_pr_cannot_receive_protected_path_authorization(self) -> None:
        self.assertEqual(
            self.authorize(self.allowed, head_repository="attacker/fork"),
            [],
        )

    def test_unlisted_protected_path_rejects_entire_exception(self) -> None:
        self.assertEqual(
            self.authorize(self.allowed + [".github/workflows/security.yml"]),
            [],
        )

    def test_api_failure_propagates_as_fail_closed_error(self) -> None:
        def unavailable(url: str, token: str) -> Any:
            raise RuntimeError("API unavailable")
        with self.assertRaisesRegex(RuntimeError, "API unavailable"):
            authorized_paths(
                self.repository, 736, AUTHORIZED_BRANCH, "main",
                self.allowed, "test-token", unavailable,
            )

    def test_exact_branch_maintenance_authorization_allows_only_its_workflow(self) -> None:
        branch = BRANCH_MAINTENANCE_BRANCH
        pr_number = 840
        pr = {
            "number": pr_number,
            "state": "open",
            "body": "Refs #825",
            "base": {"ref": "main"},
            "head": {"ref": branch, "repo": {"full_name": self.repository}},
            "labels": [{"name": AUTHORIZATION_LABEL}],
        }
        events = [{
            "event": "labeled",
            "label": {"name": AUTHORIZATION_LABEL},
            "actor": {"login": "mojtaba-arvin"},
            "created_at": "2026-12-14T11:00:00Z",
        }]
        def get_json(url: str, token: str) -> Any:
            if url.endswith(f"/pulls/{pr_number}"):
                return pr
            if url.endswith(f"/issues/{pr_number}/events?per_page=100&page=1"):
                return events
            if url.endswith("/collaborators/mojtaba-arvin/permission"):
                return {"permission": "admin"}
            raise AssertionError(f"unexpected API request: {url}")
        self.assertEqual(
            authorized_paths(self.repository, pr_number, branch, "main",
                              [BRANCH_MAINTENANCE_PATH], "test-token", get_json),
            [BRANCH_MAINTENANCE_PATH],
        )
        self.assertEqual(
            authorized_paths(self.repository, pr_number, branch, "main",
                              [BRANCH_MAINTENANCE_PATH, ".github/workflows/ci.yml"],
                              "test-token", get_json),
            [],
        )


if __name__ == "__main__":
    unittest.main(verbosity=2)
