#!/usr/bin/env python3
"""Fail-closed authorization for the exact reviewed Bootstrap Template Update PR."""
from __future__ import annotations
import argparse, base64, hashlib, json, os, re, sys, urllib.error, urllib.request
from collections.abc import Callable
from datetime import datetime
from typing import Any

AUTHORIZATION_LABEL = "needs-human"
AUTHORIZATION_ISSUE, TRACKING_ISSUE = 933, 962
GATEWAY_REPOSITORY = "mojtaba-arvin/github-agent-gateway"
ACTIVE_PR_RE = re.compile(r"(?m)^Template-Update-PR: ([1-9][0-9]*)$")
ACTIVE_BRANCH_RE = re.compile(r"(?m)^Template-Update-Branch: ([A-Za-z0-9._/-]+)$")
PREVIEW_ISSUE_RE = re.compile(r"(?m)^Gateway-Preview-Request: #([1-9][0-9]*)$")
PREVIEW_ID_RE = re.compile(r"(?m)^Gateway-Preview-Request-ID: ([A-Za-z0-9._-]+)$")


def is_template_update_branch(head_ref: str) -> bool:
    return bool(re.fullmatch(r"chore/issue-962-template-update-[a-z0-9][a-z0-9._-]*", head_ref))
SOURCE_REPOSITORY = "mojtaba-arvin/github-repository-bootstrap"
SOURCE_SHA = "41b015994c617fd1921d79c96daf1fc04fef08c6"
GATEWAY_CHILD_PATHS = frozenset({
    ".github/agent-capabilities.md",
    ".github/agent-gateway-skill.json",
    ".github/agent-gateway.json",
})
PLAN_RE = re.compile(r"(?m)^Template-Plan-Digest: ([0-9a-f]{64})$")
MANIFEST_RE = re.compile(r"(?m)^Template-Manifest-SHA256: ([0-9a-f]{64})$")
BASE_RE = re.compile(r"(?m)^Template-Destination-Base-SHA: ([0-9a-f]{40})$")


def request_json(url: str, token: str) -> Any:
    request = urllib.request.Request(url, headers={
        "Accept": "application/vnd.github+json",
        "Authorization": "Bearer " + token,
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "template-update-authorization",
    })
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.loads(response.read().decode("utf-8"))


def timestamp(value: Any) -> datetime:
    if not isinstance(value, str):
        raise ValueError("GitHub timestamp is missing")
    parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if parsed.tzinfo is None:
        raise ValueError("GitHub timestamp has no timezone")
    return parsed


def safe_path(path: Any) -> bool:
    if not isinstance(path, str) or not path or path.startswith("/") or "\\" in path:
        return False
    if any(ord(c) < 32 or ord(c) == 127 for c in path):
        return False
    return all(part not in {"", ".", ".."} for part in path.split("/"))


def fetch_all(repo: str, endpoint: str, token: str,
              get_json: Callable[[str, str], Any]) -> list[dict[str, Any]]:
    result, page = [], 1
    while True:
        batch = get_json(
            f"https://api.github.com/repos/{repo}/{endpoint}?per_page=100&page={page}", token
        )
        if not isinstance(batch, list) or any(not isinstance(x, dict) for x in batch):
            raise RuntimeError(f"Malformed GitHub response for {endpoint}")
        result.extend(batch)
        if len(batch) < 100:
            return result
        page += 1


def read_manifest(repo: str, ref: str, token: str,
                  get_json: Callable[[str, str], Any]) -> tuple[dict[str, Any], bytes]:
    response = get_json(
        f"https://api.github.com/repos/{repo}/contents/bootstrap-manifest.json?ref={ref}", token
    )
    if (not isinstance(response, dict) or response.get("path") != "bootstrap-manifest.json"
            or response.get("encoding") != "base64" or not isinstance(response.get("content"), str)):
        raise RuntimeError("Manifest is not readable base64 content")
    encoded = "".join(response["content"].split())
    raw = base64.b64decode(encoded, validate=True)
    manifest = json.loads(raw.decode("utf-8"))
    if not isinstance(manifest, dict):
        raise RuntimeError("Manifest root must be an object")
    return manifest, raw


def issue_paths(body: str) -> list[str]:
    line = next((x for x in body.splitlines() if x.startswith("- Paths:")), "")
    if not line:
        return []
    return [x.strip().replace(chr(96), "") for x in line[len("- Paths:"):].split(",")]



