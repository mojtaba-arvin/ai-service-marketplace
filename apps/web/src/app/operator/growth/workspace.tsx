"use client";

import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { ApiError, api } from "../../api-client";

type Status = "draft" | "submitted" | "approved" | "rejected" | "scheduled" | "published" | "unpublished" | "retired" | "cancelled";
type Capabilities = { can_author: boolean; can_review: boolean; can_publish: boolean };
type PageKey = { market: string; locale: string; service: string; region: string };
type EditorialPageSummary = {
  key: PageKey;
  version: number;
  service_slug: string;
  region_slug: string;
  title: string;
  description: string;
  status: Status;
  published_at?: string;
  scheduled_for?: string;
};
type EditorialPageDetail = EditorialPageSummary & { structured_data?: unknown; body: string };
type EditorialVersionSummary = {
  id: string;
  page: EditorialPageSummary;
  author_identity_id: string;
  reviewer_identity_id?: string;
  publisher_identity_id?: string;
  approval_reference?: string;
  ai_provenance: Record<string, unknown>;
  created_at: string;
  submitted_at?: string;
  approved_at?: string;
  published_at?: string;
};
type EditorialVersionDetail = Omit<EditorialVersionSummary, "page"> & { page: EditorialPageDetail };
type LifecycleEvent = {
  id: string;
  version_id: string;
  event_type: string;
  from_status?: Status;
  to_status: Status;
  actor_kind: string;
  actor_identity_id?: string;
  reason: string;
  approval_reference?: string;
  created_at: string;
};
type QueueResponse = { versions: EditorialVersionSummary[]; next_cursor?: string; capabilities: Capabilities };
type Identity = { identity_id: string; roles: string[]; phone?: string };
type DraftForm = {
  market: string; locale: string; service: string; region: string;
  service_slug: string; region_slug: string; title: string; description: string;
  structured_data_json: string; body: string; provenance_json: string;
};

const emptyDraft: DraftForm = {
  market: "", locale: "en", service: "", region: "", service_slug: "", region_slug: "",
  title: "", description: "", structured_data_json: "", body: "", provenance_json: "{\"origin\":\"human\"}",
};

function apiErrorMessage(reason: unknown): string {
  if (reason instanceof ApiError) {
    if (reason.status === 401) return "Your session has expired. Sign in again from the marketplace home page.";
    if (reason.status === 403) return "The API denied this action. An active operator membership and the specific Growth grant are required; no change was made.";
    if (reason.status === 404) return "The requested version or editorial API route was not found.";
  }
  return reason instanceof Error ? reason.message : "The Growth editorial request failed.";
}

function formatDate(value?: string): string {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? "—" : date.toLocaleString();
}

function parseJSONObject(value: string, label: string): Record<string, unknown> | undefined {
  if (!value.trim()) return undefined;
  const parsed: unknown = JSON.parse(value);
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`${label} must be a JSON object.`);
  }
  return parsed as Record<string, unknown>;
}

