package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace/b2bintegration"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/observability"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot/openaicompat"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

func startOrderContactRelayRetentionCleanup(ctx context.Context, store *marketplace.Store) {
	if store == nil || store.DB == nil {
		return
	}
	repository := &marketplace.OrderContactRelayRepository{Store: store}
	cleanup := func() {
		deleted, err := repository.DeleteExpiredContactRelayData(ctx, time.Now().UTC())
		if err != nil {
			log.Printf("order contact relay retention cleanup failed: %v", err)
			return
		}
		if deleted > 0 {
			log.Printf("order contact relay retention cleanup deleted %d expired records", deleted)
		}
	}
	go func() {
		cleanup()
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanup()
			}
		}
	}()
}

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

func explicitBoolEnv(name string) (bool, bool) {
	raw, ok := os.LookupEnv(name)
	if !ok {
		return false, false
	}
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	return value, err == nil
}

func explicitIntEnv(name string) (int64, bool) {
	raw, ok := os.LookupEnv(name)
	if !ok {
		return 0, false
	}
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return value, err == nil
}

// orderChatServiceFromEnv intentionally fails closed unless every contact and
// retention policy input is explicit. No channel or retention duration is
// inferred from environment defaults.
func orderChatServiceFromEnv(pool *pgxpool.Pool) *chat.Service {
	email, emailOK := explicitBoolEnv("ORDER_CHAT_CONTACT_EMAIL_ENABLED")
	url, urlOK := explicitBoolEnv("ORDER_CHAT_CONTACT_URL_ENABLED")
	phone, phoneOK := explicitBoolEnv("ORDER_CHAT_CONTACT_PHONE_ENABLED")
	minPhoneDigits, minPhoneDigitsOK := explicitIntEnv("ORDER_CHAT_CONTACT_MIN_PHONE_DIGITS")
	retentionVersion, retentionVersionOK := os.LookupEnv("ORDER_CHAT_RETENTION_POLICY_VERSION")
	retentionSeconds, retentionSecondsOK := explicitIntEnv("ORDER_CHAT_RETENTION_SECONDS")
	sendLimit, sendLimitOK := explicitIntEnv("ORDER_CHAT_SEND_RATE_LIMIT_COUNT")
	sendWindowSeconds, sendWindowOK := explicitIntEnv("ORDER_CHAT_SEND_RATE_LIMIT_WINDOW_SECONDS")
	readLimit, readLimitOK := explicitIntEnv("ORDER_CHAT_READ_RATE_LIMIT_COUNT")
	readWindowSeconds, readWindowOK := explicitIntEnv("ORDER_CHAT_READ_RATE_LIMIT_WINDOW_SECONDS")
	retentionVersion = strings.TrimSpace(retentionVersion)
	if !emailOK || !urlOK || !phoneOK || !minPhoneDigitsOK ||
		!retentionVersionOK || retentionVersion == "" || !retentionSecondsOK || retentionSeconds <= 0 ||
		!sendLimitOK || !sendWindowOK || !readLimitOK || !readWindowOK ||
		sendLimit < 1 || sendLimit > 100000 || readLimit < 1 || readLimit > 100000 ||
		sendWindowSeconds < 1 || sendWindowSeconds > 86400 || readWindowSeconds < 1 || readWindowSeconds > 86400 {
		log.Printf("order chat disabled: explicit contact-filter, retention, and send/read rate-limit policy configuration is incomplete")
		return nil
	}
	if minPhoneDigits < 0 || minPhoneDigits > 100 {
		log.Printf("order chat disabled: ORDER_CHAT_CONTACT_MIN_PHONE_DIGITS is invalid")
		return nil
	}
	retentionDuration, err := time.ParseDuration(strconv.FormatInt(retentionSeconds, 10) + "s")
	if err != nil || retentionDuration <= 0 {
		log.Printf("order chat disabled: ORDER_CHAT_RETENTION_SECONDS is invalid")
		return nil
	}
	filter, err := chat.NewContactFilter(chat.ContactFilterPolicy{
		Email: email, URL: url, Phone: phone, MinPhoneDigits: int(minPhoneDigits),
	})
	if err != nil {
		log.Printf("order chat disabled: explicit contact-filter policy is invalid")
		return nil
	}
	store, err := chat.NewPostgresStore(pool)
	if err != nil {
		log.Printf("order chat disabled: PostgreSQL message store is unavailable")
		return nil
	}
	service, err := chat.NewService(store, marketplace.OrderChatScopeResolver{}, filter, chat.RetentionPolicy{
		Version: retentionVersion, Duration: retentionDuration,
	}, chat.RateLimitPolicy{
		Send: chat.OperationRateLimit{Limit: int(sendLimit), Window: time.Duration(sendWindowSeconds) * time.Second},
		Read: chat.OperationRateLimit{Limit: int(readLimit), Window: time.Duration(readWindowSeconds) * time.Second},
	})
	if err != nil {
		log.Printf("order chat disabled: explicit contact-filter or retention policy is invalid")
		return nil
	}
	return service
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

func professionalTrackingServiceFromEnv(store *marketplace.Store, consentService *consent.Service) (*marketplace.ProfessionalTrackingService, error) {
	policyJSON := strings.TrimSpace(os.Getenv("PROFESSIONAL_TRACKING_POLICIES_JSON"))
	var policies *marketplace.ProfessionalTrackingPolicyRegistry
	if policyJSON != "" {
		var err error
		policies, err = marketplace.ParseProfessionalTrackingPolicies([]byte(policyJSON))
		if err != nil {
			return nil, fmt.Errorf("parse PROFESSIONAL_TRACKING_POLICIES_JSON: %w", err)
		}
	}

	keysJSON := strings.TrimSpace(os.Getenv("PROFESSIONAL_TRACKING_ENCRYPTION_KEYS_JSON"))
	activeKeyRef := strings.TrimSpace(os.Getenv("PROFESSIONAL_TRACKING_ACTIVE_KEY_REF"))
	fingerprintKey := optional32ByteSecret("PROFESSIONAL_TRACKING_FINGERPRINT_KEY")
	var cipher marketplace.ProfessionalTrackingCipher
	if keysJSON != "" || activeKeyRef != "" || len(fingerprintKey) > 0 {
		if keysJSON == "" || activeKeyRef == "" || len(fingerprintKey) != 32 {
			return nil, errors.New("professional tracking encryption requires keys JSON, active key ref, and a 32-byte fingerprint key")
		}
		var encodedKeys map[string]string
		if err := json.Unmarshal([]byte(keysJSON), &encodedKeys); err != nil || len(encodedKeys) == 0 {
			return nil, errors.New("PROFESSIONAL_TRACKING_ENCRYPTION_KEYS_JSON must be a non-empty object of base64 keys")
		}
		keys := make(map[string][]byte, len(encodedKeys))
		for keyRef, encoded := range encodedKeys {
			key, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil || (len(key) != 16 && len(key) != 24 && len(key) != 32) {
				return nil, fmt.Errorf("professional tracking encryption key %q must be base64 AES key material", keyRef)
			}
			keys[keyRef] = key
		}
		var err error
		cipher, err = marketplace.NewAESGCMProfessionalTrackingCipher(activeKeyRef, keys, fingerprintKey)
		if err != nil {
			return nil, fmt.Errorf("configure professional tracking encryption: %w", err)
		}
	}
	if policies == nil || cipher == nil || store == nil || consentService == nil {
		return nil, nil
	}
	return &marketplace.ProfessionalTrackingService{
		Store: store, Policies: policies, Cipher: cipher, Consent: consentService,
	}, nil
}

func configureSupportCopilot(store *marketplace.Store, appEnv string) (*supportcopilot.Service, error) {
	policy, err := supportcopilot.ParseInferencePolicies(os.Getenv("SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON"))
	if err != nil {
		return nil, fmt.Errorf("parse SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON: %w", err)
	}
	timeout := 8 * time.Second
	if raw := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_TIMEOUT")); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 || timeout > 2*time.Minute {
			return nil, errors.New("SUPPORT_COPILOT_TIMEOUT must be a duration between 1ns and 2m")
		}
	}
	minConfidence := 0.6
	if raw := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MIN_CONFIDENCE")); raw != "" {
		minConfidence, err = strconv.ParseFloat(raw, 64)
		if err != nil || !(minConfidence > 0 && minConfidence <= 1) {
			return nil, errors.New("SUPPORT_COPILOT_MIN_CONFIDENCE must be greater than 0 and at most 1")
		}
	}
	var model supportcopilot.Model
	var redactor supportcopilot.Redactor
	redactorMode := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_REDACTOR"))
	if redactorMode != "" {
		if redactorMode != "regex-v1" {
			return nil, errors.New("SUPPORT_COPILOT_REDACTOR must be empty or regex-v1")
		}
		redactor = supportcopilot.RegexRedactor{}
	}
	endpoint := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MODEL_ENDPOINT"))
	modelName := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MODEL_NAME"))
	modelVersion := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MODEL_VERSION"))
	providerName := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MODEL_PROVIDER"))
	apiKey := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MODEL_API_KEY"))
	authRaw := strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_MODEL_AUTH_MODE"))
	if endpoint != "" {
		if modelName == "" || modelVersion == "" {
			return nil, errors.New("SUPPORT_COPILOT_MODEL_NAME and SUPPORT_COPILOT_MODEL_VERSION are required with SUPPORT_COPILOT_MODEL_ENDPOINT")
		}
		if providerName == "" {
			providerName = "openai-compatible"
		}
		if authRaw == "" {
			authRaw = string(openaicompat.AuthBearer)
		}
		authMode := openaicompat.AuthBearer
		switch openaicompat.AuthMode(authRaw) {
		case openaicompat.AuthBearer:
			authMode = openaicompat.AuthBearer
		case openaicompat.AuthNone:
			authMode = openaicompat.AuthNone
		default:
			return nil, errors.New("SUPPORT_COPILOT_MODEL_AUTH_MODE must be bearer or none")
		}
		developmentEnvironment := appEnv == "" || appEnv == "development" || appEnv == "test"
		allowInsecureLoopback := developmentEnvironment &&
			strings.EqualFold(strings.TrimSpace(os.Getenv("SUPPORT_COPILOT_ALLOW_INSECURE_LOOPBACK")), "true")
		configured, configErr := openaicompat.New(openaicompat.Config{
			Endpoint: endpoint, Provider: providerName, Model: modelName, Version: modelVersion,
			APIKey: apiKey, AuthMode: authMode, Timeout: timeout,
			AllowInsecureLoopback: allowInsecureLoopback,
		})
		if configErr != nil {
			return nil, fmt.Errorf("configure Support Copilot model: %w", configErr)
		}
		model = configured
	} else if modelName != "" || modelVersion != "" || providerName != "" || apiKey != "" || authRaw != "" {
		return nil, errors.New("Support Copilot model settings require SUPPORT_COPILOT_MODEL_ENDPOINT")
	}
	return &supportcopilot.Service{
		Repository: marketplace.SupportCopilotRepository{Store: store},
		Policy: policy,
		Redactor: redactor,
		Model: model,
		Timeout: timeout,
		MinConfidence: minConfidence,
	}, nil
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
	startOrderContactRelayRetentionCleanup(context.Background(), store)
	log.Printf("order contact relay disabled: no production provider adapter or approved purpose-specific policy is configured")
	chatService := orderChatServiceFromEnv(pool)
