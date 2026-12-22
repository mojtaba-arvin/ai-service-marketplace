function validConditionShape(condition, root = true, depth = 0, budget = { nodes: 0 }) {
  if (!condition || typeof condition !== "object" || Array.isArray(condition) || depth > 4) return false;
  budget.nodes += 1;
  if (budget.nodes > 32 || (root ? condition.version !== 1 : condition.version !== undefined && condition.version !== 0 && condition.version !== null)) return false;
  const allowed = new Set(["version", "field", "op", "value", "all", "any", "not"]);
  if (Object.keys(condition).some((key) => !allowed.has(key))) return false;
  const forms = ["field", "all", "any", "not"].filter((key) => Object.prototype.hasOwnProperty.call(condition, key));
  if (forms.length !== 1) return false;
  if (forms[0] === "field") {
    if (typeof condition.field !== "string" || !condition.field || !["eq", "ne", "in", "not_in"].includes(condition.op) || !Object.prototype.hasOwnProperty.call(condition, "value")) return false;
    if (condition.op === "in" || condition.op === "not_in") return Array.isArray(condition.value) && condition.value.length > 0 && condition.value.length <= 16 && condition.value.every(isScalar);
    return isScalar(condition.value);
  }
  if (forms[0] === "all" || forms[0] === "any") {
    const group = condition[forms[0]];
    return Array.isArray(group) && group.length > 0 && group.length <= 8 && group.every((child) => validConditionShape(child, false, depth + 1, budget));
  }
  return validConditionShape(condition.not, false, depth + 1, budget);
}

function isScalar(value) {
  return typeof value === "string" || typeof value === "boolean" || (typeof value === "number" && Number.isFinite(value));
}

function evaluateCondition(condition, answers) {
  if (typeof condition.field === "string") {
    if (!Object.prototype.hasOwnProperty.call(answers, condition.field)) return false;
    const actual = answers[condition.field];
    if (condition.op === "eq") return actual === condition.value;
    if (condition.op === "ne") return actual !== condition.value;
    const found = condition.value.some((candidate) => actual === candidate);
    return condition.op === "in" ? found : !found;
  }
  if (condition.all) return condition.all.every((child) => evaluateCondition(child, answers));
  if (condition.any) return condition.any.some((child) => evaluateCondition(child, answers));
  return !evaluateCondition(condition.not, answers);
}

export function conditionMatches(condition, answers) {
  return validConditionShape(condition) && evaluateCondition(condition, answers);
}

export function isFieldVisible(schema, rootAnswers) {
  return !schema.visibleWhen || conditionMatches(schema.visibleWhen, rootAnswers);
}

export function isFieldRequired(schema, parentRequired, rootAnswers) {
  return Boolean(parentRequired || (schema.requiredWhen && conditionMatches(schema.requiredWhen, rootAnswers)));
}

export function pruneInactiveAnswers(schema, answers, rootAnswers = answers) {
  if (!schema || schema.type !== "object" || !answers || typeof answers !== "object" || Array.isArray(answers)) return answers;
  const result = {};
  for (const [name, child] of Object.entries(schema.properties ?? {})) {
    if (!isFieldVisible(child, rootAnswers) || !Object.prototype.hasOwnProperty.call(answers, name)) continue;
    const value = answers[name];
    Object.defineProperty(result, name, { value: child.type === "object" ? pruneInactiveAnswers(child, value, rootAnswers) : value, enumerable: true, configurable: true, writable: true });
  }
  return result;
}
