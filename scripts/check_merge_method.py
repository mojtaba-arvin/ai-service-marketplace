#!/usr/bin/env python3
"""Reject squash auto-merge when a PR contains a bot branch-sync merge commit."""
from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.request


BOT_MARKERS = (
    "[bot]", "ai agent", "ai-agent", "agent bot", "agent assistant",
    "copilot", "claude", "cursor", "windsurf", "codex", "chatgpt",
    "gemini", "openai", "gpt", "ai assistant", "assistant bot",
)


def is_bot_identity(name: str, email: str, account: dict | None) -> bool:
    account = account or {}
    login = account.get("login") or ""
    account_type = account.get("type") or ""
    if account_type.lower() == "bot" or login.lower().endswith("[bot]"):
        return True
    identity = f"{name} {email} {login}".lower()
    return any(marker in identity for marker in BOT_MARKERS)


def is_bot_sync_merge(item: dict, base_branch: str) -> bool:
    commit = item.get("commit")
    if not isinstance(commit, dict):
        return False
    parents = item.get("parents")
    if not isinstance(parents, list) or len(parents) < 2:
        return False

    author = commit.get("author") or {}
    committer = commit.get("committer") or {}
    if not isinstance(author, dict) or not isinstance(committer, dict):
        return False
    bot_authored = is_bot_identity(
        author.get("name") or "", author.get("email") or "", item.get("author")
    )
    bot_committed = is_bot_identity(
        committer.get("name") or "", committer.get("email") or "", item.get("committer")
    )
    if not (bot_authored or bot_committed):
        return False

    message = commit.get("message") or ""
    if not isinstance(message, str):
        return False
    # GitHub's update-branch operation records a merge of the PR base into
    # the PR head. Match the actual base branch; do not classify arbitrary
    # bot merge commits as branch synchronization.
    patterns = (
        rf"^Merge branch ['\"]{re.escape(base_branch)}['\"] into ",
        rf"^Merge remote-tracking branch ['\"]origin/{re.escape(base_branch)}['\"] into ",
    )
    return any(re.match(pattern, message) for pattern in patterns)


def validate_payload(pr: dict, commits: list[dict]) -> list[str]:
    if not isinstance(pr, dict):
        return ["GitHub returned an invalid pull request payload"]
    if not isinstance(commits, list) or not commits:
        return ["GitHub returned no pull request commits; refusing to pass an empty result"]
    base = pr.get("base") or {}
    base_branch = base.get("ref") if isinstance(base, dict) else None
    if not isinstance(base_branch, str) or not base_branch:
        return ["Pull request base branch is missing; cannot classify synchronization commits"]

    for index, item in enumerate(commits):
        if not isinstance(item, dict) or not isinstance(item.get("commit"), dict):
            return [f"PR commit #{index + 1} has malformed commit metadata; refusing to pass"]
        metadata = item["commit"]
        if not isinstance(metadata.get("author"), dict) or not isinstance(metadata.get("committer"), dict):
            return [f"PR commit #{index + 1} is missing author or committer metadata; refusing to pass"]
        if not isinstance(item.get("parents"), list) or not isinstance(metadata.get("message"), str):
            return [f"PR commit #{index + 1} is missing parent-count or message metadata; refusing to pass"]

    sync_commits = [
        item for item in commits if is_bot_sync_merge(item, base_branch)
    ]
    auto_merge = pr.get("auto_merge")
    if auto_merge is None or not sync_commits:
        return []
    if not isinstance(auto_merge, dict):
        return ["Pull request auto_merge metadata is malformed; refusing to validate merge method"]
    method = auto_merge.get("merge_method")
    if not isinstance(method, str) or method.lower() not in {"merge", "squash", "rebase"}:
        return ["Pull request auto_merge method is missing or unsupported; refusing to validate it"]
    if method.lower() == "squash":
        shas = ", ".join((item.get("sha") or "unknown")[:12] for item in sync_commits)
        return [
            "Unsafe squash auto-merge: this PR contains a bot-authored or bot-committed "
            f"base-branch synchronization merge commit ({shas}). Disable squash auto-merge "
            "and select the history-preserving 'merge' method; rebase is also permitted "
            "by this guard but does not preserve the merge commit."
        ]
    return []


