import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import {
  FeatureFlagApiError,
  listOperatorFeatureFlagAudit,
  listOperatorFeatureFlags,
  writeOperatorFeatureFlag,
  type FeatureFlagAuditEvent,
  type FeatureFlagTargetInput,
  type OperatorFeatureFlagView
} from "../../api/operator-feature-flags";

function scopeLabel(target: FeatureFlagTargetInput): string {
  if (target.categoryId) return `Category ${target.categoryId} · market ${target.marketCode}`;
  if (target.marketCode) return `Market ${target.marketCode}`;
  return "Platform default";
}

function sourceLabel(source: string): string {
  switch (source) {
    case "category": return "Category override";
    case "market": return "Market override";
    case "tenant": return "Platform default";
    default: return "Disabled registry default";
  }
}

function valueLabel(value: boolean): string {
  return value ? "Enabled" : "Disabled";
}

function eventScopeLabel(event: FeatureFlagAuditEvent): string {
  if (event.target.category_id) return `Category ${event.target.category_id}`;
  if (event.target.market_code) return `Market ${event.target.market_code}`;
  return "Platform default";
}

export default function FeatureFlagsPage() {
  const [marketCode, setMarketCode] = useState("");
  const [categoryId, setCategoryId] = useState("");
  const [appliedTarget, setAppliedTarget] = useState<FeatureFlagTargetInput>({});
  const [flags, setFlags] = useState<OperatorFeatureFlagView[]>([]);
  const [draftValues, setDraftValues] = useState<Record<string, boolean>>({});
  const [selectedKey, setSelectedKey] = useState("catalog.featured_content");
  const [audit, setAudit] = useState<FeatureFlagAuditEvent[]>([]);
  const [reason, setReason] = useState("");
  const [loading, setLoading] = useState(true);
  const [auditLoading, setAuditLoading] = useState(false);
  const [savingKey, setSavingKey] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const targetLabel = useMemo(() => scopeLabel(appliedTarget), [appliedTarget]);

  const loadFlags = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const result = await listOperatorFeatureFlags(appliedTarget);
      setFlags(result.flags);
      setDraftValues(Object.fromEntries(result.flags.map((flag) => [
        flag.key,
        flag.target_value ?? flag.resolution.effective
      ])));
      if (result.flags.length > 0 && !result.flags.some((flag) => flag.key === selectedKey)) {
        setSelectedKey(result.flags[0].key);
      }
    } catch (loadError) {
      setError(loadError instanceof Error ? loadError.message : "Could not load feature flags.");
      setFlags([]);
      setDraftValues({});
    } finally {
      setLoading(false);
    }
  }, [appliedTarget, selectedKey]);

  const loadAudit = useCallback(async () => {
    if (!selectedKey) {
      setAudit([]);
      return;
    }
    setAuditLoading(true);
    try {
      const result = await listOperatorFeatureFlagAudit(selectedKey, appliedTarget);
      setAudit(result.events);
    } catch (loadError) {
      setAudit([]);
      setError(loadError instanceof Error ? loadError.message : "Could not load feature flag audit history.");
    } finally {
      setAuditLoading(false);
    }
  }, [appliedTarget, selectedKey]);

  useEffect(() => {
    void loadFlags();
  }, [loadFlags]);

  useEffect(() => {
    void loadAudit();
  }, [loadAudit]);

  function applyTarget(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setNotice("");
    setError("");
    setAppliedTarget({
      marketCode: marketCode.trim().toUpperCase() || undefined,
      categoryId: categoryId.trim() || undefined
    });
  }

  async function saveFlag(flag: OperatorFeatureFlagView) {
    const value = draftValues[flag.key] ?? flag.resolution.effective;
    if (!reason.trim()) {
      setError("Enter a reason before changing a feature flag.");
      return;
    }
    setSavingKey(flag.key);
    setError("");
    setNotice("");
    try {
      await writeOperatorFeatureFlag({
        key: flag.key,
        target: appliedTarget,
        value,
        expectedVersion: flag.target_version,
        reason
      });
      setNotice(`${flag.key} saved for ${targetLabel}.`);
      setReason("");
      await loadFlags();
      if (selectedKey === flag.key) await loadAudit();
    } catch (saveError) {
      if (saveError instanceof FeatureFlagApiError && saveError.status === 409) {
        setNotice("The setting changed elsewhere. The latest version is being reloaded.");
        await loadFlags();
        if (selectedKey === flag.key) await loadAudit();
      } else {
        setError(saveError instanceof Error ? saveError.message : "Could not save feature flag.");
      }
    } finally {
      setSavingKey(null);
    }
  }

  return (
    <>
      <div className="page-intro">
        <div>
          <p className="eyebrow">CONFIGURATION / ROLLOUT</p>
          <h1>Feature flags</h1>
          <p className="subtitle">Closed, fail-closed controls for optional marketplace features and read models.</p>
        </div>
        <span className="status-pill">Server authorized</span>
      </div>

      <section className="flag-target-panel">
        <div>
          <p className="eyebrow">TARGET SCOPE</p>
          <h2>{targetLabel}</h2>
          <p>Leave both fields empty for the platform default. A category override requires a market code.</p>
        </div>
        <form className="flag-target-form" onSubmit={applyTarget}>
          <label>
            Market code
            <input value={marketCode} onChange={(event) => setMarketCode(event.target.value)} placeholder="OM" maxLength={8} />
          </label>
          <label>
            Category ID
            <input value={categoryId} onChange={(event) => setCategoryId(event.target.value)} placeholder="Optional category ID" maxLength={200} />
          </label>
          <button type="submit" disabled={Boolean(categoryId.trim()) && !marketCode.trim()}>Load target</button>
        </form>
      </section>

      <div className="flag-consistency-note">
        <span aria-hidden="true">✓</span>
        Every read is fetched directly from PostgreSQL with no cross-request cache. Writes require the persisted platform <code>market:configure</code> grant, a reason and the current version.
      </div>

      {error && <div className="flag-alert error" role="alert">{error}</div>}
      {notice && <div className="flag-alert success" role="status">{notice}</div>}

      <div className="flag-layout">
        <section className="flag-list-panel" aria-label="Feature flag settings">
          <div className="flag-section-heading">
            <div><p className="eyebrow">APPROVED INVENTORY</p><h2>Registered flags</h2></div>
            <span>{flags.length} keys</span>
          </div>
          {loading ? (
            <p className="flag-empty">Loading authoritative settings…</p>
          ) : flags.length === 0 ? (
            <p className="flag-empty">No feature flag data is available. Check platform operator membership and the market:configure grant.</p>
          ) : flags.map((flag) => {
            const draftValue = draftValues[flag.key] ?? flag.resolution.effective;
            const hasOverride = flag.target_value !== undefined;
            const unchanged = hasOverride && draftValue === flag.target_value;
            return (
              <article className={selectedKey === flag.key ? "flag-card selected" : "flag-card"} key={flag.key}>
                <div className="flag-card-top">
                  <div>
                    <code className="flag-key">{flag.key}</code>
                    <span className="flag-owner">Owner · {flag.owner}</span>
                  </div>
                  <span className={flag.resolution.effective ? "flag-state enabled" : "flag-state disabled"}>
                    {valueLabel(flag.resolution.effective)}
                  </span>
                </div>
                <p className="flag-description">{flag.description}</p>
                <div className="flag-metadata">
                  <span>Effective source: <strong>{sourceLabel(flag.resolution.source_scope)}</strong></span>
                  <span>Source version: <strong>{flag.resolution.source_version}</strong></span>
                  <span>Target override: <strong>{hasOverride ? valueLabel(flag.target_value as boolean) : "Inherited"}</strong></span>
                  <span>Target version: <strong>{flag.target_version}</strong></span>
                </div>
                <label className="flag-toggle">
                  <input
                    type="checkbox"
                    checked={draftValue}
                    onChange={(event) => setDraftValues((current) => ({ ...current, [flag.key]: event.target.checked }))}
                  />
                  <span>Enable at this scope</span>
                </label>
                <div className="flag-card-actions">
                  <button type="button" className="secondary-button" onClick={() => setSelectedKey(flag.key)}>
                    View audit history
                  </button>
                  <button
                    type="button"
                    className="primary-button"
                    disabled={savingKey !== null || !reason.trim() || unchanged}
                    onClick={() => void saveFlag(flag)}
                  >
                    {savingKey === flag.key ? "Saving…" : "Save override"}
                  </button>
                </div>
              </article>
            );
          })}
          <div className="flag-reason">
            <label htmlFor="flag-change-reason">Change reason (required for every write)</label>
            <textarea id="flag-change-reason" value={reason} onChange={(event) => setReason(event.target.value)} maxLength={500} rows={2} placeholder="Describe the rollout or operational reason…" />
            <small>{reason.trim().length}/500 characters</small>
          </div>
        </section>

        <aside className="flag-audit-panel" aria-label="Feature flag audit history">
          <div className="flag-section-heading">
            <div><p className="eyebrow">IMMUTABLE HISTORY</p><h2>Audit trail</h2></div>
          </div>
          <p className="flag-audit-key"><code>{selectedKey}</code></p>
          {auditLoading ? <p className="flag-empty">Loading audit history…</p> : audit.length === 0 ? (
            <p className="flag-empty">No changes recorded for this flag and its inherited scopes.</p>
          ) : (
            <ol className="flag-audit-list">
              {audit.map((event) => (
                <li key={`${event.target.market_code ?? "platform"}:${event.target.category_id ?? "default"}:${event.new_version}`}>
                  <div className="flag-audit-event-top">
                    <strong>Version {event.new_version}</strong>
                    <time dateTime={event.created_at}>{new Date(event.created_at).toLocaleString()}</time>
                  </div>
                  <p>{event.before_value === undefined ? "Created" : valueLabel(event.before_value)} <span aria-hidden="true">→</span> {valueLabel(event.after_value)}</p>
                  <span className="flag-audit-scope">{eventScopeLabel(event)}</span>
                  <p className="flag-audit-reason">{event.reason}</p>
                  <small>Actor {event.actor_id} · previous version {event.previous_version}</small>
                </li>
              ))}
            </ol>
          )}
        </aside>
      </div>
    </>
  );
}
