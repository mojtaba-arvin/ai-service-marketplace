package observability

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
)

var securityCategories = [...]string{
	"otp_issuance",
	"otp_verification",
	"session_refresh",
	"session_revocation",
	"device_revocation",
	"authorization_denial",
}

var securityOutcomes = [...]string{
	"success",
	"invalid",
	"rate_limited",
	"delivery_failed",
	"replay",
	"denied",
	"error",
}

// SecurityMetrics stores only finite category/outcome counters. It never accepts
// identity, tenant, phone, IP, token, route, provider or user-controlled labels.
type SecurityMetrics struct {
	counters [len(securityCategories)][len(securityOutcomes)]atomic.Uint64
}

func NewSecurityMetrics() *SecurityMetrics {
	return &SecurityMetrics{}
}

func (m *SecurityMetrics) RecordSecurityEvent(category, outcome string) {
	if m == nil {
		return
	}
	ci, oi := -1, -1
	for i, value := range securityCategories {
		if value == category {
			ci = i
			break
		}
	}
	for i, value := range securityOutcomes {
		if value == outcome {
			oi = i
			break
		}
	}
	if ci >= 0 && oi >= 0 {
		m.counters[ci][oi].Add(1)
	}
}

func (m *SecurityMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !isLoopbackRemote(r.RemoteAddr) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	for i, category := range securityCategories {
		for j, outcome := range securityOutcomes {
			fmt.Fprintf(w, "ai_service_marketplace_auth_events_total{category=%q,outcome=%q} %d\n",
				category, outcome, m.counters[i][j].Load())
		}
	}
}

func isLoopbackRemote(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return false
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func observeAuthResponse(m *SecurityMetrics, r *http.Request, status int) {
	if m == nil {
		return
	}
	category := ""
	switch {
	case r.URL.Path == "/v1/auth/otp/request":
		category = "otp_issuance"
	case r.URL.Path == "/v1/auth/otp/verify":
		category = "otp_verification"
	case r.URL.Path == "/v1/auth/session/refresh":
		category = "session_refresh"
	case r.URL.Path == "/v1/auth/session/revoke":
		category = "session_revocation"
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/auth/devices/"):
		category = "device_revocation"
	}
	if category == "" || category == "session_refresh" {
		return
	}
	outcome := "error"
	switch {
	case status >= 200 && status < 300:
		outcome = "success"
	case status == http.StatusTooManyRequests:
		outcome = "rate_limited"
	case category == "otp_verification" && status == http.StatusUnauthorized:
		outcome = "invalid"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		outcome = "denied"
	case status >= 400 && status < 500:
		outcome = "invalid"
	}
	if category == "otp_issuance" && status == http.StatusBadGateway {
		outcome = "delivery_failed"
	}
	m.RecordSecurityEvent(category, outcome)
}