export default function GrowthEditorialWorkspace() {
  const [identity, setIdentity] = useState<Identity | null>(null);
  const [identityLoading, setIdentityLoading] = useState(true);
  const [versions, setVersions] = useState<EditorialVersionSummary[]>([]);
  const [detail, setDetail] = useState<EditorialVersionDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [capabilities, setCapabilities] = useState<Capabilities | null>(null);
  const [nextCursor, setNextCursor] = useState("");
  const [selectedId, setSelectedId] = useState("");
  const [events, setEvents] = useState<LifecycleEvent[]>([]);
  const [eventsLoading, setEventsLoading] = useState(false);
  const [queueLoading, setQueueLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [market, setMarket] = useState("");
  const [locale, setLocale] = useState("");
  const [service, setService] = useState("");
  const [region, setRegion] = useState("");
  const [status, setStatus] = useState("");
  const [draft, setDraft] = useState<DraftForm>(emptyDraft);
  const [showDraftForm, setShowDraftForm] = useState(false);
  const [reviewReason, setReviewReason] = useState("");
  const [approvalReference, setApprovalReference] = useState("");
  const [publishReason, setPublishReason] = useState("");
  const [scheduledFor, setScheduledFor] = useState("");
  const [unpublishReason, setUnpublishReason] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  useEffect(() => {
    let active = true;
    void api<Identity>("/auth/me")
      .then((result) => { if (active) setIdentity(result); })
      .catch((reason) => { if (active) setError(apiErrorMessage(reason)); })
      .finally(() => { if (active) setIdentityLoading(false); });
    return () => { active = false; };
  }, []);

  const loadQueue = useCallback(async (cursor = "", append = false) => {
    if (!identity?.roles.includes("operator")) return;
    setQueueLoading(true);
    setError("");
    try {
      const query = new URLSearchParams({ limit: "50" });
      if (market.trim()) query.set("market", market.trim());
      if (locale.trim()) query.set("locale", locale.trim());
      if (service.trim()) query.set("service", service.trim());
      if (region.trim()) query.set("region", region.trim());
      if (status) query.set("status", status);
      if (cursor) query.set("cursor", cursor);
      const result = await api<QueueResponse>(`/operator/growth-content/versions?${query.toString()}`);
      const receivedVersions = result.versions ?? [];
      setVersions((current) => append ? [...current, ...receivedVersions] : receivedVersions);
      setCapabilities(result.capabilities ?? { can_author: false, can_review: false, can_publish: false });
      setNextCursor(result.next_cursor ?? "");
      if (!append) {
        setSelectedId((current) => receivedVersions.some((version) => version.id === current) ? current : (receivedVersions[0]?.id ?? ""));
      }
    } catch (reason) {
      setError(apiErrorMessage(reason));
      if (!append) {
        setVersions([]);
        setCapabilities(null);
        setNextCursor("");
      }
    } finally {
      setQueueLoading(false);
    }
  }, [identity, market, locale, service, region, status]);

  useEffect(() => {
    if (!identityLoading && identity?.roles.includes("operator")) void loadQueue();
  }, [identityLoading, identity, loadQueue]);

  const selectedVersion = useMemo(
    () => versions.find((version) => version.id === selectedId) ?? null,
    [versions, selectedId],
  );

  const loadDetail = useCallback(async (versionId: string) => {
    setDetail(null);
    setDetailLoading(true);
    try {
      const result = await api<{ version: EditorialVersionDetail }>(
        `/operator/growth-content/versions/${encodeURIComponent(versionId)}`,
      );
      setDetail(result.version);
    } catch (reason) {
      setError(apiErrorMessage(reason));
    } finally {
      setDetailLoading(false);
    }
  }, []);

  const loadEvents = useCallback(async (versionId: string) => {
    setEventsLoading(true);
    try {
      const result = await api<{ events: LifecycleEvent[] }>(
        `/operator/growth-content/versions/${encodeURIComponent(versionId)}/events`,
      );
      setEvents(result.events ?? []);
    } catch (reason) {
      setEvents([]);
      setError(apiErrorMessage(reason));
    } finally {
      setEventsLoading(false);
    }
  }, []);

  useEffect(() => {
    if (selectedId) {
      void loadDetail(selectedId);
      void loadEvents(selectedId);
    } else {
      setDetail(null);
      setEvents([]);
    }
  }, [selectedId, loadDetail, loadEvents]);

  function updateDraft<K extends keyof DraftForm>(key: K, value: DraftForm[K]) {
    setDraft((current) => ({ ...current, [key]: value }));
  }

  async function createDraft(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true); setError(""); setNotice("");
    try {
      if (draft.body.trim().length < 200 || draft.body.trim().split(/\s+/).length < 40) {
        throw new Error("Page body must contain at least 200 characters and 40 words.");
      }
      const structuredData = parseJSONObject(draft.structured_data_json, "Structured data");
      const provenance = parseJSONObject(draft.provenance_json, "Provenance") ?? { origin: "human" };
      if (provenance.origin !== "human" && provenance.origin !== "ai") {
        throw new Error("Provenance origin must be human or ai.");
      }
      const payload = {
        market: draft.market.trim().toUpperCase(), locale: draft.locale.trim().toLowerCase(),
        service: draft.service.trim(), region: draft.region.trim(),
        service_slug: draft.service_slug.trim(), region_slug: draft.region_slug.trim(),
        title: draft.title.trim(), description: draft.description.trim(),
        ...(structuredData ? { structured_data: structuredData } : {}),
        body: draft.body.trim(), provenance,
      };
      const result = await api<{ version: EditorialVersionDetail }>("/operator/growth-content/drafts", undefined, {
        method: "POST", body: JSON.stringify(payload),
      });
      setSelectedId(result.version.id);
      setShowDraftForm(false);
      setDraft(emptyDraft);
      setNotice(`Created immutable draft version ${result.version.page.version}.`);
      await loadQueue();
    } catch (reason) {
      setError(apiErrorMessage(reason));
    } finally {
      setBusy(false);
    }
  }

  async function mutateVersion(versionId: string, action: string, body?: Record<string, unknown>, success = "Growth content updated.") {
    setBusy(true); setError(""); setNotice("");
    try {
      await api(`/operator/growth-content/versions/${encodeURIComponent(versionId)}/${action}`, undefined, {
        method: "POST",
        ...(body ? { body: JSON.stringify(body) } : {}),
      });
      setNotice(success);
      await loadQueue();
      await Promise.all([loadDetail(versionId), loadEvents(versionId)]);
    } catch (reason) {
      setError(apiErrorMessage(reason));
    } finally {
      setBusy(false);
    }
  }

  function startRevision(version: EditorialVersionDetail) {
    const page = version.page;
    setDraft({
      market: page.key.market, locale: page.key.locale, service: page.key.service, region: page.key.region,
      service_slug: page.service_slug, region_slug: page.region_slug, title: page.title,
      description: page.description, structured_data_json: page.structured_data ? JSON.stringify(page.structured_data, null, 2) : "",
      body: page.body, provenance_json: JSON.stringify(version.ai_provenance?.origin ? version.ai_provenance : { origin: "human" }, null, 2),
    });
    setShowDraftForm(true);
    setNotice("A new draft will be created. The selected immutable version will not be edited.");
    setError("");
  }

  const isOperator = Boolean(identity?.roles.includes("operator"));
  const canAuthor = capabilities?.can_author ?? false;
  const canReview = capabilities?.can_review ?? false;
  const canPublish = capabilities?.can_publish ?? false;
  const ownVersion = selectedVersion?.author_identity_id === identity?.identity_id;
  const selectedStatus = selectedVersion?.page.status;
  const submittedAt = selectedVersion?.submitted_at ?? events.find((event) => event.to_status === "submitted")?.created_at;
  const approvedAt = selectedVersion?.approved_at ?? events.find((event) => event.to_status === "approved")?.created_at;

  return (
    <main className="app-shell">
      <header className="topbar">
        <div className="brand"><div className="brand-mark small">M</div><div><strong>Marketplace</strong><span>Growth editorial</span></div></div>
        <div className="account"><a href="/">Marketplace home</a>{identity?.phone && <span>{identity.phone}</span>}</div>
      </header>

      <section className="welcome">
        <div><p className="eyebrow">CONTENT OPERATIONS</p><h1>Growth editorial workspace</h1>
          <p className="muted">Create immutable content versions, review submissions, and publish only through the server-authorized lifecycle.</p></div>
        <div className="market-chip"><span className="status-dot" /> Tenant-scoped</div>
      </section>

      {identityLoading && <div className="panel" role="status">Checking operator session…</div>}
      {!identityLoading && !identity && <div className="notice error">{error || "Sign in to the marketplace before opening the editorial workspace."} <a href="/">Return to sign in</a></div>}
      {!identityLoading && identity && !isOperator && <div className="notice error">An active operator membership is required for Growth editorial actions. <a href="/">Return to marketplace</a></div>}

      {isOperator && (
        <>
          <section className="panel section-top">
            <div className="panel-heading"><div><p className="eyebrow">SERVER-RESOLVED PERMISSIONS</p><h2>Available actions</h2></div><button className="button-secondary compact" disabled={queueLoading} onClick={() => void loadQueue()}>Refresh queue</button></div>
            <div className="button-row" aria-label="Growth capabilities">
              <span className={canAuthor ? "status-pill status-completed" : "status-pill status-requested"}>Author {canAuthor ? "enabled" : "not granted"}</span>
              <span className={canReview ? "status-pill status-completed" : "status-pill status-requested"}>Review {canReview ? "enabled" : "not granted"}</span>
              <span className={canPublish ? "status-pill status-completed" : "status-pill status-requested"}>Publish {canPublish ? "enabled" : "not granted"}</span>
            </div>
            <p className="footnote">These hints come from active operator action grants. Every mutation is still authorized again by the API; hiding a button is not a security boundary.</p>
          </section>

          {error && <div className="notice error" role="alert">{error}</div>}
          {notice && <div className="notice success" role="status">{notice}</div>}

          <div className="workspace-grid section-top">
            <section className="panel">
              <div className="panel-heading"><div><p className="eyebrow">VERSION QUEUE</p><h2>Editorial versions</h2></div><span className="step-number">{versions.length}</span></div>
              <div className="form-stack">
                <div className="field-grid">
                  <div><label htmlFor="growth-market-filter">Market</label><input id="growth-market-filter" value={market} onChange={(event) => setMarket(event.target.value)} placeholder="OM" /></div>
                  <div><label htmlFor="growth-locale-filter">Locale</label><input id="growth-locale-filter" value={locale} onChange={(event) => setLocale(event.target.value)} placeholder="en" /></div>
                </div>
                <div className="field-grid">
                  <div><label htmlFor="growth-service-filter">Service ID</label><input id="growth-service-filter" value={service} onChange={(event) => setService(event.target.value)} /></div>
                  <div><label htmlFor="growth-region-filter">Region code</label><input id="growth-region-filter" value={region} onChange={(event) => setRegion(event.target.value)} /></div>
                </div>
                <label htmlFor="growth-status-filter">Lifecycle status</label>
                <select id="growth-status-filter" value={status} onChange={(event) => setStatus(event.target.value)}>
                  <option value="">All statuses</option>
                  {["draft","submitted","approved","rejected","scheduled","published","unpublished","retired","cancelled"].map((item) => <option key={item} value={item}>{item}</option>)}
                </select>
              </div>
              {queueLoading && <p className="muted small-text" role="status">Loading tenant-scoped versions…</p>}
              <div className="order-list">
                {versions.map((version) => (
                  <button type="button" className={selectedId === version.id ? "order-card selected" : "order-card"} key={version.id} onClick={() => setSelectedId(version.id)}>
                    <div className="order-top"><strong>{version.page.title}</strong><span className={`status-pill status-${version.page.status}`}>{version.page.status}</span></div>
                    <p>{version.page.key.market} · {version.page.key.locale} · {version.page.key.service} · {version.page.key.region}</p>
                    <p className="muted small-text">Version {version.page.version} · Author {version.author_identity_id.slice(0, 10)} · {formatDate(version.created_at)}</p>
                  </button>
                ))}
                {!queueLoading && versions.length === 0 && <div className="empty-state"><span>◇</span><strong>No matching content versions</strong><p>Change the filters or create a new draft if you have the author grant.</p></div>}
              </div>
              {nextCursor && <button className="button-secondary" disabled={queueLoading} onClick={() => void loadQueue(nextCursor, true)}>Load more versions</button>}
            </section>

            <section className="panel">
              <div className="panel-heading"><div><p className="eyebrow">IMMUTABLE VERSION</p><h2>{selectedVersion?.page.title ?? "Select a version"}</h2></div></div>
              {selectedVersion ? (
                <>
                  <div className="order-top"><span className={`status-pill status-${selectedStatus}`}>{selectedStatus}</span><strong>Version {selectedVersion.page.version}</strong></div>
                  <p>{selectedVersion.page.description}</p>
                  <p className="muted small-text">{selectedVersion.page.key.market} / {selectedVersion.page.key.locale} / {selectedVersion.page.key.service} / {selectedVersion.page.key.region}</p>
                  <div className="event-meta">
                    <p><strong>Author:</strong> {selectedVersion.author_identity_id}</p>
                    <p><strong>Reviewer:</strong> {selectedVersion.reviewer_identity_id ?? "—"}</p>
                    <p><strong>Publisher:</strong> {selectedVersion.publisher_identity_id ?? "—"}</p>
                    <p><strong>Created:</strong> {formatDate(selectedVersion.created_at)}</p>
                    <p><strong>Submitted:</strong> {formatDate(submittedAt)}</p>
                    <p><strong>Approved:</strong> {formatDate(approvedAt)}</p>
                    <p><strong>Published:</strong> {formatDate(selectedVersion.published_at ?? selectedVersion.page.published_at)}</p>
                    <p><strong>Approval reference:</strong> {selectedVersion.approval_reference ?? "—"}</p>
                  </div>
                  {detailLoading && <p className="muted small-text" role="status">Loading immutable version detail…</p>}
                  {detail && <details className="section-top"><summary>Immutable page body</summary><p className="editorial-body">{detail.page.body}</p></details>}
                  {detail?.page.structured_data && <details className="section-top"><summary>Structured data</summary><pre className="editorial-json">{JSON.stringify(detail.page.structured_data, null, 2)}</pre></details>}
                  <details className="section-top"><summary>AI/source provenance</summary><pre className="editorial-json">{JSON.stringify(detail?.ai_provenance ?? selectedVersion.ai_provenance ?? {}, null, 2)}</pre></details>

                  <div className="section-top form-stack">
                    {canAuthor && ownVersion && selectedStatus === "draft" && <button disabled={busy} onClick={() => void mutateVersion(selectedVersion.id, "submit", undefined, "Draft submitted for independent review.")}>Submit for review</button>}
                    {canAuthor && <button className="button-secondary" disabled={busy || detailLoading || !detail} onClick={() => detail && startRevision(detail)}>Create new draft version from this content</button>}

                    {canReview && selectedStatus === "submitted" && !ownVersion && (
                      <div className="form-stack action-panel">
                        <h3>Independent review</h3>
                        <label htmlFor="growth-review-reason">Review reason</label>
                        <textarea id="growth-review-reason" value={reviewReason} onChange={(event) => setReviewReason(event.target.value)} rows={3} />
                        <label htmlFor="growth-approval-reference">Approval reference (required to approve)</label>
                        <input id="growth-approval-reference" value={approvalReference} onChange={(event) => setApprovalReference(event.target.value)} />
                        <div className="button-row">
                          <button disabled={busy || reviewReason.trim().length < 8 || approvalReference.trim().length < 3} onClick={() => void mutateVersion(selectedVersion.id, "review", { approve: true, reason: reviewReason.trim(), approval_reference: approvalReference.trim() }, "Version approved for publication.")}>Approve</button>
                          <button className="button-secondary" disabled={busy || reviewReason.trim().length < 8} onClick={() => void mutateVersion(selectedVersion.id, "review", { approve: false, reason: reviewReason.trim() }, "Version rejected with an immutable review event.")}>Reject</button>
                        </div>
                      </div>
                    )}

                    {canPublish && selectedStatus === "approved" && (
                      <div className="form-stack action-panel">
                        <h3>Publish approved version</h3>
                        <label htmlFor="growth-publish-reason">Publication reason</label>
                        <input id="growth-publish-reason" value={publishReason} onChange={(event) => setPublishReason(event.target.value)} />
                        <label htmlFor="growth-scheduled-for">Schedule time (optional, browser local time)</label>
                        <input id="growth-scheduled-for" type="datetime-local" value={scheduledFor} onChange={(event) => setScheduledFor(event.target.value)} />
                        <button disabled={busy || publishReason.trim().length < 8} onClick={() => void mutateVersion(selectedVersion.id, "publish", { reason: publishReason.trim(), ...(scheduledFor ? { scheduled_for: new Date(scheduledFor).toISOString() } : {}) }, scheduledFor ? "Publication scheduled." : "Version published.")}>{scheduledFor ? "Schedule publication" : "Publish now"}</button>
                      </div>
                    )}

                    {canPublish && selectedStatus === "published" && (
                      <div className="form-stack action-panel">
                        <h3>Unpublish</h3>
                        <label htmlFor="growth-unpublish-reason">Reason</label>
                        <input id="growth-unpublish-reason" value={unpublishReason} onChange={(event) => setUnpublishReason(event.target.value)} />
                        <button className="button-secondary" disabled={busy || unpublishReason.trim().length < 8} onClick={() => void mutateVersion(selectedVersion.id, "unpublish", { reason: unpublishReason.trim() }, "Version unpublished. Public page resolution must now return not found.")}>Unpublish version</button>
                      </div>
                    )}
                  </div>
                </>
              ) : <p className="muted">Select a version from the tenant-scoped queue to inspect its immutable state and event history.</p>}
            </section>
          </div>

          {selectedVersion && (
            <section className="panel section-top">
              <div className="panel-heading"><div><p className="eyebrow">APPEND-ONLY AUDIT</p><h2>Lifecycle event history</h2></div></div>
              {eventsLoading && <p className="muted" role="status">Loading lifecycle events…</p>}
              <div className="order-list">
                {events.map((event) => (
                  <article className="order-card" key={event.id}>
                    <div className="order-top"><strong>{event.event_type.replaceAll("_", " ")}</strong><span className="status-pill">{event.from_status ? `${event.from_status} → ${event.to_status}` : event.to_status}</span></div>
                    <p>{event.reason}</p>
                    <p className="muted small-text">{formatDate(event.created_at)} · {event.actor_kind} · {event.actor_identity_id ?? "system"}</p>
                    {event.approval_reference && <p className="muted small-text">Approval reference: {event.approval_reference}</p>}
                  </article>
                ))}
                {!eventsLoading && events.length === 0 && <p className="muted small-text">No lifecycle events are available for this version.</p>}
              </div>
            </section>
          )}

          {canAuthor && (
            <section className="panel section-top">
              <div className="panel-heading"><div><p className="eyebrow">AUTHORING</p><h2>{showDraftForm ? "Create immutable draft version" : "Create content"}</h2></div>
                <button className="button-secondary compact" onClick={() => { setShowDraftForm((value) => !value); setDraft(emptyDraft); }}>{showDraftForm ? "Close form" : "New draft"}</button>
              </div>
              {showDraftForm && (
                <form className="form-stack" onSubmit={createDraft}>
                  <p className="footnote">Each submission creates a new immutable version. Existing drafts and published content are never edited in place.</p>
                  <div className="field-grid">
                    <div><label htmlFor="growth-market">Market code</label><input id="growth-market" required maxLength={8} value={draft.market} onChange={(event) => updateDraft("market", event.target.value)} placeholder="OM" /></div>
                    <div><label htmlFor="growth-locale">Locale</label><input id="growth-locale" required value={draft.locale} onChange={(event) => updateDraft("locale", event.target.value)} placeholder="en" /></div>
                  </div>
                  <div className="field-grid">
                    <div><label htmlFor="growth-service">Service ID</label><input id="growth-service" required value={draft.service} onChange={(event) => updateDraft("service", event.target.value)} /></div>
                    <div><label htmlFor="growth-service-slug">Service URL slug</label><input id="growth-service-slug" required value={draft.service_slug} onChange={(event) => updateDraft("service_slug", event.target.value)} /></div>
                  </div>
                  <div className="field-grid">
                    <div><label htmlFor="growth-region">Region code</label><input id="growth-region" required value={draft.region} onChange={(event) => updateDraft("region", event.target.value)} /></div>
                    <div><label htmlFor="growth-region-slug">Region URL slug</label><input id="growth-region-slug" required value={draft.region_slug} onChange={(event) => updateDraft("region_slug", event.target.value)} /></div>
                  </div>
                  <label htmlFor="growth-title">Title (max 160 characters)</label><input id="growth-title" required maxLength={160} value={draft.title} onChange={(event) => updateDraft("title", event.target.value)} />
                  <label htmlFor="growth-description">Description (max 320 characters)</label><textarea id="growth-description" required maxLength={320} rows={2} value={draft.description} onChange={(event) => updateDraft("description", event.target.value)} />
                  <label htmlFor="growth-body">Page body (minimum 200 characters and 40 words)</label><textarea id="growth-body" required minLength={200} maxLength={50000} rows={8} value={draft.body} onChange={(event) => updateDraft("body", event.target.value)} />
                  <label htmlFor="growth-structured-data">Structured data JSON (optional, object only)</label><textarea id="growth-structured-data" rows={4} value={draft.structured_data_json} onChange={(event) => updateDraft("structured_data_json", event.target.value)} placeholder='{"@type":"Service"}' />
                  <label htmlFor="growth-provenance">Immutable AI/source provenance JSON</label><textarea id="growth-provenance" rows={4} value={draft.provenance_json} onChange={(event) => updateDraft("provenance_json", event.target.value)} />
                  <button disabled={busy}>{busy ? "Creating…" : "Create draft version"}</button>
                </form>
              )}
            </section>
          )}
        </>
      )}

      <footer className="app-footer"><span>Marketplace · Growth editorial</span><span>Published versions are immutable. Every lifecycle transition is server-authorized and audited.</span></footer>
    </main>
  );
}
