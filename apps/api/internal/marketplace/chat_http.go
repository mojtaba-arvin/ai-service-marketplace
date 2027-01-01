package marketplace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
)

const (
	orderChatRequestMaxBytes = 20 * 1024
	orderChatStreamPageSize  = 50
	orderChatPollInterval    = time.Second
	orderChatHeartbeat       = 15 * time.Second
)

type sendOrderChatMessageRequest struct {
	ClientMessageID string `json:"client_message_id"`
	Body            string `json:"body"`
}

type orderChatMessageResponse struct {
	ID               string    `json:"id"`
	SenderRole       string    `json:"sender_role"`
	Body             string    `json:"body"`
	ContactRedacted  bool      `json:"contact_redacted"`
	RedactionReasons []string  `json:"redaction_reasons"`
	CreatedAt        time.Time `json:"created_at"`
}

type orderChatHistoryResponse struct {
	Messages   []orderChatMessageResponse `json:"messages"`
	NextCursor string                     `json:"next_cursor,omitempty"`
}

func (h *Handler) serveOrderChat(w http.ResponseWriter, r *http.Request) bool {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "v1" || parts[1] != "orders" || parts[3] != "chat" {
		return false
	}
	if len(parts) != 5 || parts[2] == "" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	orderID := parts[2]
	switch parts[4] {
	case "messages":
		switch r.Method {
		case http.MethodPost:
			h.sendOrderChatMessage(w, r, orderID)
		case http.MethodGet:
			h.listOrderChatMessages(w, r, orderID)
		default:
			w.Header().Set("Allow", "GET, POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return true
	case "stream":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		h.streamOrderChat(w, r, orderID)
		return true
	default:
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
}

func (h *Handler) orderChatPrincipal(r *http.Request) (chat.Principal, error) {
	principal, err := h.principal(r)
	if err != nil {
		return chat.Principal{}, err
	}
	if strings.TrimSpace(h.DefaultTenantID) == "" || principal.IdentityID == "" {
		return chat.Principal{}, ErrSessionInvalid
	}
	return chat.Principal{TenantID: h.DefaultTenantID, IdentityID: principal.IdentityID}, nil
}

func (h *Handler) sendOrderChatMessage(w http.ResponseWriter, r *http.Request, orderID string) {
	if h.Chat == nil {
		writeError(w, http.StatusServiceUnavailable, "order chat is unavailable")
		return
	}
	principal, err := h.orderChatPrincipal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var request sendOrderChatMessageRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, orderChatRequestMaxBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid order chat request")
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid order chat request")
		return
	}
	message, replayed, err := h.Chat.Send(r.Context(), principal, orderID, request.ClientMessageID, request.Body)
	if err != nil {
		writeOrderChatError(w, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"message":  orderChatMessageDTO(message),
		"replayed": replayed,
	})
}

func (h *Handler) listOrderChatMessages(w http.ResponseWriter, r *http.Request, orderID string) {
	if h.Chat == nil {
		writeError(w, http.StatusServiceUnavailable, "order chat is unavailable")
		return
	}
	principal, err := h.orderChatPrincipal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid history limit")
			return
		}
	}
	page, err := h.Chat.List(r.Context(), principal, orderID, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		writeOrderChatError(w, err)
		return
	}
	response := orderChatHistoryResponse{
		Messages:   make([]orderChatMessageResponse, 0, len(page.Messages)),
		NextCursor: page.NextCursor,
	}
	for _, message := range page.Messages {
		response.Messages = append(response.Messages, orderChatMessageDTO(message))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) streamOrderChat(w http.ResponseWriter, r *http.Request, orderID string) {
	if h.Chat == nil {
		writeError(w, http.StatusServiceUnavailable, "order chat is unavailable")
		return
	}
	principal, err := h.orderChatPrincipal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = chat.CursorAt(time.Now().UTC())
	}
	page, err := h.Chat.ListAfter(r.Context(), principal, orderID, cursor, orderChatStreamPageSize)
	if err != nil {
		writeOrderChatError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is unavailable")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	cursor = writeOrderChatStreamMessages(w, flusher, page.Messages, cursor)
	poll := time.NewTicker(orderChatPollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(orderChatHeartbeat)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-poll.C:
			next, listErr := h.Chat.ListAfter(r.Context(), principal, orderID, cursor, orderChatStreamPageSize)
			if listErr != nil {
				if errors.Is(listErr, chat.ErrChatForbidden) {
					return
				}
				var rateLimitErr *chat.RateLimitError
				if errors.As(listErr, &rateLimitErr) {
					retryAfter := rateLimitErr.RetryAfterSeconds()
					_, _ = fmt.Fprintf(w, "event: rate-limited\\ndata: {\\"retry_after\\":%d}\\n\\n", retryAfter)
					flusher.Flush()
					return
				}
				_, _ = fmt.Fprint(w, "event: chat-unavailable\ndata: {\"error\":\"order chat unavailable\"}\n\n")
				flusher.Flush()
				return
			}
			cursor = writeOrderChatStreamMessages(w, flusher, next.Messages, cursor)
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

func writeOrderChatStreamMessages(w http.ResponseWriter, flusher http.Flusher, messages []chat.Message, cursor string) string {
	for _, message := range messages {
		messageCursor := chat.CursorForMessage(message)
		data, err := json.Marshal(orderChatMessageDTO(message))
		if err != nil {
			continue
		}
		if _, err := fmt.Fprintf(w, "id: %s\nevent: order-chat-message\ndata: %s\n\n", messageCursor, data); err != nil {
			return cursor
		}
		cursor = messageCursor
		flusher.Flush()
	}
	return cursor
}

func orderChatMessageDTO(message chat.Message) orderChatMessageResponse {
	return orderChatMessageResponse{
		ID:               message.ID,
		SenderRole:       message.SenderRole,
		Body:             message.Body,
		ContactRedacted:  message.ContactRedacted,
		RedactionReasons: append([]string{}, message.RedactionReasons...),
		CreatedAt:        message.CreatedAt.UTC(),
	}
}

func writeOrderChatError(w http.ResponseWriter, err error) {
	var rateLimitErr *chat.RateLimitError
	if errors.As(err, &rateLimitErr) {
		w.Header().Set("Retry-After", strconv.Itoa(rateLimitErr.RetryAfterSeconds()))
		writeError(w, http.StatusTooManyRequests, "order chat rate limit exceeded")
		return
	}
	switch {
	case errors.Is(err, chat.ErrChatInvalid), errors.Is(err, chat.ErrChatCursorInvalid):
		writeError(w, http.StatusBadRequest, "invalid order chat request")
	case errors.Is(err, chat.ErrChatForbidden):
		// Avoid disclosing whether an order exists to a nonparticipant.
		writeError(w, http.StatusNotFound, "order not found")
	case errors.Is(err, chat.ErrChatIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency key conflict")
	case errors.Is(err, chat.ErrChatUnavailable):
		writeError(w, http.StatusServiceUnavailable, "order chat is unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "order chat request failed")
	}
}
