package marketplace

import (
	"net/http"
	"sort"
	"strings"
)

type operatorAdminRouteHandler func(*Handler, http.ResponseWriter, *http.Request)

type operatorAdminRoute struct {
	path    string
	methods map[string]operatorAdminRouteHandler
}

// operatorAdminRouteRegistry is the single registration point for platform
// operator administration APIs. Feature-owned handlers remain in their modules.
var operatorAdminRouteRegistry = []operatorAdminRoute{
	{
		path: "/v1/operator/feature-flags",
		methods: map[string]operatorAdminRouteHandler{
			http.MethodGet:  (*Handler).serveOperatorFeatureFlags,
			http.MethodPost: (*Handler).writeOperatorFeatureFlag,
		},
	},
	{
		path: "/v1/operator/feature-flags/audit",
		methods: map[string]operatorAdminRouteHandler{
			http.MethodGet: (*Handler).serveOperatorFeatureFlagAudit,
		},
	},
}

func (h *Handler) serveOperatorAdminRoutes(w http.ResponseWriter, r *http.Request) bool {
	for _, route := range operatorAdminRouteRegistry {
		if r.URL.Path != route.path {
			continue
		}
		handler, ok := route.methods[r.Method]
		if !ok {
			allowed := make([]string, 0, len(route.methods))
			for method := range route.methods {
				allowed = append(allowed, method)
			}
			sort.Strings(allowed)
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		handler(h, w, r)
		return true
	}
	return false
}
