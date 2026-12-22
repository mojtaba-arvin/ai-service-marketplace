#!/usr/bin/env python3
"""Testable, fail-closed branch-name and protected-path policy for Work Item Guard."""

from __future__ import annotations

import argparse
import re
import sys
import unittest
from collections.abc import Iterable

ALLOWED_TYPES = (
    "feature",
    "fix",
    "docs",
    "refactor",
    "test",
    "build",
    "ci",
    "chore",
    "perf",
    "revert",
)
CANONICAL_BRANCH = re.compile(
    r"^(?:"
    + "|".join(ALLOWED_TYPES)
    + r")/issue-[1-9][0-9]*-[a-z0-9]+(?:-[a-z0-9]+)*$"
)
PROTECTED_PREFIXES = (".github/", "tests/spec/")
PROTECTED_FILES = frozenset({
    "scripts/work_item_guard.py",
    "scripts/work_item_guard_authorization.py",
    "scripts/bootstrap_adoption_authorization.py",
    "scripts/template_update_authorization.py",
})
PROTECTED_PATH_EXCEPTIONS = {
    "feature/issue-246-conventional-branch-naming": frozenset(
        {".github/workflows/work-item-guard.yml"}
    ),
    "docs/issue-279-maintainer-led-acceptance": frozenset(
        {".github/workflows/work-item-guard.yml"}
    ),
    "docs/issue-355-evidence-gated-self-merge": frozenset(
        {
            ".github/workflows/work-item-guard.yml",
            ".github/agents/implementer.agent.md",
        }
    ),
    "docs/issue-366-additive-feature-registration-final": frozenset(
        {".github/workflows/work-item-guard.yml"}
    ),
    "chore/issue-562-pr-commit-identity-workflow-current-main-v3": frozenset(
        {
            ".github/workflows/work-item-guard.yml",
            ".github/workflows/commit-identity.yml",
        }
    ),
    "ci/issue-357-parallelize-validation-and-remove-redundant-ci": frozenset(
        {
            ".github/workflows/ci.yml",
            ".github/workflows/security.yml",
            ".github/workflows/work-item-guard.yml",
            ".github/workflows/branch-maintenance.yml",
        }
    ),
}

PROTECTED_PATH_EXCEPTIONS_BY_PR = {
    (
        "fix/issue-627-work-item-guard-execution-current-main",
        634,
    ): frozenset(
        {
            ".github/workflows/work-item-guard.yml",
            ".github/workflows/commit-identity.yml",
            "scripts/work_item_guard.py",
        }
    ),
    (
        "ci/issue-895-dart-format-artifact",
        896,
    ): frozenset({".github/workflows/dart-format-preview.yml"}),
    (
        "ci/issue-893-native-secure-store-tests",
        899,
    ): frozenset({".github/workflows/native-secure-store-tests.yml"}),
}


def classify_branch(head_ref: str) -> str:
    """Return implementation, legacy, or other; reject malformed implementation prefixes."""
    if any(head_ref.startswith(prefix + "/") for prefix in ALLOWED_TYPES):
        if not CANONICAL_BRANCH.fullmatch(head_ref):
            raise ValueError(
                f"Invalid issue branch '{head_ref}'. Expected "
                "<type>/issue-<number>-<lowercase-kebab-slug>."
            )
        return "implementation"
    if head_ref.startswith(("work/", "agent/")):
        return "legacy"
    return "other"


def validate_protected_paths(
    head_ref: str, changed_paths: Iterable[str], pr_number: int | None = None
) -> list[str]:
    """Reject protected paths unless the exact branch has a narrow exact-path exception."""
    branch_kind = classify_branch(head_ref)
    if branch_kind == "other":
        return []

    protected = [
        path
        for path in changed_paths
        if path.startswith(PROTECTED_PREFIXES) or path in PROTECTED_FILES
    ]
    allowed = PROTECTED_PATH_EXCEPTIONS_BY_PR.get(
        (head_ref, pr_number), PROTECTED_PATH_EXCEPTIONS.get(head_ref, frozenset())
    )
    denied = [path for path in protected if path not in allowed]
    if denied:
        raise ValueError(
            "Implementation branches may not modify protected policy or spec-test paths: "
            + ", ".join(sorted(denied))
        )
    return protected


