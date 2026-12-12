package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrQuoteIdempotencyConflict = errors.New("inspection quote idempotency key was reused with a different request")

type quoteCreateHashLine struct {
	Code             string `json:"code"`
	Description      string `json:"description"`
	Quantity         int    `json:"quantity"`
	UnitAmountMinor  int64  `json:"unit_amount_minor"`
}

type quoteCreateHashEvidence struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
}

type quoteCreateHashPayload struct {
	OrderID   string                   `json:"order_id"`
	Scope     string                   `json:"scope"`
	ExpiresAt string                   `json:"expires_at"`
	Lines     []quoteCreateHashLine    `json:"lines"`
	Evidence  []quoteCreateHashEvidence `json:"evidence"`
}

func quoteCreateRequestHash(orderID, scope string, expiresAt time.Time, lines []QuoteLineInput, evidence []QuoteEvidenceInput) ([32]byte, error) {
	payload := quoteCreateHashPayload{
		OrderID:   orderID,
		Scope:     strings.TrimSpace(scope),
		ExpiresAt: expiresAt.UTC().Format(time.RFC3339Nano),
		Lines:     make([]quoteCreateHashLine, 0, len(lines)),
		Evidence:  make([]quoteCreateHashEvidence, 0, len(evidence)),
	}
	for _, line := range lines {
		payload.Lines = append(payload.Lines, quoteCreateHashLine{
			Code: strings.TrimSpace(line.Code), Description: strings.TrimSpace(line.Description),
			Quantity: line.Quantity, UnitAmountMinor: line.UnitAmountMinor,
		})
	}
	for _, item := range evidence {
		payload.Evidence = append(payload.Evidence, quoteCreateHashEvidence{
			Kind: strings.TrimSpace(item.Kind), Reference: strings.TrimSpace(item.Reference),
		})
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

// CreateQuoteWithIdempotency creates an immutable quote once for an actor-scoped
// Idempotency-Key. A replay returns the original quote; changed payloads conflict.
func (s *Store) CreateQuoteWithIdempotency(
	ctx context.Context,
	actor Actor,
	orderID, idempotencyKey, scope string,
	expiresAt time.Time,
	lines []QuoteLineInput,
	evidence []QuoteEvidenceInput,
) (InspectionQuote, bool, error) {
	key := strings.TrimSpace(idempotencyKey)
	scope = strings.TrimSpace(scope)
	if actor.Role != RoleProfessional || actor.SubjectID == "" || actor.TenantID == "" ||
		orderID == "" || key == "" || len(key) > 200 || scope == "" || len(scope) > 4000 ||
		len(lines) == 0 || len(lines) > 50 || len(evidence) > 10 {
		return InspectionQuote{}, false, ErrInvalidQuote
	}

	normalizedLines := append([]QuoteLineInput(nil), lines...)
	normalizedEvidence := append([]QuoteEvidenceInput(nil), evidence...)
	seenCodes := make(map[string]bool, len(normalizedLines))
	var total int64
	for i := range normalizedLines {
		normalizedLines[i].Code = strings.TrimSpace(normalizedLines[i].Code)
		normalizedLines[i].Description = strings.TrimSpace(normalizedLines[i].Description)
		if !quoteLineCodePattern.MatchString(normalizedLines[i].Code) || seenCodes[normalizedLines[i].Code] ||
			normalizedLines[i].Description == "" || len(normalizedLines[i].Description) > 500 ||
			normalizedLines[i].Quantity < 1 || normalizedLines[i].Quantity > 10000 ||
			normalizedLines[i].UnitAmountMinor <= 0 ||
			normalizedLines[i].UnitAmountMinor > math.MaxInt64/int64(normalizedLines[i].Quantity) {
			return InspectionQuote{}, false, ErrInvalidQuote
		}
		seenCodes[normalizedLines[i].Code] = true
		lineTotal := normalizedLines[i].UnitAmountMinor * int64(normalizedLines[i].Quantity)
		if total > math.MaxInt64-lineTotal {
			return InspectionQuote{}, false, ErrInvalidQuote
		}
		total += lineTotal
	}
	if total <= 0 {
		return InspectionQuote{}, false, ErrInvalidQuote
	}
	for i := range normalizedEvidence {
		normalizedEvidence[i].Kind = strings.TrimSpace(normalizedEvidence[i].Kind)
		normalizedEvidence[i].Reference = strings.TrimSpace(normalizedEvidence[i].Reference)
		if (normalizedEvidence[i].Kind != "photo" && normalizedEvidence[i].Kind != "document" &&
			normalizedEvidence[i].Kind != "measurement" && normalizedEvidence[i].Kind != "other") ||
			!strings.HasPrefix(normalizedEvidence[i].Reference, "evidence://") ||
			len(normalizedEvidence[i].Reference) > 500 {
			return InspectionQuote{}, false, ErrInvalidQuote
		}
	}
	expiresAt = expiresAt.UTC()
	requestHash, err := quoteCreateRequestHash(orderID, scope, expiresAt, normalizedLines, normalizedEvidence)
	if err != nil {
		return InspectionQuote{}, false, err
	}
	keyHash := sha256.Sum256([]byte(key))
	lockMaterial := fmt.Sprintf("%d:%s|%d:%s|%s", len(actor.TenantID), actor.TenantID, len(actor.SubjectID), actor.SubjectID, hex.EncodeToString(keyHash[:]))

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InspectionQuote{}, false, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleProfessional); err != nil {
		return InspectionQuote{}, false, err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockMaterial); err != nil {
		return InspectionQuote{}, false, err
	}

	var orderTenant, currency, status string
	var priceVersionID, assignedProviderID *string
	err = tx.QueryRow(ctx, `
		SELECT tenant_id,currency,status,price_version_id,assigned_provider_id
		FROM orders WHERE id=$1 FOR UPDATE
	`, orderID).Scan(&orderTenant, &currency, &status, &priceVersionID, &assignedProviderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InspectionQuote{}, false, ErrQuoteOrderNotReady
	}
	if err != nil {
		return InspectionQuote{}, false, err
	}
	if orderTenant != actor.TenantID {
		return InspectionQuote{}, false, ErrForbidden
	}

	var providerID, providerTenant string
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id FROM provider_profiles
		WHERE identity_id=$1 AND tenant_id=$2 AND active=true AND verified_at IS NOT NULL
		FOR SHARE
	`, actor.SubjectID, actor.TenantID).Scan(&providerID, &providerTenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return InspectionQuote{}, false, ErrProviderNotEligible
	}
	if err != nil {
		return InspectionQuote{}, false, err
	}
	if providerTenant != orderTenant {
		return InspectionQuote{}, false, ErrForbidden
	}
	if assignedProviderID == nil {
		return InspectionQuote{}, false, ErrQuoteOrderNotReady
	}
	if *assignedProviderID != providerID {
		return InspectionQuote{}, false, ErrForbidden
	}
	if err = Authorize(actor, Resource{TenantID: providerTenant, OwnerID: actor.SubjectID}, ActionProfileUpdate); err != nil {
		return InspectionQuote{}, false, err
	}

	var existingHash []byte
	var existingQuoteID string
	err = tx.QueryRow(ctx, `
		SELECT request_hash,quote_id
		FROM inspection_quote_commands
		WHERE tenant_id=$1 AND actor_identity_id=$2 AND idempotency_key_hash=$3
		FOR UPDATE
	`, actor.TenantID, actor.SubjectID, keyHash[:]).Scan(&existingHash, &existingQuoteID)
	if err == nil {
		if !bytes.Equal(existingHash, requestHash[:]) {
			return InspectionQuote{}, false, ErrQuoteIdempotencyConflict
		}
		quote, loadErr := loadInspectionQuoteTx(ctx, tx, existingQuoteID)
		if loadErr != nil {
			return InspectionQuote{}, false, loadErr
		}
		if err = tx.Commit(ctx); err != nil {
			return InspectionQuote{}, false, err
		}
		return quote, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return InspectionQuote{}, false, err
	}

	now := time.Now().UTC()
	if expiresAt.Before(now.Add(time.Minute)) || expiresAt.After(now.Add(7*24*time.Hour)) {
		return InspectionQuote{}, false, ErrInvalidQuote
	}
	if (status != "accepted" && status != "in_progress") || priceVersionID == nil {
		return InspectionQuote{}, false, ErrQuoteOrderNotReady
	}
	var categoryID string
	err = tx.QueryRow(ctx, `
		SELECT m.category_id FROM service_price_versions v
		JOIN service_price_menus m ON m.id=v.menu_id WHERE v.id=$1
	`, *priceVersionID).Scan(&categoryID)
	if err != nil {
		return InspectionQuote{}, false, err
	}
	var hasVerifiedSkill bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM provider_skills
			WHERE provider_id=$1 AND category_id=$2 AND verified_at IS NOT NULL
		)
	`, providerID, categoryID).Scan(&hasVerifiedSkill)
	if err != nil {
		return InspectionQuote{}, false, err
	}
	if !hasVerifiedSkill {
		return InspectionQuote{}, false, ErrProviderNotEligible
	}

	var activeQuoteExists bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM inspection_quotes q
			WHERE q.order_id=$1 AND NOT EXISTS(
				SELECT 1 FROM quote_decisions d WHERE d.quote_id=q.id AND d.action='rejected'
			)
		)
	`, orderID).Scan(&activeQuoteExists)
	if err != nil {
		return InspectionQuote{}, false, err
	}
	if activeQuoteExists {
		return InspectionQuote{}, false, ErrQuoteStateConflict
	}

	var revision int
	if err = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(revision_no),0)+1 FROM inspection_quotes WHERE order_id=$1
	`, orderID).Scan(&revision); err != nil {
		return InspectionQuote{}, false, err
	}
	quoteID, err := newID()
	if err != nil {
		return InspectionQuote{}, false, err
	}
	var quote InspectionQuote
	err = tx.QueryRow(ctx, `
		INSERT INTO inspection_quotes(
			id,order_id,provider_id,revision_no,currency,scope,total_minor,expires_at,created_by_identity_id
		)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id,order_id,provider_id,revision_no,currency,scope,total_minor,expires_at,created_at
	`, quoteID, orderID, providerID, revision, currency, scope, total, expiresAt, actor.SubjectID).Scan(
		&quote.ID, &quote.OrderID, &quote.ProviderID, &quote.RevisionNo, &quote.Currency,
		&quote.Scope, &quote.TotalMinor, &quote.ExpiresAt, &quote.CreatedAt)
	if err != nil {
		return InspectionQuote{}, false, fmt.Errorf("create inspection quote: %w", err)
	}

	quote.Lines = make([]QuoteLine, 0, len(normalizedLines))
	for _, line := range normalizedLines {
		lineID, genErr := newID()
		if genErr != nil {
			return InspectionQuote{}, false, genErr
		}
		lineTotal := line.UnitAmountMinor * int64(line.Quantity)
		var saved QuoteLine
		err = tx.QueryRow(ctx, `
			INSERT INTO quote_line_items(id,quote_id,line_code,description,quantity,unit_amount_minor,line_total_minor)
			VALUES($1,$2,$3,$4,$5,$6,$7)
			RETURNING id,line_code,description,quantity,unit_amount_minor,line_total_minor
		`, lineID, quoteID, line.Code, line.Description, line.Quantity, line.UnitAmountMinor, lineTotal).Scan(
			&saved.ID, &saved.Code, &saved.Description, &saved.Quantity, &saved.UnitAmountMinor, &saved.LineTotalMinor)
		if err != nil {
			return InspectionQuote{}, false, err
		}
		quote.Lines = append(quote.Lines, saved)
	}

	quote.Evidence = make([]QuoteEvidence, 0, len(normalizedEvidence))
	for _, item := range normalizedEvidence {
		evidenceID, genErr := newID()
		if genErr != nil {
			return InspectionQuote{}, false, genErr
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO quote_evidence_refs(id,quote_id,evidence_kind,evidence_reference)
			VALUES($1,$2,$3,$4)
		`, evidenceID, quoteID, item.Kind, item.Reference)
		if err != nil {
			return InspectionQuote{}, false, err
		}
		quote.Evidence = append(quote.Evidence, QuoteEvidence{Kind: item.Kind, Reference: item.Reference})
	}

	commandID, err := newID()
	if err != nil {
		return InspectionQuote{}, false, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO inspection_quote_commands(
			id,tenant_id,actor_identity_id,idempotency_key_hash,request_hash,order_id,quote_id
		)
		VALUES($1,$2,$3,$4,$5,$6,$7)
	`, commandID, actor.TenantID, actor.SubjectID, keyHash[:], requestHash[:], orderID, quoteID)
	if err != nil {
		return InspectionQuote{}, false, err
	}

	if err = tx.Commit(ctx); err != nil {
		return InspectionQuote{}, false, err
	}
	return quote, true, nil
}
