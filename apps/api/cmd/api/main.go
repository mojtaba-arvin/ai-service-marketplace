package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace/b2bintegration"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/observability"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

func requiredSecret(name string) []byte {
	value := os.Getenv(name)
	if len(value) < 32 {
		log.Fatalf("%s must contain at least 32 bytes", name)
	}
	return []byte(value)
}

func optional32ByteSecret(name string) []byte {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		log.Fatalf("%s must be a base64-encoded 32-byte key", name)
	}
	return decoded
}

func optionalOfflineSyncKeyRing() *marketplace.OfflineSyncKeyRing {
	ring, err := marketplace.ParseOfflineSyncKeyRing(
		strings.TrimSpace(os.Getenv("OFFLINE_SYNC_ENCRYPTION_KEYS")),
		strings.TrimSpace(os.Getenv("OFFLINE_SYNC_ACTIVE_KEY_ID")),
		optional32ByteSecret("OFFLINE_SYNC_ENCRYPTION_KEY"),
	)
	if err != nil {
		log.Fatalf("offline sync key ring is invalid: %v", err)
	}
	return ring
}

func requiredValue(name string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}

func consentRegistryFromEnv() (*consent.Registry, error) {
	raw := strings.TrimSpace(os.Getenv("CONSENT_POLICIES_JSON"))
	var policies []consent.Policy
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &policies); err != nil {
			return nil, fmt.Errorf("decode CONSENT_POLICIES_JSON: %w", err)
		}
	}
	return consent.NewRegistry(policies, time.Now().UTC())
}

