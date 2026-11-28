export function conditionMatches(condition, answers, root = true) {
  if (!condition || typeof condition !== "object") return false;
  if (root ? condition.version !== 1 : condition.version !== undefined) return false;
  if (typeof condition.field === "string" && condition.field.length > 0) {
    if (!Object.prototype.hasOwnProperty.call(answers, condition.field)) return false;
    const actual = answers[condition.field];
    if (condition.op === "eq") return actual === condition.value;
    if (condition.op === "ne") return actual !== condition.value;
    if (!Array.isArray(condition.value)) return false;
    const found = condition.value.some((candidate) => actual === candidate);
    if (condition.op === "in") return found;
    if (condition.op === "not_in") return !found;
    return false;
  }
  if (Array.isArray(condition.all)) return condition.all.length > 0 && condition.all.every((child) => conditionMatches(child, answers, false));
  if (Array.isArray(condition.any)) return condition.any.length > 0 && condition.any.some((child) => conditionMatches(child, answers, false));
  if (condition.not && typeof condition.not === "object") return !conditionMatches(condition.not, answers, false);
  return false;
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
    result[name] = child.type === "object" ? pruneInactiveAnswers(child, value, rootAnswers) : value;
  }
  return result;
}
