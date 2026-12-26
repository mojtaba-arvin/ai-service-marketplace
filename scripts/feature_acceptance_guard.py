#!/usr/bin/env python3
"""Fail-closed, issue-scoped validation for feature_list.json acceptance updates."""
from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from urllib.error import URLError
from typing import Any

from work_item_guard_authorization import (
    AUTHORIZATION_LABEL,
    authorize_issue_scoped_protected_paths,
    fetch_all_events,
    request_json,
)

BRANCH = re.compile(r"^docs/issue-([1-9][0-9]*)-[a-z0-9]+(?:-[a-z0-9]+)*$")
FEATURE_ID = re.compile(r"^[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)*$")
ACCEPTANCE_FIELDS = "passes;verified_by;notes"
ALLOWED_FIELDS = frozenset({"passes", "verified_by", "notes"})
REQUIRED_FIELDS = frozenset({
    "id", "module", "title", "description", "acceptance", "depends_on",
    "size", "nature", "passes", "verified_by", "notes",
})


def marker_values(body: str, name: str) -> list[str]:
    prefix = name + ":"
    return [line.split(":", 1)[1].strip() for line in body.splitlines() if line.startswith(prefix)]


def parse_acceptance_scope(pr_body: str, issue_body: str) -> list[str] | None:
    p_ids = marker_values(pr_body, "Feature-Acceptance-IDs")
    i_ids = marker_values(issue_body, "Feature-Acceptance-IDs")
    p_fields = marker_values(pr_body, "Feature-Acceptance-Fields")
    i_fields = marker_values(issue_body, "Feature-Acceptance-Fields")
    if not any((p_ids, i_ids, p_fields, i_fields)):
        return None
    if len(p_ids) != 1 or len(i_ids) != 1 or len(p_fields) != 1 or len(i_fields) != 1:
        raise ValueError("acceptance scope markers must appear exactly once in both Issue and PR")
    if p_ids[0] != i_ids[0] or p_fields != i_fields or p_fields[0] != ACCEPTANCE_FIELDS:
        raise ValueError("Issue and PR acceptance scope markers do not match the allowed fields")
    ids = p_ids[0].split(";")
    if not ids or ids != sorted(set(ids)) or any(not FEATURE_ID.fullmatch(item) for item in ids):
        raise ValueError("Feature-Acceptance-IDs must be a sorted, unique list of valid feature IDs")
    return ids


def index_records(records: Any, label: str) -> tuple[dict[str, dict[str, Any]], list[str]]:
    if not isinstance(records, list):
        raise ValueError(f"{label} feature inventory must be a JSON array")
    indexed: dict[str, dict[str, Any]] = {}
    order: list[str] = []
    for record in records:
        if not isinstance(record, dict) or not isinstance(record.get("id"), str) or not record["id"].strip():
            raise ValueError(f"{label} contains a record without a non-empty id")
        feature_id = record["id"]
        if feature_id in indexed:
            raise ValueError(f"{label} contains duplicate feature id {feature_id}")
        indexed[feature_id] = record
        order.append(feature_id)
    return indexed, order


def validate_registration(before_records: Any, after_records: Any) -> list[str]:
    before, _ = index_records(before_records, "base")
    after, _ = index_records(after_records, "updated")
    removed = sorted(before.keys() - after.keys())
    changed = sorted(key for key in before.keys() & after.keys() if before[key] != after[key])
    added = sorted(after.keys() - before.keys())
    if removed or changed:
        raise ValueError(f"registration-only change removed={removed} modified_existing={changed}")
    if not added:
        raise ValueError("feature_list.json changed without adding a feature record")
    known_ids = set(after)
    for feature_id in added:
        record = after[feature_id]
        missing = sorted(REQUIRED_FIELDS - record.keys())
        if missing:
            raise ValueError(f"{feature_id} missing required fields: {missing}")
        if record["passes"] is not False or record["verified_by"] is not None:
            raise ValueError(f"new feature {feature_id} must remain passes=false and verified_by=null")
        for field in ("module", "title", "description", "notes"):
            if not isinstance(record[field], str) or not record[field].strip():
                raise ValueError(f"{feature_id} must define non-empty {field}")
        if record["size"] not in {"S", "M", "L"}:
            raise ValueError(f"{feature_id} has invalid size")
        for field in ("nature", "acceptance"):
            value = record[field]
            if not isinstance(value, list) or not value or not all(isinstance(item, str) and item.strip() for item in value):
                raise ValueError(f"{feature_id} must define non-empty {field}")
        if not isinstance(record["depends_on"], list) or not all(
            isinstance(item, str) and item in known_ids for item in record["depends_on"]
        ):
            raise ValueError(f"{feature_id} has unknown or invalid dependencies")
    return added


def validate_acceptance(
    before_records: Any, after_records: Any, feature_ids: list[str], verified_by: str
) -> None:
    before, before_order = index_records(before_records, "base")
    after, after_order = index_records(after_records, "updated")
    if before_order != after_order or before.keys() != after.keys():
        raise ValueError("acceptance updates may not add, remove, or reorder feature records")
    if not feature_ids or not set(feature_ids).issubset(before):
        raise ValueError("every authorized feature ID must exist in both inventories")
    if not verified_by:
        raise ValueError("the maintainer label actor is required as verified_by")
    for feature_id in before_order:
        old, new = before[feature_id], after[feature_id]
        if feature_id not in feature_ids:
            if old != new:
                raise ValueError(f"unlisted feature {feature_id} was modified")
            continue
        if old.keys() != new.keys():
            raise ValueError(f"{feature_id} fields may not be added or removed")
        if any(old[key] != new[key] for key in old if key not in ALLOWED_FIELDS):
            raise ValueError(f"{feature_id} contains a non-acceptance field change")
        if old.get("passes") is not False or old.get("verified_by") is not None:
            raise ValueError(f"{feature_id} must transition from unaccepted state")
        if new.get("passes") is not True or new.get("verified_by") != verified_by:
            raise ValueError(f"{feature_id} must be accepted by the maintainer who applied the authorization label")
        old_notes, new_notes = old.get("notes"), new.get("notes")
        if not isinstance(old_notes, str) or not isinstance(new_notes, str):
            raise ValueError(f"{feature_id} acceptance notes must be strings")
        if not new_notes.strip() or new_notes == old_notes or not new_notes.startswith(old_notes):
            raise ValueError(f"{feature_id} must append non-empty evidence without deleting prior notes")


