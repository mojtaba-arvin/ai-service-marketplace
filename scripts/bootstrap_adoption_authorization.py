#!/usr/bin/env python3
"""Fail-closed, pinned-manifest authorization for one Bootstrap adoption PR."""
from __future__ import annotations

import argparse
import base64
import json
import os
import re
import sys
import urllib.error
import urllib.request
from collections.abc import Callable
from datetime import datetime
from typing import Any

AUTHORIZED_ISSUE = 764
AUTHORIZATION_LABEL = "needs-human"
BOOTSTRAP_SOURCE_REPOSITORY = "mojtaba-arvin/github-repository-bootstrap"
BOOTSTRAP_SOURCE_SHA = "e4cdb66c3d8448b5be474eb2c6f141390f314a8e"
BOOTSTRAP_BRANCH_RE = re.compile(r"^feat/issue-(?P<issue>[1-9][0-9]*)-bootstrap-adoption-(?P<source>[0-9a-f]{12})$")
AUTHORIZED_BRANCH = f"feat/issue-764-bootstrap-adoption-{BOOTSTRAP_SOURCE_SHA[:12]}"
BOOTSTRAP_MANIFEST_PATH = "bootstrap-manifest.json"
BOOTSTRAP_INTENT = "Bootstrap-Adoption: v1"
PLAN_DIGEST_RE = re.compile(r"(?m)^Bootstrap-Plan-Digest: ([0-9a-f]{64})$")
SOURCE_SHA_RE = re.compile(r"(?m)^Bootstrap-Source-SHA: ([0-9a-f]{40})$")
DESTINATION_SHA_RE = re.compile(r"(?m)^Bootstrap-Destination-Base-SHA: ([0-9a-f]{40})$")
PROFILE_RE = re.compile(r"(?m)^Bootstrap-Profile: (standard-agent)$")
PROCESS_ISSUE_RE = re.compile(r"(?m)^Process issue: #([1-9][0-9]*)$")
CLOSES_ISSUE_RE = re.compile(r"(?m)^Closes #([1-9][0-9]*)$")
ISSUE_LINK_RE = re.compile(r"(?m)^\s*(?:Refs|Closes|Fixes)\s+#764\b")
EXCLUDED_TEMPLATE_PATHS = frozenset({
    ".github/workflows/initialize-template.yml",
    "scripts/github-repository-bootstrap/initialize-template-ci.sh",
    "scripts/github-repository-bootstrap/initialize_template.py",
    "scripts/github-repository-bootstrap/gateway_attestation.py",
    "scripts/check_trusted_actor_policy.py",
    ".github/workflows/work-item-guard.yml",
    ".github/workflows/ci.yml",
    "scripts/work_item_guard.py",
    "scripts/work_item_guard_authorization.py",
    "scripts/bootstrap_adoption_authorization.py",
})
EXPLICIT_ADOPTION_PATHS = frozenset({
    "AGENTS.md",
    "bootstrap-manifest.json",
    ".github/agent-gateway.json",
    ".github/agent-gateway-skill.json",
    ".github/agent-capabilities.md",
})


def request_json(url: str, token: str) -> Any:
    request = urllib.request.Request(
        url,
        headers={
            "Accept": "application/vnd.github+json",
            "Authorization": "Bearer " + token,
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "bootstrap-adoption-authorization",
        },
    )
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.loads(response.read().decode("utf-8"))


def parse_timestamp(value: Any) -> datetime:
    if not isinstance(value, str):
        raise ValueError("GitHub timestamp is missing or malformed")
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError as exc:
        raise ValueError("GitHub timestamp is malformed") from exc
    if parsed.tzinfo is None:
        raise ValueError("GitHub timestamp must include a timezone")
    return parsed



def bootstrap_adoption_tracking_issue_number(head_ref: str) -> int | None:
    """Return the process Issue encoded by the canonical Bootstrap-generated branch."""
    if not isinstance(head_ref, str):
        return None
    match = BOOTSTRAP_BRANCH_RE.fullmatch(head_ref)
    if not match or match.group("source") != BOOTSTRAP_SOURCE_SHA[:12]:
        return None
    return int(match.group("issue"))


def is_bootstrap_adoption_branch(head_ref: str) -> bool:
    return bootstrap_adoption_tracking_issue_number(head_ref) is not None


def safe_path(path: Any) -> bool:
    if (
        not isinstance(path, str)
        or not path
        or path.startswith("/")
        or "\\" in path
        or any(ord(character) < 32 or ord(character) == 127 for character in path)
    ):
        return False
    parts = path.split("/")
    return all(part not in {"", ".", ".."} for part in parts)


