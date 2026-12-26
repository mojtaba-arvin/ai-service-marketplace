#!/usr/bin/env python3
"""Offline regression tests for feature acceptance and registration policy."""
from __future__ import annotations

import copy
import unittest

from feature_acceptance_guard import (
    ACCEPTANCE_FIELDS,
    parse_acceptance_scope,
    validate_acceptance,
    validate_registration,
)


def record(feature_id: str, *, passes: bool = False, verified_by=None, notes="Original evidence.") -> dict:
    return {
        "id": feature_id, "module": "M2", "title": "Feature", "description": "Description",
        "acceptance": ["criterion"], "depends_on": [], "size": "S", "nature": ["WF"],
        "passes": passes, "verified_by": verified_by, "notes": notes,
    }


class FeatureAcceptanceGuardTests(unittest.TestCase):
    def setUp(self) -> None:
        self.base = [record("PRICE-004"), record("SUP-001")]
        self.head = copy.deepcopy(self.base)
        self.head[0]["passes"] = True
        self.head[0]["verified_by"] = "mojtaba-arvin"
        self.head[0]["notes"] += "\n\nMaintainer acceptance evidence."

    def test_acceptance_changes_only_named_fields_for_named_feature(self) -> None:
        validate_acceptance(self.base, self.head, ["PRICE-004"], "mojtaba-arvin")

    def test_rejects_non_acceptance_field_change(self) -> None:
        changed = copy.deepcopy(self.head)
        changed[0]["description"] = "Unrelated edit"
        with self.assertRaisesRegex(ValueError, "non-acceptance"):
            validate_acceptance(self.base, changed, ["PRICE-004"], "mojtaba-arvin")

    def test_rejects_unlisted_feature_change(self) -> None:
        changed = copy.deepcopy(self.head)
        changed[1]["notes"] += " changed"
        with self.assertRaisesRegex(ValueError, "unlisted"):
            validate_acceptance(self.base, changed, ["PRICE-004"], "mojtaba-arvin")

    def test_rejects_add_remove_or_reorder(self) -> None:
        for changed in (self.head[:-1], self.head + [record("NEW-001")], list(reversed(self.head))):
            with self.subTest(changed=changed), self.assertRaises(ValueError):
                validate_acceptance(self.base, changed, ["PRICE-004"], "mojtaba-arvin")

    def test_rejects_unknown_feature_id(self) -> None:
        with self.assertRaisesRegex(ValueError, "exist"):
            validate_acceptance(self.base, self.head, ["UNKNOWN-001"], "mojtaba-arvin")

    def test_rejects_false_acceptance_or_wrong_verifier(self) -> None:
        changed = copy.deepcopy(self.head)
        changed[0]["passes"] = False
        with self.assertRaises(ValueError):
            validate_acceptance(self.base, changed, ["PRICE-004"], "mojtaba-arvin")
        changed = copy.deepcopy(self.head)
        changed[0]["verified_by"] = "another-user"
        with self.assertRaisesRegex(ValueError, "maintainer"):
            validate_acceptance(self.base, changed, ["PRICE-004"], "mojtaba-arvin")

    def test_rejects_replaced_or_empty_evidence_notes(self) -> None:
        for notes in ("Replacement only.", "   ", "Original evidence."):
            changed = copy.deepcopy(self.head)
            changed[0]["notes"] = notes
            with self.subTest(notes=notes), self.assertRaises(ValueError):
                validate_acceptance(self.base, changed, ["PRICE-004"], "mojtaba-arvin")

    def test_registration_allows_only_new_unaccepted_records(self) -> None:
        added = self.base + [record("NEW-001")]
        self.assertEqual(validate_registration(self.base, added), ["NEW-001"])

    def test_registration_rejects_existing_record_mutation(self) -> None:
        changed = copy.deepcopy(self.base)
        changed[0]["title"] = "Changed"
        with self.assertRaisesRegex(ValueError, "modified_existing"):
            validate_registration(self.base, changed)

    def test_registration_rejects_accepted_or_invalid_new_records(self) -> None:
        accepted = self.base + [record("NEW-001", passes=True)]
        with self.assertRaisesRegex(ValueError, "passes=false"):
            validate_registration(self.base, accepted)
        invalid = self.base + [record("NEW-002")]
        invalid[-1]["depends_on"] = ["MISSING-001"]
        with self.assertRaisesRegex(ValueError, "dependencies"):
            validate_registration(self.base, invalid)

    def test_scope_markers_must_match_and_be_exact(self) -> None:
        pr = f"Feature-Acceptance-IDs: PRICE-004\nFeature-Acceptance-Fields: {ACCEPTANCE_FIELDS}"
        issue = f"Feature-Acceptance-IDs: PRICE-004\nFeature-Acceptance-Fields: {ACCEPTANCE_FIELDS}"
        self.assertEqual(parse_acceptance_scope(pr, issue), ["PRICE-004"])
        with self.assertRaisesRegex(ValueError, "do not match"):
            parse_acceptance_scope(pr, issue.replace("PRICE-004", "SUP-001"))
        with self.assertRaises(ValueError):
            parse_acceptance_scope(pr.replace(ACCEPTANCE_FIELDS, "passes;description"), issue)

    def test_scope_markers_reject_duplicates_and_unsorted_ids(self) -> None:
        body = f"Feature-Acceptance-IDs: SUP-001;PRICE-004\nFeature-Acceptance-Fields: {ACCEPTANCE_FIELDS}"
        with self.assertRaises(ValueError):
            parse_acceptance_scope(body, body)
        duplicate = f"Feature-Acceptance-IDs: PRICE-004\nFeature-Acceptance-IDs: PRICE-004\nFeature-Acceptance-Fields: {ACCEPTANCE_FIELDS}"
        with self.assertRaises(ValueError):
            parse_acceptance_scope(duplicate, duplicate)


if __name__ == "__main__":
    unittest.main()
