package b2bintegration

import (
	"context"
	"errors"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var ErrEndpointResolution = errors.New("B2B webhook endpoint DNS resolution failed")

type webhookDNSResolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type PublicHTTPSPolicy struct {
	Resolver webhookDNSResolver
}

func (p PublicHTTPSPolicy) Validate(ctx context.Context, endpoint url.URL) error {
	if endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil ||
		endpoint.Fragment != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Opaque != "" {
		return ErrDeliveryInvalid
	}
	if port := endpoint.Port(); port != "" && port != "443" {
		return ErrDeliveryInvalid
	}
	host := strings.TrimSuffix(strings.ToLower(endpoint.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return ErrDeliveryInvalid
	}
	resolver := p.Resolver
	if resolver == nil { resolver = net.DefaultResolver }
	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		if ctx.Err() != nil { return ctx.Err() }
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound { return ErrDeliveryInvalid }
		return errors.Join(ErrEndpointResolution, err)
	}
	if len(ips) == 0 { return ErrDeliveryInvalid }
	for _, candidate := range ips {
		if !publicWebhookIP(candidate.IP) { return ErrDeliveryInvalid }
	}
	return nil
}

func publicWebhookIP(raw net.IP) bool {
	address, err := netip.ParseAddr(raw.String())
	if err != nil { return false }
	address = address.Unmap()
	if !address.IsValid() || !address.IsGlobalUnicast() || address.IsPrivate() ||
		address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() ||
		address.IsMulticast() || address.IsUnspecified() {
		return false
	}
	blocked := []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2001:10::/28"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("2001::/23"),
	}
	for _, prefix := range blocked {
		if prefix.Contains(address) { return false }
	}
	return true
}

// NewSafeWebhookHTTPClient pins each connection to a freshly-resolved public
// address. The endpoint policy and dialer both reject private/reserved targets,
// preventing DNS rebinding between validation and the actual TCP connection.
func NewSafeWebhookHTTPClient() *http.Client {
	resolver := net.DefaultResolver
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil { return nil, ErrDeliveryInvalid }
			ips, err := resolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 { return nil, ErrDeliveryInvalid }
			for _, candidate := range ips {
				if !publicWebhookIP(candidate.IP) { return nil, ErrDeliveryInvalid }
			}
			var lastErr error
			for _, candidate := range ips {
				connection, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
				if dialErr == nil { return connection, nil }
				lastErr = dialErr
			}
			if lastErr != nil { return nil, lastErr }
			return nil, ErrDeliveryInvalid
		},
		TLSHandshakeTimeout: 5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		IdleConnTimeout: 60 * time.Second,
		MaxIdleConnsPerHost: 2,
	}
	return &http.Client{
		Transport: transport,
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type CanonicalPayloadValidator struct {
	AllowedEventTypes map[string]struct{}
}

func (v CanonicalPayloadValidator) Validate(ctx context.Context, eventType, schemaVersion string, payload []byte) error {
	if err := ctx.Err(); err != nil { return err }
	if len(payload) == 0 || len(payload) > maxDeliveryPayload || len(v.AllowedEventTypes) == 0 {
		return ErrDeliveryInvalid
	}
	if _, ok := v.AllowedEventTypes[eventType]; !ok { return ErrDeliveryInvalid }
	var event outbox.DomainEvent
	if json.Unmarshal(payload, &event) != nil || outbox.ValidateDomainEvent(event) != nil ||
		event.Version != 1 || schemaVersion != strconv.Itoa(event.Version) || event.Type != eventType {
		return ErrDeliveryInvalid
	}
	return nil
}

func (v CanonicalPayloadValidator) ValidateDelivery(ctx context.Context, delivery Delivery) error {
	if err := v.Validate(ctx, delivery.EventType, delivery.SchemaVersion, delivery.Payload); err != nil {
		return err
	}
	var event outbox.DomainEvent
	if err := json.Unmarshal(delivery.Payload, &event); err != nil ||
		event.ID != delivery.EventID || event.TenantID != delivery.TenantID {
		return ErrDeliveryInvalid
	}
	return nil
}