def fetch_all(repository: str, endpoint: str, token: str,
              get_json: Callable[[str, str], Any]) -> list[dict[str, Any]]:
    items: list[dict[str, Any]] = []
    page = 1
    while True:
        batch = get_json(
            f"https://api.github.com/repos/{repository}/{endpoint}"
            f"?per_page=100&page={page}",
            token,
        )
        if not isinstance(batch, list):
            raise RuntimeError(f"GitHub API returned a non-list response for {endpoint}")
        if any(not isinstance(item, dict) for item in batch):
            raise RuntimeError(f"GitHub API returned malformed items for {endpoint}")
        items.extend(batch)
        if len(batch) < 100:
            return items
        page += 1


def pinned_manifest_allowlist(token: str,
                              get_json: Callable[[str, str], Any]) -> frozenset[str]:
    url = (
        f"https://api.github.com/repos/{BOOTSTRAP_SOURCE_REPOSITORY}/contents/"
        f"{BOOTSTRAP_MANIFEST_PATH}?ref={BOOTSTRAP_SOURCE_SHA}"
    )
    response = get_json(url, token)
    if not isinstance(response, dict):
        raise RuntimeError("Pinned Bootstrap manifest response is not an object")
    if response.get("path") != BOOTSTRAP_MANIFEST_PATH:
        raise RuntimeError("Pinned Bootstrap manifest path mismatch")
    if response.get("encoding") != "base64" or not isinstance(response.get("content"), str):
        raise RuntimeError("Pinned Bootstrap manifest is not readable base64 content")
    try:
        raw = base64.b64decode(response["content"], validate=False).decode("utf-8")
        manifest = json.loads(raw)
    except (ValueError, UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise RuntimeError("Pinned Bootstrap manifest cannot be decoded") from exc
    if (
        not isinstance(manifest, dict)
        or manifest.get("schema_version") != 2
        or manifest.get("repository") != BOOTSTRAP_SOURCE_REPOSITORY
        or manifest.get("profile") != "standard-agent"
    ):
        raise RuntimeError("Pinned Bootstrap manifest identity/schema mismatch")
    desired_state = manifest.get("desired_state")
    if not isinstance(desired_state, dict):
        raise RuntimeError("Pinned Bootstrap manifest has no desired-state object")
    managed = desired_state.get("managed_paths")
    if not isinstance(managed, dict) or not managed:
        raise RuntimeError("Pinned Bootstrap manifest has no managed-path inventory")

    paths: set[str] = set()
    for path, entry in managed.items():
        if not isinstance(path, str) or not isinstance(entry, dict):
            raise RuntimeError("Pinned Bootstrap manifest contains an invalid managed-path entry")
        if entry.get("owner") == "bootstrap-managed":
            if not safe_path(path):
                raise RuntimeError("Pinned Bootstrap manifest contains an unsafe Bootstrap-managed path")
            if path not in EXCLUDED_TEMPLATE_PATHS and not path.startswith("tests/spec/"):
                paths.add(path)
    paths.update(EXPLICIT_ADOPTION_PATHS)
    if not paths:
        raise RuntimeError("Pinned Bootstrap manifest produced an empty allowlist")
    return frozenset(paths)


def fetch_label_events(repository: str, pr_number: int, token: str,
                       get_json: Callable[[str, str], Any]) -> list[dict[str, Any]]:
    return [
        event for event in fetch_all(
            repository, f"issues/{pr_number}/events", token, get_json
        )
        if event.get("event") in {"labeled", "unlabeled"}
        and (event.get("label") or {}).get("name") == AUTHORIZATION_LABEL
    ]


def authorized_paths(
    repository: str,
    pr_number: int,
    head_ref: str,
    base_ref: str,
    changed: list[str],
    token: str,
    get_json: Callable[[str, str], Any] = request_json,
    *,
    base_sha: str | None = None,
    head_sha: str | None = None,
) -> list[str]:
    """Return all changed paths only after fresh, exact-PR Maintainer approval."""
    if not changed:
        return []
    tracking_issue_number = bootstrap_adoption_tracking_issue_number(head_ref)
    if tracking_issue_number is None or base_ref != "main":
        return []
    if not base_sha or not head_sha:
        return []
    if not re.fullmatch(r"[0-9a-f]{40}", base_sha) or not re.fullmatch(r"[0-9a-f]{40}", head_sha):
        return []
    if len(changed) != len(set(changed)) or any(not safe_path(path) for path in changed):
        return []

    pr = get_json(
        f"https://api.github.com/repos/{repository}/pulls/{pr_number}", token
    )
    if not isinstance(pr, dict) or pr.get("state") != "open" or pr.get("number") != pr_number:
        return []
    base = pr.get("base")
    head = pr.get("head")
    if (
        not isinstance(base, dict)
        or base.get("ref") != "main"
        or base.get("sha") != base_sha
        or not isinstance(base.get("repo"), dict)
        or base["repo"].get("full_name") != repository
    ):
        return []
    if (
        not isinstance(head, dict)
        or head.get("ref") != head_ref
        or head.get("sha") != head_sha
        or not isinstance(head.get("repo"), dict)
        or head["repo"].get("full_name") != repository
    ):
        return []

    body = pr.get("body") or ""
    source_markers = SOURCE_SHA_RE.findall(body)
    digest_markers = PLAN_DIGEST_RE.findall(body)
    destination_markers = DESTINATION_SHA_RE.findall(body)
    profile_markers = PROFILE_RE.findall(body)
    process_issue_markers = PROCESS_ISSUE_RE.findall(body)
    closes_issue_markers = CLOSES_ISSUE_RE.findall(body)
    if (
        body.splitlines().count(BOOTSTRAP_INTENT) != 1
        or ISSUE_LINK_RE.search(body) is None
        or source_markers != [BOOTSTRAP_SOURCE_SHA]
        or len(digest_markers) != 1
        or destination_markers != [base_sha]
        or profile_markers != ["standard-agent"]
        or process_issue_markers != [str(tracking_issue_number)]
        or closes_issue_markers != [str(tracking_issue_number)]
    ):
        return []

    issue = get_json(
        f"https://api.github.com/repos/{repository}/issues/{AUTHORIZED_ISSUE}", token
    )
    if not isinstance(issue, dict) or issue.get("state") != "open":
        return []

    tracking_issue = get_json(
        f"https://api.github.com/repos/{repository}/issues/{tracking_issue_number}", token
    )
    expected_title = f"[Bootstrap adoption] Add shared baseline ({BOOTSTRAP_SOURCE_SHA[:12]})"
    marker = (
        f"bootstrap-adoption-source:{BOOTSTRAP_SOURCE_SHA}:"
        f"destination:{base_sha}:profile:standard-agent"
    )
    tracking_labels = {
        item.get("name")
        for item in (tracking_issue.get("labels") or [])
        if isinstance(item, dict)
    } if isinstance(tracking_issue, dict) else set()
    if (
        not isinstance(tracking_issue, dict)
        or tracking_issue.get("number") != tracking_issue_number
        or tracking_issue.get("state") != "open"
        or tracking_issue.get("title") != expected_title
        or "kind:process" not in tracking_labels
        or marker not in (tracking_issue.get("body") or "")
    ):
        return []

    files = fetch_all(repository, f"pulls/{pr_number}/files", token, get_json)
    file_paths: list[str] = []
    for item in files:
        path = item.get("filename")
        if not safe_path(path) or item.get("status") not in {"added", "modified"}:
            return []
        if item.get("previous_filename") is not None:
            return []
        file_paths.append(path)
    if not file_paths or len(file_paths) != len(set(file_paths)):
        return []
    if "bootstrap-manifest.json" not in file_paths:
        return []
    if sorted(file_paths) != sorted(changed):
        return []

    allowlist = pinned_manifest_allowlist(token, get_json)
    if any(path not in allowlist for path in file_paths):
        return []

    labels = {
        item.get("name")
        for item in (pr.get("labels") or [])
        if isinstance(item, dict)
    }
    if AUTHORIZATION_LABEL not in labels:
        return []

    label_events = fetch_label_events(repository, pr_number, token, get_json)
    if not label_events:
        return []
    if any(not isinstance(event.get("created_at"), str) for event in label_events):
        return []
    try:
        latest = max(
            label_events,
            key=lambda event: (
                parse_timestamp(event["created_at"]),
                int(event.get("id", 0)),
            ),
        )
    except (TypeError, ValueError) as exc:
        raise RuntimeError("Maintainer label event history is malformed") from exc
    if latest.get("event") != "labeled":
        return []
    actor = (latest.get("actor") or {}).get("login")
    if not isinstance(actor, str) or not actor:
        return []

    head_commit = get_json(
        f"https://api.github.com/repos/{repository}/commits/{head_sha}", token
    )
    base_commit = get_json(
        f"https://api.github.com/repos/{repository}/commits/{base_sha}", token
    )
    try:
        approval_time = parse_timestamp(latest["created_at"])
        head_time = parse_timestamp(head_commit["commit"]["committer"]["date"])
        base_time = parse_timestamp(base_commit["commit"]["committer"]["date"])
        pr_updated_time = parse_timestamp(pr["updated_at"])
    except (KeyError, TypeError, ValueError) as exc:
        raise RuntimeError("Could not bind Maintainer approval to current PR/base commits and metadata") from exc
    if approval_time <= max(head_time, base_time) or approval_time < pr_updated_time:
        return []

    permission = get_json(
        f"https://api.github.com/repos/{repository}/collaborators/{actor}/permission",
        token,
    )
    if not isinstance(permission, dict) or permission.get("permission") not in {"admin", "maintain"}:
        return []
    return sorted(file_paths)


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
            args.repository,
            args.pr_number,
            args.head,
            args.base,
            args.changed.splitlines(),
            token,
            base_sha=args.base_sha or None,
            head_sha=args.head_sha or None,
        )
    except (OSError, ValueError, RuntimeError, urllib.error.URLError) as exc:
        print(f"UNKNOWN: could not verify Bootstrap adoption authorization: {exc}", file=sys.stderr)
        return 2
    print(json.dumps({"authorized": bool(allowed), "paths": allowed}, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
