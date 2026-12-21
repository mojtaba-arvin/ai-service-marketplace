#!/usr/bin/env python3
"""Offline adversarial tests for exact Template Update authorization."""
from __future__ import annotations
import base64, hashlib, json, unittest
from typing import Any
from template_update_authorization import (
    AUTHORIZATION_ISSUE, AUTHORIZATION_LABEL, SOURCE_REPOSITORY, SOURCE_SHA,
    TRACKING_ISSUE, authorized_paths, is_template_update_branch,
)

REPOSITORY = "mojtaba-arvin/ai-service-marketplace"
TEMPLATE_PR = 974
TEMPLATE_BRANCH = "chore/issue-962-template-update-8d648c91cca2-linear"
GATEWAY_REPOSITORY = "mojtaba-arvin/github-agent-gateway"
PREVIEW_ISSUE = 10799
PREVIEW_REQUEST_ID = "ai-marketplace-gh021-pr974-template-preview-20261221-04"
BASE_SHA = "a" * 40
HEAD_SHA = "b" * 40
PLAN = "c" * 64
PATHS = [".github/agent-capabilities.md", "docs/architecture/component-ownership.md",
         "bootstrap-manifest.json"]


def encoded(value: dict[str, Any]) -> str:
    return base64.b64encode(json.dumps(value, separators=(",", ":")).encode()).decode()