def gateway_preview_ready(
    request_issue_number: int,
    request_id: str,
    repository: str,
    pr_number: int,
    head_ref: str,
    head_sha: str,
    base_sha: str,
    plan_digest: str,
    token: str,
    get_json: Callable[[str, str], Any],
) -> bool:
    """Require the exact GH-021 read-only Preview request and successful result."""
    request_issue = get_json(
        f"https://api.github.com/repos/{GATEWAY_REPOSITORY}/issues/{request_issue_number}",
        token,
    )
    if not isinstance(request_issue, dict):
        return False
    request_body = request_issue.get("body") or ""
    marker = "gateway-request:v1"
    if marker not in request_body:
        return False
    try:
        request_payload = json.loads(request_body.split(marker, 1)[1].strip())
    except json.JSONDecodeError:
        return False
    if not isinstance(request_payload, dict):
        return False
    params = request_payload.get("params")
    target = request_payload.get("target")
    if not isinstance(params, dict) or not isinstance(target, dict):
        return False
    existing = params.get("existing_pr")
    if not isinstance(existing, dict):
        return False
    if (
        request_payload.get("request_id") != request_id
        or request_payload.get("operation") != "bootstrap.adoption"
        or target.get("repository") != repository
        or params.get("operation") != "template_update_preview"
        or params.get("source_commit") != SOURCE_SHA
        or existing.get("pull_request_number") != pr_number
        or existing.get("tracking_issue_number") != TRACKING_ISSUE
        or existing.get("head_branch") != head_ref
        or existing.get("head_sha") != head_sha
    ):
        return False

    comments = fetch_all(
        GATEWAY_REPOSITORY, f"issues/{request_issue_number}/comments", token, get_json
    )
    for comment in reversed(comments):
        comment_body = comment.get("body") or ""
        if "gateway-result:v1" not in comment_body or "JSON result:" not in comment_body:
            continue
        try:
            result = json.loads(comment_body.split("JSON result:", 1)[1].strip())
        except json.JSONDecodeError:
            continue
        if not isinstance(result, dict):
            continue
        data = result.get("data")
        if not isinstance(data, dict):
            continue
        serialized = json.dumps(result, sort_keys=True)
        if (
            result.get("status") != "ok"
            or result.get("capability_id") != "GH-021"
            or result.get("operation") != "bootstrap.adoption"
            or result.get("request_id") != request_id
            or result.get("repository") != repository
            or data.get("adoption_status") != "TEMPLATE_UPDATE_READY"
            or data.get("template_update_mode") != "preview"
            or data.get("repository") != repository
            or data.get("source_repository") != SOURCE_REPOSITORY
            or data.get("source_commit") != SOURCE_SHA
            or data.get("destination_base_sha") != base_sha
            or data.get("plan_digest") != plan_digest
            or plan_digest not in serialized
            or SOURCE_SHA not in serialized
            or base_sha not in serialized
            or data.get("no_writes") is not True
            or data.get("writes_performed") is not False
        ):
            continue
        return True
    return False


