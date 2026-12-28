package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const (
	supportKnowledgeTenantPath = "/v1/support/knowledge"
	supportKnowledgePlatformPath = "/v1/platform/support/knowledge"
)

func (h *Handler) serveSupportKnowledge(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	platform := false
	prefix := supportKnowledgeTenantPath
	if path == supportKnowledgePlatformPath || strings.HasPrefix(path, supportKnowledgePlatformPath+"/") {
		platform = true
		prefix = supportKnowledgePlatformPath
	} else if path != supportKnowledgeTenantPath && !strings.HasPrefix(path, supportKnowledgeTenantPath+"/") {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "support knowledge is unavailable")
		return true
	}
	principal, err := h.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return true
	}
	if principal.SessionID == "test-session" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	tenantID, role := h.DefaultTenantID, RoleSupport
	if platform {
		tenantID, role = platformTenantID, RoleOperator
	}
	actor, err := h.Store.ResolveActor(r.Context(), principal.IdentityID, tenantID, role)
	if err != nil {
		writeError(w, http.StatusForbidden, "active support membership or platform operator membership is required")
		return true
	}
	suffix := strings.TrimPrefix(path, prefix)
	if suffix == "/search" && r.Method == http.MethodGet {
		query := r.URL.Query()
		limit := 10
		if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
			parsed, parseErr := strconv.Atoi(raw)
			if parseErr != nil {
				writeError(w, http.StatusBadRequest, "limit must be an integer")
				return true
			}
			limit = parsed
		}
		results, searchErr := h.Store.SearchPublishedSupportKnowledge(r.Context(), actor, platform,
			query.Get("market_code"), query.Get("locale"), query.Get("q"), limit)
		if writeSupportKnowledgeError(w, searchErr) {
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": results})
		return true
	}
	if suffix == "/articles" && r.Method == http.MethodPost {
		var input struct {
			MarketCode string `json:"market_code"`
			Locale string `json:"locale"`
			Category string `json:"category"`
			Title string `json:"title"`
			Body string `json:"body"`
			Reason string `json:"reason"`
		}
		if err = decodeSupportKnowledgeJSON(w, r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid support knowledge article request")
			return true
		}
		article, revision, createErr := h.Store.CreateSupportKnowledgeArticle(r.Context(), actor, platform,
			input.MarketCode, input.Locale, input.Category, input.Title, input.Body, input.Reason)
		if writeSupportKnowledgeError(w, createErr) {
			return true
		}
		writeJSON(w, http.StatusCreated, map[string]any{"article": article, "revision": revision})
		return true
	}
	parts := strings.Split(strings.Trim(suffix, "/"), "/")
	if len(parts) == 2 && parts[0] == "articles" && parts[1] != "" && r.Method == http.MethodGet {
		article, revision, getErr := h.Store.GetSupportKnowledgeArticle(r.Context(), actor, platform, parts[1])
		if writeSupportKnowledgeError(w, getErr) {
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"article": article, "revision": revision})
		return true
	}
	if len(parts) == 3 && parts[0] == "articles" && parts[1] != "" && r.Method == http.MethodPost {
		articleID := parts[1]
		switch parts[2] {
		case "revisions":
			var input struct {
				ExpectedCurrentRevisionNo int64 `json:"expected_current_revision_no"`
				Title string `json:"title"`
				Body string `json:"body"`
				Reason string `json:"reason"`
			}
			if err = decodeSupportKnowledgeJSON(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid support knowledge revision request")
				return true
			}
			article, revision, createErr := h.Store.CreateSupportKnowledgeRevision(r.Context(), actor, platform,
				articleID, input.ExpectedCurrentRevisionNo, input.Title, input.Body, input.Reason)
			if writeSupportKnowledgeError(w, createErr) {
				return true
			}
			writeJSON(w, http.StatusCreated, map[string]any{"article": article, "revision": revision})
			return true
		case "submit-review":
			var input struct {
				RevisionNo int64 `json:"revision_no"`
				Reason string `json:"reason"`
			}
			if err = decodeSupportKnowledgeJSON(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid support knowledge review submission")
				return true
			}
			revision, submitErr := h.Store.SubmitSupportKnowledgeReview(r.Context(), actor, platform,
				articleID, input.RevisionNo, input.Reason)
			if writeSupportKnowledgeError(w, submitErr) {
				return true
			}
			writeJSON(w, http.StatusOK, map[string]any{"revision": revision})
			return true
		case "review":
			var input struct {
				RevisionNo int64 `json:"revision_no"`
				Decision string `json:"decision"`
				Reason string `json:"reason"`
			}
			if err = decodeSupportKnowledgeJSON(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid support knowledge review decision")
				return true
			}
			revision, reviewErr := h.Store.ReviewSupportKnowledgeRevision(r.Context(), actor, platform,
				articleID, input.RevisionNo, input.Decision, input.Reason)
			if writeSupportKnowledgeError(w, reviewErr) {
				return true
			}
			writeJSON(w, http.StatusOK, map[string]any{"revision": revision})
			return true
		case "publish":
			var input struct {
				RevisionNo int64 `json:"revision_no"`
				Reason string `json:"reason"`
			}
			if err = decodeSupportKnowledgeJSON(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid support knowledge publication request")
				return true
			}
			article, revision, publishErr := h.Store.PublishSupportKnowledgeRevision(r.Context(), actor, platform,
				articleID, input.RevisionNo, input.Reason)
			if writeSupportKnowledgeError(w, publishErr) {
				return true
			}
			writeJSON(w, http.StatusOK, map[string]any{"article": article, "revision": revision})
			return true
		case "retire":
			var input struct {
				Reason string `json:"reason"`
			}
			if err = decodeSupportKnowledgeJSON(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid support knowledge retirement request")
				return true
			}
			article, retireErr := h.Store.RetireSupportKnowledgeArticle(r.Context(), actor, platform, articleID, input.Reason)
			if writeSupportKnowledgeError(w, retireErr) {
				return true
			}
			writeJSON(w, http.StatusOK, map[string]any{"article": article})
			return true
		}
	}
	writeError(w, http.StatusNotFound, "not found")
	return true
}

func decodeSupportKnowledgeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("request must contain one JSON object")
	}
	return nil
}

func writeSupportKnowledgeError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "explicit support knowledge grant is required")
	case errors.Is(err, ErrSupportKnowledgeInvalid):
		writeError(w, http.StatusBadRequest, "invalid support knowledge request or unavailable market/locale")
	case errors.Is(err, ErrSupportKnowledgeNotFound):
		writeError(w, http.StatusNotFound, "support knowledge article not found")
	case errors.Is(err, ErrSupportKnowledgeConflict):
		writeError(w, http.StatusConflict, "support knowledge revision is stale or no longer actionable")
	case errors.Is(err, ErrSupportKnowledgeUnavailable):
		writeError(w, http.StatusServiceUnavailable, "support knowledge is unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "support knowledge operation failed")
	}
	return true
}
