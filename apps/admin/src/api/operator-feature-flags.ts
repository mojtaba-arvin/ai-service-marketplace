export type FeatureFlagScope = "tenant" | "market" | "category";
export type FeatureFlagSourceScope = "registry_default" | "tenant" | "market" | "category";

export interface FeatureFlagTarget {
  tenant_id: string;
  market_code?: string;
  category_id?: string;
}

export interface FeatureFlagResolution {
  key: string;
  target: FeatureFlagTarget;
  effective: boolean;
  source_scope: FeatureFlagSourceScope;
  source_target: FeatureFlagTarget;
  source_version: number;
  inherited: boolean;
}

export interface OperatorFeatureFlagView {
  key: string;
  owner: string;
  description: string;
  safe_default: boolean;
  supports_market: boolean;
  supports_category: boolean;
  resolution: FeatureFlagResolution;
  target_value?: boolean;
  target_version: number;
}

export interface FeatureFlagAuditEvent {
  tenant_id: string;
  actor_id: string;
  key: string;
  target: FeatureFlagTarget;
  before_value?: boolean;
  after_value: boolean;
  previous_version: number;
  new_version: number;
  reason: string;
  created_at: string;
}

export interface FeatureFlagListResponse {
  tenant_id: string;
  market_code?: string;
  category_id?: string;
  scope: FeatureFlagScope;
  flags: OperatorFeatureFlagView[];
}

export interface FeatureFlagAuditResponse {
  key: string;
  events: FeatureFlagAuditEvent[];
}

export interface FeatureFlagWriteResponse {
  setting: {
    key: string;
    target: FeatureFlagTarget;
    value: boolean;
    version: number;
  };
  audit: FeatureFlagAuditEvent;
}

export interface FeatureFlagTargetInput {
  marketCode?: string;
  categoryId?: string;
}

export class FeatureFlagApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
    this.name = "FeatureFlagApiError";
  }
}

async function readResponse<T>(response: Response): Promise<T> {
  const payload = await response.json().catch(() => ({} as { error?: string }));
  if (!response.ok) {
    const message = typeof payload === "object" && payload !== null && "error" in payload
      ? String((payload as { error?: unknown }).error ?? "Feature flag request failed")
      : "Feature flag request failed";
    throw new FeatureFlagApiError(message, response.status);
  }
  return payload as T;
}

function csrfToken(): string | undefined {
  const entry = document.cookie.split(";").map((part) => part.trim()).find((part) => part.startsWith("marketplace_csrf="));
  if (!entry) return undefined;
  return decodeURIComponent(entry.slice("marketplace_csrf=".length));
}

function targetQuery(target: FeatureFlagTargetInput): string {
  const params = new URLSearchParams();
  if (target.marketCode?.trim()) params.set("market_code", target.marketCode.trim());
  if (target.categoryId?.trim()) params.set("category_id", target.categoryId.trim());
  return params.toString();
}

export async function listOperatorFeatureFlags(target: FeatureFlagTargetInput): Promise<FeatureFlagListResponse> {
  const query = targetQuery(target);
  const response = await fetch(`/v1/operator/feature-flags${query ? `?${query}` : ""}`, {
    method: "GET",
    credentials: "include",
    cache: "no-store",
    headers: { Accept: "application/json" }
  });
  return readResponse<FeatureFlagListResponse>(response);
}

export async function listOperatorFeatureFlagAudit(
  key: string,
  target: FeatureFlagTargetInput
): Promise<FeatureFlagAuditResponse> {
  const params = new URLSearchParams({ key });
  if (target.marketCode?.trim()) params.set("market_code", target.marketCode.trim());
  if (target.categoryId?.trim()) params.set("category_id", target.categoryId.trim());
  const response = await fetch(`/v1/operator/feature-flags/audit?${params.toString()}`, {
    method: "GET",
    credentials: "include",
    cache: "no-store",
    headers: { Accept: "application/json" }
  });
  return readResponse<FeatureFlagAuditResponse>(response);
}

export async function writeOperatorFeatureFlag(input: {
  key: string;
  target: FeatureFlagTargetInput;
  value: boolean;
  expectedVersion: number;
  reason: string;
}): Promise<FeatureFlagWriteResponse> {
  const response = await fetch("/v1/operator/feature-flags", {
    method: "POST",
    credentials: "include",
    cache: "no-store",
    headers: {
      Accept: "application/json",
      "Content-Type": "application/json",
      ...(csrfToken() ? { "X-CSRF-Token": csrfToken() as string } : {})
    },
    body: JSON.stringify({
      key: input.key,
      market_code: input.target.marketCode?.trim() || undefined,
      category_id: input.target.categoryId?.trim() || undefined,
      value: input.value,
      expected_version: input.expectedVersion,
      reason: input.reason
    })
  });
  return readResponse<FeatureFlagWriteResponse>(response);
}