def authorized_paths(repository: str, pr_number: int, head_ref: str, base_ref: str,
                     changed: list[str], token: str,
                     get_json: Callable[[str, str], Any] = request_json, *,
                     base_sha: str | None = None, head_sha: str | None = None) -> list[str]:
    """Authorize only the exact reviewed PR, pinned source, manifest, paths and approval."""
    if (repository != "mojtaba-arvin/ai-service-marketplace" or base_ref != "main"
            or not base_sha or not head_sha
            or not re.fullmatch(r"[0-9a-f]{40}", base_sha)
            or not re.fullmatch(r"[0-9a-f]{40}", head_sha)
            or not changed or len(changed) != len(set(changed))
            or any(not safe_path(x) for x in changed)):
        return []

    tracking = get_json(
        f"https://api.github.com/repos/{repository}/issues/{TRACKING_ISSUE}", token
    )
    if (not isinstance(tracking, dict) or tracking.get("state") != "open"
            or tracking.get("title") != "[Template update] Apply baseline 41b015994c61"):
        return []
    tracking_body = tracking.get("body") or ""
    active_prs, active_branches = ACTIVE_PR_RE.findall(tracking_body), ACTIVE_BRANCH_RE.findall(tracking_body)
    preview_issues, preview_ids = PREVIEW_ISSUE_RE.findall(tracking_body), PREVIEW_ID_RE.findall(tracking_body)
    if (len(active_prs) != 1 or len(active_branches) != 1
            or len(preview_issues) != 1 or len(preview_ids) != 1
            or pr_number != int(active_prs[0]) or head_ref != active_branches[0]):
        return []

    pr = get_json(f"https://api.github.com/repos/{repository}/pulls/{pr_number}", token)
    if not isinstance(pr, dict) or pr.get("state") != "open" or pr.get("number") != pr_number:
        return []
    base, head = pr.get("base"), pr.get("head")
    if (not isinstance(base, dict) or base.get("ref") != "main" or base.get("sha") != base_sha
            or not isinstance(base.get("repo"), dict) or base["repo"].get("full_name") != repository
            or not isinstance(head, dict) or head.get("ref") != head_ref
            or head.get("sha") != head_sha or not isinstance(head.get("repo"), dict)
            or head["repo"].get("full_name") != repository):
        return []

    body = pr.get("body") or ""
    plans, manifests, bases = PLAN_RE.findall(body), MANIFEST_RE.findall(body), BASE_RE.findall(body)
    required = {
        "Template-Update: v1",
        f"Template-Source-Repository: {SOURCE_REPOSITORY}",
        f"Template-Source-SHA: {SOURCE_SHA}",
        f"Process issue: #{TRACKING_ISSUE}",
        f"Closes #{TRACKING_ISSUE}",
        f"Refs #{AUTHORIZATION_ISSUE}",
    }
    if not required.issubset(set(body.splitlines())) or len(plans) != 1 or len(manifests) != 1 or bases != [base_sha]:
        return []

    auth_issue = get_json(
        f"https://api.github.com/repos/{repository}/issues/{AUTHORIZATION_ISSUE}", token
    )
    if not isinstance(auth_issue, dict) or auth_issue.get("state") != "open":
        return []
    if (f"Immutable source commit: {chr(96)}{SOURCE_SHA}{chr(96)}" not in tracking_body
            or f"template-update-source:{SOURCE_SHA}" not in tracking_body
            or plans[0] not in tracking_body or manifests[0] not in tracking_body
            or base_sha not in tracking_body):
        return []
    if not gateway_preview_ready(
        int(preview_issues[0]), preview_ids[0], repository, pr_number, head_ref,
        head_sha, base_sha, plans[0], token, get_json,
    ):
        return []

    listed = issue_paths(tracking_body)
    files = fetch_all(repository, f"pulls/{pr_number}/files", token, get_json)
    actual = []
    for item in files:
        path = item.get("filename")
        if (not safe_path(path) or item.get("status") not in {"added", "modified"}
                or item.get("previous_filename") is not None):
            return []
        actual.append(path)
    if (not actual or len(actual) != len(set(actual)) or sorted(actual) != sorted(changed)
            or sorted(actual) != sorted(listed) or "bootstrap-manifest.json" not in actual):
        return []

    source, _ = read_manifest(SOURCE_REPOSITORY, SOURCE_SHA, token, get_json)
    if (source.get("schema_version") != 2 or source.get("repository") != SOURCE_REPOSITORY
            or source.get("profile") != "standard-agent"):
        return []
    source_paths = source.get("desired_state", {}).get("managed_paths")
    if not isinstance(source_paths, dict) or not source_paths:
        return []
    target, raw = read_manifest(repository, head_sha, token, get_json)
    if hashlib.sha256(raw).hexdigest() != manifests[0]:
        return []
    if (target.get("schema_version") != 2 or target.get("repository") != repository
            or target.get("profile") != "standard-agent"):
        return []
    target_paths = target.get("desired_state", {}).get("managed_paths")
    if not isinstance(target_paths, dict):
        return []
    for path in actual:
        if path == "bootstrap-manifest.json":
            continue
        old, new = source_paths.get(path), target_paths.get(path)
        if not isinstance(old, dict) or not isinstance(new, dict):
            return []
        owners = (old.get("owner"), new.get("owner"))
        if owners == ("bootstrap-managed", "bootstrap-managed"):
            continue
        if path in GATEWAY_CHILD_PATHS and owners == ("externally-managed", "externally-managed"):
            continue
        return []

    labels = {x.get("name") for x in (pr.get("labels") or []) if isinstance(x, dict)}
    if AUTHORIZATION_LABEL not in labels:
        return []
    events = [
        x for x in fetch_all(repository, f"issues/{pr_number}/events", token, get_json)
        if x.get("event") in {"labeled", "unlabeled"}
        and (x.get("label") or {}).get("name") == AUTHORIZATION_LABEL
    ]
    if not events or any(not isinstance(x.get("created_at"), str) for x in events):
        return []
    latest = max(events, key=lambda x: (timestamp(x["created_at"]), int(x.get("id", 0))))
    if latest.get("event") != "labeled":
        return []
    actor = (latest.get("actor") or {}).get("login")
    if not isinstance(actor, str) or not actor:
        return []
    head_commit = get_json(f"https://api.github.com/repos/{repository}/commits/{head_sha}", token)
    base_commit = get_json(f"https://api.github.com/repos/{repository}/commits/{base_sha}", token)
    approval = timestamp(latest["created_at"])
    if (approval <= max(timestamp(head_commit["commit"]["committer"]["date"]),
                        timestamp(base_commit["commit"]["committer"]["date"]))
            or approval < timestamp(pr["updated_at"])):
        return []
    permission = get_json(
        f"https://api.github.com/repos/{repository}/collaborators/{actor}/permission", token
    )
    if not isinstance(permission, dict) or permission.get("permission") not in {"admin", "maintain"}:
        return []
    return sorted(actual)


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
    if not token or "/" not in args.repository:
        print("UNKNOWN: GITHUB_TOKEN and owner/repository are required", file=sys.stderr)
        return 2
    try:
        allowed = authorized_paths(
            args.repository, args.pr_number, args.head, args.base, args.changed.splitlines(),
            token, base_sha=args.base_sha or None, head_sha=args.head_sha or None,
        )
    except (OSError, ValueError, RuntimeError, urllib.error.URLError) as exc:
        print(f"UNKNOWN: could not verify Template Update authorization: {exc}", file=sys.stderr)
        return 2
    print(json.dumps({"authorized": bool(allowed), "paths": allowed}, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
