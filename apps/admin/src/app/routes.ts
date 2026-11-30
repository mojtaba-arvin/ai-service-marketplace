// Client navigation only: this registry never mounts API handlers or authorizes requests.
// ADMIN-002 owns the initial shell; downstream feature pages compose here instead of
// creating a second client router. The Go operator route registry and its single
// mvp_http.go hook are separate shared integration work coordinated by Issue #232.
export type AdminRouteId = "overview" | "feature-flags" | "markets";

export interface AdminRoute {
  id: AdminRouteId;
  path: string;
  label: string;
  title: string;
  description: string;
  section: "Workspace" | "Configuration";
}

export const adminRoutes: readonly AdminRoute[] = [
  {
    id: "overview",
    path: "/",
    label: "Overview",
    title: "Operations overview",
    description: "A single, consistent entry point for authorized marketplace operations.",
    section: "Workspace"
  },
  {
    id: "feature-flags",
    path: "/feature-flags",
    label: "Feature flags",
    title: "Feature flag configuration",
    description: "Review tenant-scoped defaults and market or category overrides.",
    section: "Configuration"
  },
  {
    id: "markets",
    path: "/markets",
    label: "Markets",
    title: "Market configuration",
    description: "Open the existing market configuration capability without creating a second source of truth.",
    section: "Configuration"
  }
];

export function resolveAdminRoute(pathname: string): AdminRoute {
  const normalized = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return adminRoutes.find((route) => route.path === normalized) ?? adminRoutes[0];
}
