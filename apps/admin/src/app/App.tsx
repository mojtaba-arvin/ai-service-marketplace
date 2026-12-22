import { useEffect, useState } from "react";
import { adminRoutes, resolveAdminRoute, type AdminRoute } from "./routes";

function useAdminRoute(): [AdminRoute, (path: string) => void] {
  const [pathname, setPathname] = useState(() => window.location.pathname);

  useEffect(() => {
    const onPopState = () => setPathname(window.location.pathname);
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const navigate = (path: string) => {
    if (path !== window.location.pathname) {
      window.history.pushState({}, "", path);
      setPathname(path);
    }
  };

  return [resolveAdminRoute(pathname), navigate];
}

function Brand() {
  return (
    <div className="brand-lockup">
      <div className="brand-symbol" aria-hidden="true">M</div>
      <div>
        <strong>Marketplace</strong>
        <span>Operations console</span>
      </div>
    </div>
  );
}

function Sidebar({ activePath, navigate }: { activePath: string; navigate: (path: string) => void }) {
  const sections = ["Workspace", "Configuration"] as const;
  return (
    <aside className="sidebar">
      <Brand />
      <div className="workspace-label">WORKSPACE</div>
      <div className="tenant-switcher" aria-label="Current workspace">
        <span className="tenant-avatar">T</span>
        <span><strong>Current tenant</strong><small>Resolved by your session</small></span>
        <span className="chevron" aria-hidden="true">⌄</span>
      </div>
      <nav aria-label="Main navigation" className="navigation">
        {sections.map((section) => (
          <div className="nav-section" key={section}>
            <p>{section}</p>
            {adminRoutes.filter((route) => route.section === section).map((route) => (
              <a
                key={route.id}
                href={route.path}
                className={activePath === route.path ? "nav-link active" : "nav-link"}
                aria-current={activePath === route.path ? "page" : undefined}
                onClick={(event) => {
                  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                  event.preventDefault();
                  navigate(route.path);
                }}
              >
                <span className="nav-icon" aria-hidden="true">{route.id === "overview" ? "⌂" : route.id === "feature-flags" ? "◈" : "◎"}</span>
                {route.label}
                {route.id === "feature-flags" && <span className="nav-tag">NEW</span>}
              </a>
            ))}
          </div>
        ))}
      </nav>
      <div className="sidebar-footer">
        <div className="security-mark" aria-hidden="true">✓</div>
        <div><strong>Security first</strong><span>Server-authorized actions</span></div>
      </div>
    </aside>
  );
}

function PageHeader({ route }: { route: AdminRoute }) {
  return (
    <header className="page-header">
      <div className="breadcrumbs"><span>Operations</span><span aria-hidden="true">/</span><strong>{route.label}</strong></div>
      <div className="header-actions">
        <span className="environment"><i aria-hidden="true" /> Internal workspace</span>
        <div className="avatar" aria-label="Signed-in operator">OP</div>
      </div>
    </header>
  );
}

function OverviewPage({ navigate }: { navigate: (path: string) => void }) {
  return (
    <>
      <div className="page-intro">
        <div><p className="eyebrow">WORKSPACE</p><h1>Operations overview</h1><p className="subtitle">Your starting point for safe, tenant-scoped marketplace operations.</p></div>
        <span className="readiness-pill"><i aria-hidden="true" /> Foundations in progress</span>
      </div>
      <section className="welcome-panel">
        <div className="welcome-copy"><p className="eyebrow">MARKETPLACE CONTROL PLANE</p><h2>One workspace.<br />Clear operational boundaries.</h2><p>Manage configuration through dedicated capabilities. Every protected action remains authorized by the server, never by the visibility of a control in this console.</p><button onClick={() => navigate("/feature-flags")}>Open feature flags <span aria-hidden="true">→</span></button></div>
        <div className="welcome-art" aria-hidden="true"><div className="orbit orbit-one" /><div className="orbit orbit-two" /><div className="orbit-core">M</div><span className="orbit-node node-one">✓</span><span className="orbit-node node-two">↗</span><span className="orbit-node node-three">◈</span></div>
      </section>
      <div className="section-heading"><div><p className="eyebrow">CONFIGURATION</p><h2>Operational areas</h2></div><span className="section-note">Capabilities appear as their server contracts are integrated.</span></div>
      <div className="area-grid">
        <button className="area-card" onClick={() => navigate("/feature-flags")}><span className="area-icon purple">◈</span><span className="area-title">Feature flags</span><span className="area-description">Tenant defaults and market/category overrides.</span><span className="area-link">View configuration <b>→</b></span></button>
        <button className="area-card" onClick={() => navigate("/markets")}><span className="area-icon green">◎</span><span className="area-title">Markets</span><span className="area-description">Use the established market configuration lifecycle.</span><span className="area-link">View market area <b>→</b></span></button>
      </div>
    </>
  );
}

function FeatureFlagsPage() {
  return (
    <>
      <div className="page-intro">
        <div><p className="eyebrow">CONFIGURATION / ROLLOUT</p><h1>Feature flags</h1><p className="subtitle">Tenant-owned defaults with explicit market and category overrides.</p></div>
        <span className="status-pill">Integration pending</span>
      </div>
      <section className="notice-panel" aria-live="polite">
        <div className="notice-icon" aria-hidden="true">◈</div>
        <div><p className="notice-title">No configuration has been loaded</p><p className="notice-body">The server-side feature-flag API, persisted grant and migration are not yet integrated. This page intentionally shows no sample values and exposes no write controls until authoritative data and authorization are available.</p><div className="notice-meta"><span>Read state: unavailable</span><span>Write state: disabled</span></div></div>
      </section>
      <section className="principle-grid">
        <article><span>01</span><h3>Tenant isolated</h3><p>Tenant identity comes from the authenticated server session, never from a form field.</p></article>
        <article><span>02</span><h3>Explicit precedence</h3><p>Category override, then market override, then the tenant default.</p></article>
        <article><span>03</span><h3>Audited changes</h3><p>Version checks, a required reason and append-only audit must commit together.</p></article>
      </section>
    </>
  );
}

function MarketsPage() {
  return (
    <>
      <div className="page-intro"><div><p className="eyebrow">CONFIGURATION / MARKETPLACE</p><h1>Markets</h1><p className="subtitle">Market metadata remains owned by the existing market configuration service.</p></div><span className="status-pill">Existing capability</span></div>
      <section className="notice-panel">
        <div className="notice-icon green" aria-hidden="true">◎</div>
        <div><p className="notice-title">Use the existing market configuration API</p><p className="notice-body">This shell does not duplicate market metadata, validation, versioning or audit history. The market feature will connect to the existing API through its documented contract.</p><div className="notice-meta"><span>Source of truth: existing market service</span><span>No duplicate store</span></div></div>
      </section>
    </>
  );
}

export default function App() {
  const [route, navigate] = useAdminRoute();
  return (
    <div className="app-frame">
      <Sidebar activePath={route.path} navigate={navigate} />
      <main className="main-panel">
        <PageHeader route={route} />
        <div className="page-content">
          {route.id === "overview" && <OverviewPage navigate={navigate} />}
          {route.id === "feature-flags" && <FeatureFlagsPage />}
          {route.id === "markets" && <MarketsPage />}
        </div>
        <footer className="page-footer"><span>Marketplace Operations</span><span>Internal console · UI is not an authorization boundary</span></footer>
      </main>
    </div>
  );
}