def read_json_at_ref(ref: str) -> Any:
    raw = subprocess.check_output(["git", "show", f"{ref}:feature_list.json"], text=True)
    return json.loads(raw)


def latest_authorizing_actor(repository: str, pr_number: int, token: str) -> str:
    events = fetch_all_events(repository, pr_number, token, request_json)
    relevant = [
        event for event in events
        if event.get("event") in {"labeled", "unlabeled"}
        and (event.get("label") or {}).get("name") == AUTHORIZATION_LABEL
    ]
    if not relevant:
        raise ValueError("no maintainer authorization label event was found")
    latest = max(relevant, key=lambda event: (event.get("created_at", ""), event.get("id", 0)))
    actor = (latest.get("actor") or {}).get("login")
    if latest.get("event") != "labeled" or not actor:
        raise ValueError("the latest maintainer authorization label event is not an active admin/maintainer label")
    return actor


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", required=True)
    parser.add_argument("--pr-number", type=int, required=True)
    parser.add_argument("--head-ref", required=True)
    parser.add_argument("--base-ref", required=True)
    parser.add_argument("--base-sha", required=True)
    parser.add_argument("--head-sha", required=True)
    parser.add_argument("--base-git-ref", required=True)
    parser.add_argument("--head-git-ref", required=True)
    parser.add_argument("--changed", required=True)
    args = parser.parse_args(argv)
    token = os.environ.get("GITHUB_TOKEN", "")
    if not token:
        print("UNKNOWN: GITHUB_TOKEN is required to verify the Issue/PR authorization", file=sys.stderr)
        return 2
    try:
        if args.base_ref != "main" or "feature_list.json" not in args.changed.splitlines():
            raise ValueError("feature acceptance validation requires a main-based feature_list.json PR")
        if not re.fullmatch(r"[0-9a-f]{40}", args.base_sha) or not re.fullmatch(r"[0-9a-f]{40}", args.head_sha):
            raise ValueError("exact base and head SHAs are required")
        match = BRANCH.fullmatch(args.head_ref)
        if not match:
            raise ValueError("feature acceptance changes require a canonical docs/issue-N branch")
        issue_number = int(match.group(1))
        if subprocess.check_output(["git", "rev-parse", args.base_git_ref], text=True).strip() != args.base_sha:
            raise ValueError("base Git ref does not match the supplied exact base SHA")
        if subprocess.check_output(["git", "rev-parse", args.head_git_ref], text=True).strip() != args.head_sha:
            raise ValueError("head Git ref does not match the supplied exact head SHA")

        api = f"https://api.github.com/repos/{args.repository}"
        pr = request_json(f"{api}/pulls/{args.pr_number}", token)
        issue = request_json(f"{api}/issues/{issue_number}", token)
        base, head = pr.get("base") or {}, pr.get("head") or {}
        if pr.get("state") != "open" or pr.get("number") != args.pr_number:
            raise ValueError("the exact acceptance PR must remain open")
        if base.get("ref") != "main" or base.get("sha") != args.base_sha:
            raise ValueError("the PR base does not match the exact main SHA")
        if head.get("ref") != args.head_ref or head.get("sha") != args.head_sha:
            raise ValueError("the PR head does not match the exact branch and SHA")
        if (head.get("repo") or {}).get("full_name") != args.repository or (base.get("repo") or {}).get("full_name") != args.repository:
            raise ValueError("acceptance PR must use branches from the same repository")
        if issue.get("state") != "open" or issue.get("number") != issue_number or "pull_request" in issue:
            raise ValueError("the exact acceptance Issue must remain open")
        pr_body, issue_body = pr.get("body") or "", issue.get("body") or ""
        if not any(line.strip() in {f"Refs #{issue_number}", f"Closes #{issue_number}", f"Fixes #{issue_number}"} for line in pr_body.splitlines()):
            raise ValueError("the PR must link its exact acceptance Issue")

        before = read_json_at_ref(args.base_git_ref)
        after = read_json_at_ref(args.head_git_ref)
        scope = parse_acceptance_scope(pr_body, issue_body)
        if scope is None:
            added = validate_registration(before, after)
            print(f"Validated {len(added)} additive unaccepted feature record(s): {', '.join(added)}")
            return 0

        authorized = authorize_issue_scoped_protected_paths(
            args.repository, args.pr_number, args.head_ref, args.base_ref,
            ["feature_list.json"], token, request_json,
            base_sha=args.base_sha, head_sha=args.head_sha,
        )
        if authorized != ["feature_list.json"]:
            raise ValueError("feature acceptance requires exact issue-scoped maintainer authorization for feature_list.json")
        actor = latest_authorizing_actor(args.repository, args.pr_number, token)
        validate_acceptance(before, after, scope, actor)
        print(f"Validated maintainer acceptance for {', '.join(scope)} by {actor}")
        return 0
    except (OSError, ValueError, RuntimeError, URLError, subprocess.CalledProcessError, json.JSONDecodeError) as exc:
        print(f"feature acceptance guard failed closed: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
