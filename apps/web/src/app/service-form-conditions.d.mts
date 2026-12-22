export type Condition = { version?: number; field?: string; op?: "eq" | "ne" | "in" | "not_in"; value?: unknown; all?: Condition[]; any?: Condition[]; not?: Condition };
export type FormConditionSchema = { type: string; visibleWhen?: Condition; requiredWhen?: Condition; properties?: Record<string, FormConditionSchema> };
export function conditionMatches(condition: Condition, answers: Record<string, unknown>): boolean;
export function isFieldVisible(schema: FormConditionSchema, rootAnswers: Record<string, unknown>): boolean;
export function isFieldRequired(schema: FormConditionSchema, parentRequired: boolean, rootAnswers: Record<string, unknown>): boolean;
export function pruneInactiveAnswers(schema: FormConditionSchema, answers: Record<string, unknown>, rootAnswers?: Record<string, unknown>): Record<string, unknown>;