class TemplateUpdateAuthorizationTests(unittest.TestCase):
    def test_template_update_branch_matcher_is_narrow(self) -> None:
        self.assertTrue(is_template_update_branch(TEMPLATE_BRANCH))
        self.assertFalse(is_template_update_branch("chore/issue-962-unrelated"))
        self.assertFalse(is_template_update_branch("chore/issue-963-template-update-linear"))
    def setUp(self) -> None:
        self.source_manifest = {
            "schema_version": 2, "repository": SOURCE_REPOSITORY, "profile": "standard-agent",
            "desired_state": {"managed_paths": {
                ".github/agent-capabilities.md": {"owner": "externally-managed"},
                "docs/architecture/component-ownership.md": {"owner": "bootstrap-managed"},
            }},
        }
        self.target_manifest = {
            "schema_version": 2, "repository": REPOSITORY, "profile": "standard-agent",
            "desired_state": {"managed_paths": {
                ".github/agent-capabilities.md": {"owner": "externally-managed"},
                "docs/architecture/component-ownership.md": {"owner": "bootstrap-managed"},
            }},
        }
        self.target_raw = json.dumps(self.target_manifest, separators=(",", ":")).encode()
        self.manifest_digest = hashlib.sha256(self.target_raw).hexdigest()
        self.body = "\n".join([
            "Template-Update: v1",
            f"Template-Source-Repository: {SOURCE_REPOSITORY}",
            f"Template-Source-SHA: {SOURCE_SHA}",
            f"Template-Plan-Digest: {PLAN}",
            f"Template-Destination-Base-SHA: {BASE_SHA}",
            f"Template-Manifest-SHA256: {self.manifest_digest}",
            f"Process issue: #{TRACKING_ISSUE}",
            f"Closes #{TRACKING_ISSUE}",
            f"Refs #{AUTHORIZATION_ISSUE}",
        ])
        self.pr = {
            "number": TEMPLATE_PR, "state": "open", "body": self.body,
            "updated_at": "2026-12-21T04:00:00Z",
            "base": {"ref": "main", "sha": BASE_SHA, "repo": {"full_name": REPOSITORY}},
            "head": {"ref": TEMPLATE_BRANCH, "sha": HEAD_SHA, "repo": {"full_name": REPOSITORY}},
            "labels": [{"name": AUTHORIZATION_LABEL}],
        }
        paths = ", ".join(f"{chr(96)}{path}{chr(96)}" for path in PATHS)
        self.tracking = {
            "number": TRACKING_ISSUE, "state": "open",
            "title": "[Template update] Apply baseline 8d648c91cca2",
            "body": "\n".join([
                f"Immutable source commit: {chr(96)}{SOURCE_SHA}{chr(96)}",
                f"Machine correlation marker: template-update-source:{SOURCE_SHA}",
                f"Template-Plan-Digest: {PLAN}",
                f"Template-Manifest-SHA256: {self.manifest_digest}",
                f"Template-Destination-Base-SHA: {BASE_SHA}",
                f"Template-Update-PR: {TEMPLATE_PR}",
                f"Template-Update-Branch: {TEMPLATE_BRANCH}",
                f"Gateway-Preview-Request: #{PREVIEW_ISSUE}",
                f"Gateway-Preview-Request-ID: {PREVIEW_REQUEST_ID}",
                f"- Paths: {paths}",
            ]),
        }
        self.events = [{
            "id": 99, "event": "labeled", "label": {"name": AUTHORIZATION_LABEL},
            "actor": {"login": "mojtaba-arvin"}, "created_at": "2026-12-21T04:00:00Z",
        }]
        self.permission = {"permission": "admin"}
        self.files = [{"filename": path, "status": "modified"} for path in PATHS]
        self.preview_request = {
            "request_id": PREVIEW_REQUEST_ID,
            "operation": "bootstrap.adoption",
            "target": {"repository": REPOSITORY},
            "params": {
                "contract_version": 1,
                "operation": "template_update_preview",
                "source_commit": SOURCE_SHA,
                "existing_pr": {
                    "pull_request_number": TEMPLATE_PR,
                    "tracking_issue_number": TRACKING_ISSUE,
                    "head_branch": TEMPLATE_BRANCH,
                    "head_sha": HEAD_SHA,
                },
            },
        }
        self.preview_result = {
            "capability_id": "GH-021",
            "operation": "bootstrap.adoption",
            "request_id": PREVIEW_REQUEST_ID,
            "repository": REPOSITORY,
            "status": "ok",
            "data": {
                "adoption_status": "TEMPLATE_UPDATE_READY",
                "template_update_mode": "preview",
                "repository": REPOSITORY,
                "source_repository": SOURCE_REPOSITORY,
                "source_commit": SOURCE_SHA,
                "default_branch": "main",
                "plan_digest": PLAN,
                "destination_base_sha": BASE_SHA,
                "no_writes": True,
                "writes_performed": False,
            },
        }

    def get_json(self, url: str, token: str) -> Any:
        self.assertEqual(token, "test-token")
        if url.endswith(f"/pulls/{TEMPLATE_PR}"):
            return self.pr
        if url.endswith(f"/issues/{AUTHORIZATION_ISSUE}"):
            return {"number": AUTHORIZATION_ISSUE, "state": "open"}
        if url.endswith(f"/issues/{TRACKING_ISSUE}"):
            return self.tracking
        if url.endswith(f"/issues/{PREVIEW_ISSUE}"):
            return {"number": PREVIEW_ISSUE, "body": "gateway-request:v1\n" + json.dumps(self.preview_request)}
        if f"/issues/{PREVIEW_ISSUE}/comments?" in url:
            return [{"body": "gateway-result:v1\nStatus: ok\nJSON result:\n" + json.dumps(self.preview_result)}]
        if f"/pulls/{TEMPLATE_PR}/files?" in url:
            return self.files
        if url.endswith(f"/contents/bootstrap-manifest.json?ref={SOURCE_SHA}"):
            return {"path": "bootstrap-manifest.json", "encoding": "base64",
                    "content": encoded(self.source_manifest)}
        if url.endswith(f"/contents/bootstrap-manifest.json?ref={HEAD_SHA}"):
            return {"path": "bootstrap-manifest.json", "encoding": "base64",
                    "content": base64.b64encode(self.target_raw).decode()}
        if url.endswith(f"/issues/{TEMPLATE_PR}/events?per_page=100&page=1"):
            return self.events
        if url.endswith(f"/commits/{HEAD_SHA}"):
            return {"commit": {"committer": {"date": "2026-12-21T03:00:00Z"}}}
        if url.endswith(f"/commits/{BASE_SHA}"):
            return {"commit": {"committer": {"date": "2026-12-21T02:00:00Z"}}}
        if url.endswith("/collaborators/mojtaba-arvin/permission"):
            return self.permission
        raise AssertionError(f"unexpected API request: {url}")

    def authorize(self, changed: list[str] | None = None, **kwargs: Any) -> list[str]:
        values = {
            "repository": REPOSITORY, "pr_number": TEMPLATE_PR, "head_ref": TEMPLATE_BRANCH,
            "base_ref": "main", "changed": PATHS if changed is None else changed,
            "token": "test-token", "get_json": self.get_json,
            "base_sha": BASE_SHA, "head_sha": HEAD_SHA,
        }
        values.update(kwargs)
        return authorized_paths(**values)

    def test_exact_template_manifest_paths_and_fresh_owner_label_are_authorized(self) -> None:
        self.assertEqual(self.authorize(), sorted(PATHS))

    def test_wrong_branch_pr_or_stale_sha_is_rejected(self) -> None:
        self.assertEqual(self.authorize(head_ref="chore/issue-962-other"), [])
        self.assertEqual(self.authorize(pr_number=TEMPLATE_PR + 1), [])
        self.assertEqual(self.authorize(base_sha="d" * 40), [])
        self.assertEqual(self.authorize(head_sha="e" * 40), [])

    def test_unlisted_path_and_deletion_are_rejected(self) -> None:
        self.assertEqual(self.authorize(PATHS + [".github/workflows/security.yml"]), [])
        self.files[-1]["status"] = "removed"
        self.assertEqual(self.authorize(), [])

    def test_gateway_external_paths_require_exact_external_ownership(self) -> None:
        self.source_manifest["desired_state"]["managed_paths"][".github/agent-capabilities.md"]["owner"] = "bootstrap-managed"
        self.target_manifest["desired_state"]["managed_paths"][".github/agent-capabilities.md"]["owner"] = "bootstrap-managed"
        self.assertEqual(self.authorize(), [])
        
    def test_missing_or_revoked_owner_label_is_rejected(self) -> None:
        self.pr["labels"] = []
        self.assertEqual(self.authorize(), [])
        self.pr["labels"] = [{"name": AUTHORIZATION_LABEL}]
        self.events[0]["event"] = "unlabeled"
        self.assertEqual(self.authorize(), [])

    def test_non_maintainer_actor_is_rejected(self) -> None:
        self.permission = {"permission": "write"}
        self.assertEqual(self.authorize(), [])

    def test_preview_request_must_bind_exact_pr_branch_and_head(self) -> None:
        self.preview_request["params"]["existing_pr"]["head_sha"] = "d" * 40
        self.assertEqual(self.authorize(), [])

    def test_preview_result_must_be_ready_and_match_plan_digest(self) -> None:
        self.preview_result["data"]["plan_digest"] = "d" * 64
        self.assertEqual(self.authorize(), [])
        self.preview_result["data"]["plan_digest"] = PLAN
        self.preview_result["status"] = "error"
        self.assertEqual(self.authorize(), [])

    def test_manifest_digest_mismatch_is_rejected(self) -> None:
        self.target_raw = b'{"schema_version":2}'
        self.assertEqual(self.authorize(), [])


if __name__ == "__main__":
    unittest.main(verbosity=2)