professionalTrackingService, err := professionalTrackingServiceFromEnv(store, consentService)
	if err != nil {
		log.Fatalf("configure professional tracking: %v", err)
	}
	if professionalTrackingService == nil {
		log.Printf("professional tracking policy or encryption keys are not configured; tracking operations fail closed")
	}
	referralService, err := marketplace.NewGrowthReferralAttributor(pool)
	if err != nil { log.Fatalf("configure referral service: %v", err) }
	appEnv := os.Getenv("APP_ENV")
	supportCopilot, supportCopilotErr := configureSupportCopilot(store, appEnv)
	if supportCopilotErr != nil {
		log.Fatalf("configure Support Copilot: %v", supportCopilotErr)
	}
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
			Store: store, Chat: chatService, Referrals: referralService, Consent: consentService, ContactRelay: nil, ProfessionalTracking: professionalTrackingService, NotificationPreferences: notifications.NewPostgresTransactionalPreferenceStore(pool), Evidence: evidence, B2BCredentials: b2bCredentials, SupportCopilot: supportCopilot, OTPPepper: requiredSecret("OTP_PEPPER"), SessionPepper: requiredSecret("SESSION_PEPPER"),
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
			Store: store, Chat: chatService, Referrals: referralService, Consent: consentService, ContactRelay: nil, NotificationPreferences: notifications.NewPostgresTransactionalPreferenceStore(pool), SupportCopilot: supportCopilot, OTPCode: code, TestMode: true,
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