def request_json(url: str, token: str) -> object:
    request = urllib.request.Request(
        url,
        headers={
            "Accept": "application/vnd.github+json",
            "Authorization": "Bearer " + token,
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "merge-method-policy-check",
        },
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.loads(response.read().decode("utf-8"))


def fetch_all_commits(repository: str, pr_number: int, token: str) -> list[dict]:
    result: list[dict] = []
    page = 1
    while True:
        url = (
            f"https://api.github.com/repos/{repository}/pulls/{pr_number}/commits"
            f"?per_page=100&page={page}"
        )
        batch = request_json(url, token)
        if not isinstance(batch, list):
            raise RuntimeError("GitHub API returned a non-list PR commit response")
        result.extend(batch)
        if len(batch) < 100:
            return result
        page += 1


def run_self_tests() -> None:
    def commit(author_name="Mojtaba Arvin", author_email="m.arvin@live.com",
               author_login="mojtaba-arvin", author_type="User",
               committer_name="GitHub", committer_email="noreply@github.com",
               committer_login="web-flow", committer_type="Bot",
               message="feat: normal change", parent_count=1):
        return {
            "sha": "a" * 40,
            "parents": [{"sha": str(i)} for i in range(parent_count)],
            "commit": {
                "author": {"name": author_name, "email": author_email},
                "committer": {"name": committer_name, "email": committer_email},
                "message": message,
            },
            "author": {"login": author_login, "type": author_type},
            "committer": {"login": committer_login, "type": committer_type},
        }

    def pr(method=None):
        return {
            "base": {"ref": "main"},
            "auto_merge": ({"merge_method": method.upper()} if method else None),
        }

    ordinary = commit()
    sync_by_author = commit(
        author_name="mojtaba-repository-automation[bot]",
        author_email="365439602+mojtaba-repository-automation[bot]@users.noreply.github.com",
        author_login="mojtaba-repository-automation[bot]", author_type="Bot",
        committer_login="web-flow", committer_type="Bot",
        message="Merge branch 'main' into feat/example", parent_count=2,
    )
    sync_by_committer = commit(
        author_name="Mojtaba Arvin", author_email="m.arvin@live.com",
        author_login="mojtaba-arvin", author_type="User",
        committer_name="automation[bot]", committer_email="bot@example.com",
        committer_login="automation[bot]", committer_type="Bot",
        message="Merge branch 'main' into feat/example", parent_count=2,
    )

    assert validate_payload(pr("squash"), [ordinary]) == []
    assert validate_payload(pr("merge"), [sync_by_author]) == []
    assert validate_payload(pr("rebase"), [sync_by_author]) == []
    assert validate_payload(pr(None), [sync_by_author]) == []
    assert "Unsafe squash auto-merge" in validate_payload(pr("squash"), [sync_by_author])[0]
    assert "Unsafe squash auto-merge" in validate_payload(pr("squash"), [sync_by_committer])[0]
    assert validate_payload(pr("squash"), [sync_by_author])[0].find("history-preserving 'merge'") >= 0
    non_sync_bot_merge = commit(
        author_name="automation[bot]", author_email="bot@example.com",
        author_login="automation[bot]", author_type="Bot",
        message="Merge pull request #12 from contributor/topic", parent_count=2,
    )
    assert validate_payload(pr("squash"), [non_sync_bot_merge]) == []
    single_parent_bot = commit(
        author_name="automation[bot]", author_email="bot@example.com",
        author_login="automation[bot]", author_type="Bot",
        message="Merge branch 'main' into feat/example", parent_count=1,
    )
    assert validate_payload(pr("squash"), [single_parent_bot]) == []
    assert validate_payload(pr("squash"), [])  # fail closed on missing commit inventory
    assert validate_payload(pr("squash"), [{"sha": "broken"}])  # fail closed on incomplete commit metadata
    assert validate_payload({"base": {}}, [ordinary])  # fail closed on missing base
    assert validate_payload(
        {"base": {"ref": "main"}, "auto_merge": {"merge_method": "unknown"}},
        [sync_by_author],
    )
    print("PASS: merge-method guard self-tests")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", default=os.environ.get("GITHUB_REPOSITORY"))
    parser.add_argument("--pr-number", type=int, default=int(os.environ.get("PR_NUMBER", "0")))
    parser.add_argument("--token", default=os.environ.get("GITHUB_TOKEN"))
    parser.add_argument("--self-test-only", action="store_true")
    args = parser.parse_args()
    if args.self_test_only:
        run_self_tests()
        return 0
    if not args.repository or not args.pr_number or not args.token:
        parser.error("--repository, --pr-number, and --token are required")
    base = "https://api.github.com/repos/" + args.repository
    pr = request_json(base + "/pulls/" + str(args.pr_number), args.token)
    commits = fetch_all_commits(args.repository, args.pr_number, args.token)
    errors = validate_payload(pr, commits)
    print(
        f"Checked {len(commits)} commits in {args.repository}#{args.pr_number}; "
        f"auto-merge={'enabled' if pr.get('auto_merge') else 'disabled'}."
    )
    if errors:
        for error in errors:
            print("ERROR: " + error)
        return 1
    print("PASS: configured auto-merge method is compatible with PR commit history")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except urllib.error.HTTPError as exc:
        print(f"ERROR: GitHub API HTTP {exc.code}: {exc.reason}", file=sys.stderr)
        raise SystemExit(2)
    except (urllib.error.URLError, TimeoutError, ValueError, RuntimeError) as exc:
        print(f"ERROR: merge-method validation could not complete: {exc}", file=sys.stderr)
        raise SystemExit(2)
