package marketplace

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

type operatorAdminRouteHandler func(*Handler, http.ResponseWriter, *http.Request)

type operatorAdminRoute struct {
	id      string
	owner   string
	issue   int
	method  string
	path    string
	handler operatorAdminRouteHandler
}

// operatorAdminRouteRegistry is the single immutable dispatch registry for
// platform operator APIs. Feature-owned handlers remain in their modules.
var operatorAdminRouteRegistry = []operatorAdminRoute{
	{
		id: "admin.feature-flags.list", owner: "marketplace.feature-flags", issue: 313,
		method: http.MethodGet, path: "/v1/operator/feature-flags",
		handler: (*Handler).serveOperatorFeatureFlags,
	},
	{
		id: "admin.feature-flags.write", owner: "marketplace.feature-flags", issue: 313,
		method: http.MethodPost, path: "/v1/operator/feature-flags",
		handler: (*Handler).writeOperatorFeatureFlag,
	},
	{
		id: "admin.feature-flags.audit", owner: "marketplace.feature-flags", issue: 313,
		method: http.MethodGet, path: "/v1/operator/feature-flags/audit",
		handler: (*Handler).serveOperatorFeatureFlagAudit,
	},
}

func validateOperatorAdminRouteRegistry(routes []operatorAdminRoute) error {
	ids := make(map[string]struct{}, len(routes))
	methodPaths := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		if strings.TrimSpace(route.id) == "" || strings.TrimSpace(route.owner) == "" ||
			route.issue <= 0 || route.method == "" || !strings.HasPrefix(route.path, "/v1/operator/") ||
			route.handler == nil {
			return fmt.Errorf("operator admin route descriptor is incomplete: %#v", route)
		}
		if _, exists := ids[route.id]; exists {
			return fmt.Errorf("duplicate operator admin route id %q", route.id)
		}
		ids[route.id] = struct{}{}
		key := route.method + " " + route.path
		if _, exists := methodPaths[key]; exists {
			return fmt.Errorf("duplicate operator admin route %q", key)
		}
		methodPaths[key] = struct{}{}
	}
	return nil
}

func init() {
	if err := validateOperatorAdminRouteRegistry(operatorAdminRouteRegistry); err != nil {
		panic(err)
	}
}

func (h *Handler) serveOperatorAdminRoutes(w http.ResponseWriter, r *http.Request) bool {
	var allowed []string
	for _, route := range operatorAdminRouteRegistry {
		if r.URL.Path != route.path {
			continue
		}
		if route.method == r.Method {
			route.handler(h, w, r)
			return true
		}
		allowed = append(allowed, route.method)
	}
	if len(allowed) == 0 {
		return false
	}
	sort.Strings(allowed)
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	return true
}