func main() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}

	consentPolicies, err := consentRegistryFromEnv()
	if err != nil {
		log.Fatalf("configure consent policy registry: %v", err)
	}
	consentService := &consent.Service{Policies: consentPolicies, Repository: consent.NewPostgresRepository(pool)}
	if strings.TrimSpace(os.Getenv("CONSENT_POLICIES_JSON")) == "" {
		log.Printf("CONSENT_POLICIES_JSON is not configured; purpose-specific consent operations fail closed")
	}
	trustRuntime, err := verification.LoadRuntime(ctx, pool, os.Getenv("TRUST_VERIFICATION_CONFIG_JSON"), map[string]verification.Adapter{
		"academy_assessment": marketplace.NewAcademyAssessmentAdapter(pool),
	})
	if err != nil {
		log.Fatalf("configure trust credential verification: %v", err)
	}
	if strings.TrimSpace(os.Getenv("TRUST_VERIFICATION_CONFIG_JSON")) == "" {
		log.Printf("TRUST_VERIFICATION_CONFIG_JSON is not configured; no service categories are classified as restricted by TRUST-008")
	} else if unavailable := trustRuntime.UnavailablePolicyCount(); unavailable > 0 {
		log.Printf("TRUST-008 has %d restricted market/locale policies unavailable; dispatch remains fail-closed for their categories", unavailable)
	}
	store := &marketplace.Store{DB: pool, TrustRuntime: trustRuntime, ConsentService: consentService}
	referralService, err := marketplace.NewGrowthReferralAttributor(pool)
	if err != nil { log.Fatalf("configure referral service: %v", err) }
	appEnv := os.Getenv("APP_ENV")
	var handler *marketplace.Handler
	if appEnv == "production" {
		delivery, deliveryErr := marketplace.NewHTTPOTPDelivery(
			os.Getenv("OTP_DELIVERY_URL"),
			os.Getenv("OTP_DELIVERY_TOKEN"),
			&http.Client{Timeout: 8 * time.Second},
		)
		if deliveryErr != nil {
			log.Fatalf("configure OTP delivery: %v", deliveryErr)
		}
		evidence, evidenceErr := marketplace.NewEvidenceServiceFromEnv()
		if evidenceErr != nil {
			log.Fatalf("configure private incident evidence: %v", evidenceErr)
		}
		tenantID := requiredValue("DEFAULT_TENANT_ID")
		marketCode := strings.ToUpper(requiredValue("DEFAULT_MARKET_CODE"))
		if len(marketCode) != 2 {
			log.Fatal("DEFAULT_MARKET_CODE must be a two-letter ISO country code")
		}
		operatorPhone := requiredValue("BOOTSTRAP_OPERATOR_PHONE")
		if _, phoneErr := marketplace.NormalizeE164Phone(operatorPhone); phoneErr != nil {
			log.Fatalf("BOOTSTRAP_OPERATOR_PHONE is invalid: %v", phoneErr)
		}
		var b2bCredentials *b2bintegration.CredentialService
		if strings.EqualFold(strings.TrimSpace(os.Getenv("B2B_CREDENTIALS_ENABLED")), "true") {
			pepper := optional32ByteSecret("B2B_CREDENTIAL_PEPPER")
			if len(pepper) != 32 {
				log.Fatal("B2B_CREDENTIAL_PEPPER must be configured when B2B_CREDENTIALS_ENABLED=true")
			}
			repository := b2bintegration.PostgresCredentialRepository{DB: pool}
			b2bCredentials = &b2bintegration.CredentialService{
				Repository: repository, Grants: repository, Tenants: repository,
				Resolver: b2bintegration.PostgresAuthorizationResolver{DB: pool},
				Gates: b2bintegration.ClosedFeatureGateResolver{}, Pepper: pepper,
			}
		}
		handler = &marketplace.Handler{
			Store: store, Referrals: referralService, Consent: consentService, NotificationPreferences: notifications.NewPostgresTransactionalPreferenceStore(pool), Evidence: evidence, B2BCredentials: b2bCredentials, OTPPepper: requiredSecret("OTP_PEPPER"), SessionPepper: requiredSecret("SESSION_PEPPER"),
			OfflineSyncEncryptionKey: optional32ByteSecret("OFFLINE_SYNC_ENCRYPTION_KEY"), OfflineSyncKeyRing: optionalOfflineSyncKeyRing(), SecurityTelemetry: observability.NewSecurityMetrics(),
			OTPDelivery: delivery, AccessTTL: 15 * time.Minute, RefreshTTL: 30 * 24 * time.Hour,
			DefaultTenantID: tenantID, DefaultMarketCode: marketCode,
			BootstrapOperatorPhone: operatorPhone, CookieSecure: true,
		}
	} else if appEnv == "" || appEnv == "development" || appEnv == "test" {
		code := os.Getenv("TEST_OTP_CODE")
		if code == "" {
			code = "000000"
		}
		tenantID := strings.TrimSpace(os.Getenv("DEFAULT_TENANT_ID"))
		if tenantID == "" {
			tenantID = "market-om"
		}
		marketCode := strings.ToUpper(strings.TrimSpace(os.Getenv("DEFAULT_MARKET_CODE")))
		if marketCode == "" {
			marketCode = "OM"
		}
		handler = &marketplace.Handler{
			Store: store, Referrals: referralService, Consent: consentService, NotificationPreferences: notifications.NewPostgresTransactionalPreferenceStore(pool), OTPCode: code, TestMode: true,
			DefaultTenantID: tenantID, DefaultMarketCode: marketCode,
			BootstrapOperatorPhone: os.Getenv("BOOTSTRAP_OPERATOR_PHONE"),
		}
	} else {
		log.Fatalf("unsupported APP_ENV %q", appEnv)
	}

	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	var securityMetrics *observability.SecurityMetrics
	if handler.SecurityTelemetry != nil {
		securityMetrics, _ = handler.SecurityTelemetry.(*observability.SecurityMetrics)
	}
	apiHandler := http.Handler(handler)
	if securityMetrics != nil {
		apiHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/metrics" {
				securityMetrics.ServeHTTP(w, r)
				return
			}
			handler.ServeHTTP(w, r)
		})
	}
	server := &http.Server{
		Addr: addr, Handler: observability.HTTPWithSecurityMetrics(apiHandler, slog.New(slog.NewJSONHandler(os.Stdout, nil)), securityMetrics), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second,
	}
	log.Printf("marketplace API listening on %s (environment=%s)", addr, appEnv)
	log.Fatal(server.ListenAndServe())
}
