import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { conditionMatches, isFieldRequired, isFieldVisible, pruneInactiveAnswers } from "./service-form-conditions.mjs";

const fixture = JSON.parse(readFileSync(new URL("../../../api/internal/serviceforms/testdata/condition-cases.json", import.meta.url), "utf8"));

test("browser evaluator matches the shared server condition truth table", () => {
  for (const item of fixture.cases) {
    assert.equal(conditionMatches(item.condition, item.answers), item.expected, item.name);
  }
});

test("conditional visibility and requiredness share condition semantics", () => {
  const root = { urgent: true, rooms: 2 };
  assert.equal(isFieldVisible({ visibleWhen: { version: 1, field: "urgent", op: "eq", value: true } }, root), true);
  assert.equal(isFieldVisible({ visibleWhen: { version: 1, field: "urgent", op: "eq", value: false } }, root), false);
  assert.equal(isFieldRequired({ requiredWhen: { version: 1, field: "urgent", op: "eq", value: true } }, false, root), true);
  assert.equal(isFieldRequired({}, true, root), true);
});

test("inactive nested answers are pruned before submission", () => {
  const schema = { type: "object", properties: {
    urgent: { type: "boolean" },
    details: { type: "object", visibleWhen: { version: 1, field: "urgent", op: "eq", value: true }, properties: {
      note: { type: "string" }
    }}
  }};
  assert.deepEqual(pruneInactiveAnswers(schema, { urgent: false, details: { note: "stale" } }), { urgent: false });
  assert.deepEqual(pruneInactiveAnswers(schema, { urgent: true, details: { note: "kept" } }), { urgent: true, details: { note: "kept" } });
});

test("malformed and unsupported condition nodes fail closed in the browser", () => {
  const root = { urgent: true };
  for (const malformed of [null, {}, { field: "urgent", op: "execute", value: true }, { all: [] }, { version: 2, field: "urgent", op: "eq", value: true }]) {
    assert.equal(conditionMatches(malformed, root), false);
  }
});