class WorkItemGuardTests(unittest.TestCase):
    def test_canonical_issue_branch_is_accepted(self) -> None:
        self.assertEqual(classify_branch("feature/issue-123-provider-supply"), "implementation")

    def test_malformed_issue_branches_are_rejected(self) -> None:
        for branch in (
            "feature/issue-123-Bad",
            "feature/issue-123-double--hyphen",
            "feature/issue-0-invalid-number",
            "feature/no-issue-number",
        ):
            with self.subTest(branch=branch), self.assertRaises(ValueError):
                classify_branch(branch)

    def test_legacy_and_non_implementation_branches_are_classified(self) -> None:
        self.assertEqual(classify_branch("work/legacy-task"), "legacy")
        self.assertEqual(classify_branch("agent/legacy-task"), "legacy")
        self.assertEqual(classify_branch("release/v1.0"), "other")

    def test_ordinary_issue_branch_cannot_change_protected_paths(self) -> None:
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "feature/issue-123-provider-supply",
                [".github/workflows/ci.yml"],
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "feature/issue-123-provider-supply",
                ["tests/spec/finance_rules.json"],
            )

        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "feature/issue-123-provider-supply",
                ["scripts/work_item_guard.py"],
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "feature/issue-123-provider-supply",
                ["scripts/work_item_guard_authorization.py"],
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "feature/issue-123-provider-supply",
                ["scripts/template_update_authorization.py"],
            )

    def test_guard_repair_exception_allows_only_its_two_workflows_and_guard_script(self) -> None:
        allowed = [
            ".github/workflows/work-item-guard.yml",
            ".github/workflows/commit-identity.yml",
            "scripts/work_item_guard.py",
        ]
        self.assertEqual(
            validate_protected_paths(
                "fix/issue-627-work-item-guard-execution-current-main", allowed, pr_number=634
            ),
            allowed,
        )
        with self.assertRaisesRegex(ValueError, "security.yml"):
            validate_protected_paths(
                "fix/issue-627-work-item-guard-execution-current-main",
                allowed + [".github/workflows/security.yml"],
                pr_number=634,
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "fix/issue-627-work-item-guard-execution-current-main",
                allowed,
                pr_number=635,
            )

    def test_formatter_preview_exception_is_exact_to_pr_and_path(self) -> None:
        path = ".github/workflows/dart-format-preview.yml"
        self.assertEqual(
            validate_protected_paths(
                "ci/issue-895-dart-format-artifact", [path], pr_number=896
            ),
            [path],
        )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "ci/issue-895-dart-format-artifact", [path], pr_number=897
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "ci/issue-895-dart-format-artifact",
                [path, ".github/workflows/security.yml"],
                pr_number=896,
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "ci/issue-895-another-branch", [path], pr_number=896
            )

    def test_native_secure_store_workflow_exception_is_exact(self) -> None:
        path = ".github/workflows/native-secure-store-tests.yml"
        self.assertEqual(
            validate_protected_paths(
                "ci/issue-893-native-secure-store-tests", [path], pr_number=899
            ),
            [path],
        )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "ci/issue-893-native-secure-store-tests", [path], pr_number=900
            )
        with self.assertRaisesRegex(ValueError, "protected policy"):
            validate_protected_paths(
                "ci/issue-893-native-secure-store-tests",
                [path, ".github/workflows/security.yml"],
                pr_number=899,
            )

    def test_historical_exception_is_exact_not_wildcard(self) -> None:
        allowed = [
            ".github/workflows/work-item-guard.yml",
            ".github/agents/implementer.agent.md",
        ]
        self.assertEqual(
            validate_protected_paths("docs/issue-355-evidence-gated-self-merge", allowed),
            allowed,
        )
        with self.assertRaises(ValueError):
            validate_protected_paths(
                "docs/issue-355-evidence-gated-self-merge",
                allowed + ["tests/spec/unapproved.json"],
            )

    def test_legacy_branches_keep_protected_path_checks(self) -> None:
        with self.assertRaises(ValueError):
            validate_protected_paths("work/legacy-task", [".github/workflows/ci.yml"])

    def test_non_implementation_branches_skip_implementation_checks(self) -> None:
        self.assertEqual(
            validate_protected_paths("release/v1.0", [".github/workflows/ci.yml"]),
            [],
        )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--self-test", action="store_true")
    parser.add_argument("--head")
    parser.add_argument("--changed", default="")
    parser.add_argument("--pr-number", type=int, default=0)
    args = parser.parse_args(argv)

    if args.self_test:
        suite = unittest.defaultTestLoader.loadTestsFromTestCase(WorkItemGuardTests)
        result = unittest.TextTestRunner(verbosity=2).run(suite)
        return 0 if result.wasSuccessful() else 1

    if not args.head:
        parser.error("--head is required unless --self-test is used")

    try:
        branch_kind = classify_branch(args.head)
        if branch_kind == "other":
            print(
                f"Branch '{args.head}' is not a repository implementation branch; "
                "skipping implementation-path checks."
            )
            return 0
        if branch_kind == "legacy":
            print("Legacy branch prefix detected; protected-path checks remain enabled.")
        protected = validate_protected_paths(args.head, args.changed.splitlines(), pr_number=args.pr_number)
        if protected:
            print("Validated narrow protected-path exception: " + ", ".join(protected))
        else:
            print("Canonical branch and protected-path policy passed.")
        return 0
    except ValueError as exc:
        print(str(exc), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
