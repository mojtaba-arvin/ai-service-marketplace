#!/usr/bin/env python3
"""Fail-closed authorization for one narrowly scoped protected-path PR.

The caller must run this file from the trusted base checkout. Authorization is
based on GitHub's current PR metadata, label history, and the label actor's
current repository permission. A branch cannot authorize itself.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request
from collections.abc import Callable
from typing import Any

from bootstrap_adoption_authorization import (
    is_bootstrap_adoption_branch,
    authorized_paths as authorize_bootstrap_adoption_paths,
)
from template_update_authorization import (
    is_template_update_branch,
    authorized_paths as authorize_template_update_paths,
)

AUTHORIZATION_LABEL = "needs-human"
AUTHORIZED_BRANCH = "ci/issue-581-maintainer-authorized-workflow-change-path"
AUTHORIZED_ISSUE = 581
FORMATTER_PREVIEW_BRANCH = "ci/issue-914-dart-format-preview-branch-filter"
FORMATTER_PREVIEW_ISSUE = 914
FORMATTER_PREVIEW_PR = 915
FORMATTER_PREVIEW_PATH = ".github/workflows/dart-format-preview.yml"
BRANCH_MAINTENANCE_BRANCH = "ci/issue-825-branch-maintenance-lifecycle-guard"
BRANCH_MAINTENANCE_ISSUE = 825
BRANCH_MAINTENANCE_PATH = ".github/workflows/branch-maintenance.yml"
ALLOWED_PROTECTED_PATHS = frozenset({
    ".github/workflows/work-item-guard.yml",
    ".github/workflows/ci.yml",
    "scripts/work_item_guard.py",
    "scripts/work_item_guard_authorization.py",
    "scripts/bootstrap_adoption_authorization.py",
    "scripts/template_update_authorization.py",
})
PROTECTED_PREFIXES = (".github/", "tests/spec/")
PROTECTED_FILES = frozenset({
    "scripts/work_item_guard.py",
    "scripts/work_item_guard_authorization.py",
    "scripts/bootstrap_adoption_authorization.py",
    "scripts/template_update_authorization.py",
})


def request_json(url: str, token: str) -> Any:
    request = urllib.request.Request(
        url,
        headers={
            "Accept": "application/vnd.github+json",
            "Authorization": "Bearer " + token,
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "work-item-guard-maintainer-authorization",
        },
    )
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.loads(response.read().decode("utf-8"))


def protected_paths(changed: list[str]) -> list[str]:
    return sorted({
        path for path in changed
        if path.startswith(PROTECTED_PREFIXES) or path in PROTECTED_FILES
    })


def fetch_all_events(repository: str, pr_number: int, token: str,
                     get_json: Callable[[str, str], Any]) -> list[dict[str, Any]]:
    events: list[dict[str, Any]] = []
    page = 1
    while True:
        url = (
            f"https://api.github.com/repos/{repository}/issues/{pr_number}/events"
            f"?per_page=100&page={page}"
        )
        batch = get_json(url, token)
        if not isinstance(batch, list):
            raise RuntimeError("GitHub issue-events API returned a non-list response")
        events.extend(item for item in batch if isinstance(item, dict))
        if len(batch) < 100:
            return events
        page += 1


def authorized_paths(repository: str, pr_number: int, head_ref: str, base_ref: str,
                     changed: list[str], token: str,
                     get_json: Callable[[str, str], Any] = request_json, *,
                     base_sha: str | None = None,
                     head_sha: str | None = None) -> list[str]:
    """Return exact protected paths to exempt, or [] when authorization is absent.

    API failures raise and therefore fail the guard job. An absent, stale,
    unauthorized, or overbroad authorization never raises an allow decision.
    """
    protected = protected_paths(changed)
    if not protected:
        return []
    if is_template_update_branch(head_ref):
        return authorize_template_update_paths(
            repository, pr_number, head_ref, base_ref, changed, token, get_json,
            base_sha=base_sha, head_sha=head_sha,
        )
    if is_bootstrap_adoption_branch(head_ref):
        return authorize_bootstrap_adoption_paths(
            repository, pr_number, head_ref, base_ref, changed, token, get_json,
            base_sha=base_sha, head_sha=head_sha,
        )
    if base_ref != "main":
        return []
    if head_ref == AUTHORIZED_BRANCH:
        authorized_issue = AUTHORIZED_ISSUE
        allowed_for_branch = ALLOWED_PROTECTED_PATHS
    elif head_ref == BRANCH_MAINTENANCE_BRANCH:
        authorized_issue = BRANCH_MAINTENANCE_ISSUE
        allowed_for_branch = frozenset({BRANCH_MAINTENANCE_PATH})
    elif head_ref == FORMATTER_PREVIEW_BRANCH:
        if pr_number != FORMATTER_PREVIEW_PR:
            return []
        authorized_issue = FORMATTER_PREVIEW_ISSUE
        allowed_for_branch = frozenset({FORMATTER_PREVIEW_PATH})
    else:
        return []
    if any(path not in allowed_for_branch for path in protected):
        return []

    pr = get_json(
        f"https://api.github.com/repos/{repository}/pulls/{pr_number}", token
    )
    if not isinstance(pr, dict) or pr.get("state") != "open":
        return []
    if pr.get("number") != pr_number:
        return []
    base = pr.get("base")
    head = pr.get("head")
    if not isinstance(base, dict) or base.get("ref") != "main":
        return []
    if not isinstance(head, dict) or head.get("ref") != head_ref:
        return []
    if head_ref == FORMATTER_PREVIEW_BRANCH and (not base_sha or not head_sha):
        return []
    if base_sha and base.get("sha") != base_sha:
        return []
    if head_sha and head.get("sha") != head_sha:
        return []
    head_repo = head.get("repo")
    if not isinstance(head_repo, dict) or head_repo.get("full_name") != repository:
        return []
    body = pr.get("body") or ""
    if not any(marker in body for marker in (
        f"Refs #{authorized_issue}",
        f"Closes #{authorized_issue}",
        f"Fixes #{authorized_issue}",
    )):
        return []
    labels = {
        item.get("name")
        for item in (pr.get("labels") or [])
        if isinstance(item, dict)
    }
    if AUTHORIZATION_LABEL not in labels:
        return []

    events = fetch_all_events(repository, pr_number, token, get_json)
    label_events = [
        event for event in events
        if event.get("event") in {"labeled", "unlabeled"}
        and (event.get("label") or {}).get("name") == AUTHORIZATION_LABEL
    ]
    if not label_events:
        return []
    if any(not isinstance(event.get("created_at"), str) for event in label_events):
        return []
    latest = max(label_events, key=lambda event: (event["created_at"], event.get("id", 0)))
    if latest.get("event") != "labeled":
        return []
    actor = (latest.get("actor") or {}).get("login")
    if not actor:
        return []
    permission = get_json(
        f"https://api.github.com/repos/{repository}/collaborators/{actor}/permission",
        token,
    )
    if not isinstance(permission, dict) or permission.get("permission") not in {"admin", "maintain"}:
        return []
    return protected


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", default=os.environ.get("GITHUB_REPOSITORY", ""))
    parser.add_argument("--pr-number", type=int, required=True)
    parser.add_argument("--head", required=True)
    parser.add_argument("--base", required=True)
    parser.add_argument("--base-sha", default="")
    parser.add_argument("--head-sha", default="")
    parser.add_argument("--changed", default="")
    args = parser.parse_args(argv)
    token = os.environ.get("GITHUB_TOKEN", "")
    if not token:
        print("UNKNOWN: GITHUB_TOKEN is required to verify trusted PR metadata", file=sys.stderr)
        return 2
    if not args.repository or "/" not in args.repository:
        print("UNKNOWN: a valid owner/repository is required", file=sys.stderr)
        return 2
    try:
        allowed = authorized_paths(
            args.repository, args.pr_number, args.head, args.base,
            args.changed.splitlines(), token,
            base_sha=args.base_sha or None,
            head_sha=args.head_sha or None,
        )
    except (OSError, ValueError, RuntimeError, urllib.error.URLError) as exc:
        print(f"UNKNOWN: could not verify maintainer authorization: {exc}", file=sys.stderr)
        return 2
    print(json.dumps({"authorized": bool(allowed), "paths": allowed}, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
