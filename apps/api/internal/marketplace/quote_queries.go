package marketplace

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ListOrderQuotes returns immutable quote history visible to the owning customer
// or to the professional currently assigned to the order.
func (s *Store) ListOrderQuotes(ctx context.Context, actor Actor, orderID string) ([]InspectionQuote, error) {
	if (actor.Role != RoleCustomer && actor.Role != RoleProfessional) ||
		actor.SubjectID == "" || actor.TenantID == "" || orderID == "" {
		return nil, ErrForbidden
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if err = authorizeMembershipTx(ctx, tx, actor, actor.Role); err != nil {
		return nil, err
	}

	var customerID, tenantID string
	var assignedProviderID *string
	err = tx.QueryRow(ctx, `
		SELECT customer_id,tenant_id,assigned_provider_id
		FROM orders WHERE id=$1 FOR SHARE
	`, orderID).Scan(&customerID, &tenantID, &assignedProviderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if tenantID != actor.TenantID {
		return nil, ErrForbidden
	}

	providerID := ""
	if actor.Role == RoleCustomer {
		if customerID != actor.SubjectID {
			return nil, ErrForbidden
		}
	} else {
		if assignedProviderID == nil {
			return nil, ErrForbidden
		}
		var providerIdentity, providerTenant string
		err = tx.QueryRow(ctx, `
			SELECT identity_id,tenant_id
			FROM provider_profiles
			WHERE id=$1 AND active=true AND verified_at IS NOT NULL
			FOR SHARE
		`, *assignedProviderID).Scan(&providerIdentity, &providerTenant)
		if err != nil || providerIdentity != actor.SubjectID || providerTenant != actor.TenantID {
			return nil, ErrForbidden
		}
		providerID = *assignedProviderID
	}

	rows, err := tx.Query(ctx, `
		SELECT id
		FROM inspection_quotes
		WHERE order_id=$1 AND ($2='' OR provider_id=$2)
		ORDER BY revision_no,created_at,id
		LIMIT 50
	`, orderID, providerID)
	if err != nil {
		return nil, err
	}
	quoteIDs := make([]string, 0)
	for rows.Next() {
		var quoteID string
		if err = rows.Scan(&quoteID); err != nil {
			rows.Close()
			return nil, err
		}
		quoteIDs = append(quoteIDs, quoteID)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	quotes := make([]InspectionQuote, 0, len(quoteIDs))
	for _, quoteID := range quoteIDs {
		quote, loadErr := loadInspectionQuoteTx(ctx, tx, quoteID)
		if loadErr != nil {
			return nil, loadErr
		}
		quotes = append(quotes, quote)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return quotes, nil
}

func loadInspectionQuoteTx(ctx context.Context, tx pgx.Tx, quoteID string) (InspectionQuote, error) {
	var quote InspectionQuote
	err := tx.QueryRow(ctx, `
		SELECT id,order_id,provider_id,revision_no,currency,scope,total_minor,expires_at,created_at
		FROM inspection_quotes WHERE id=$1
	`, quoteID).Scan(&quote.ID, &quote.OrderID, &quote.ProviderID, &quote.RevisionNo,
		&quote.Currency, &quote.Scope, &quote.TotalMinor, &quote.ExpiresAt, &quote.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return InspectionQuote{}, ErrQuoteNotFound
	}
	if err != nil {
		return InspectionQuote{}, err
	}

	lineRows, err := tx.Query(ctx, `
		SELECT id,line_code,description,quantity,unit_amount_minor,line_total_minor
		FROM quote_line_items WHERE quote_id=$1
		ORDER BY created_at,id
	`, quoteID)
	if err != nil {
		return InspectionQuote{}, err
	}
	quote.Lines = make([]QuoteLine, 0)
	for lineRows.Next() {
		var line QuoteLine
		if err = lineRows.Scan(&line.ID, &line.Code, &line.Description, &line.Quantity,
			&line.UnitAmountMinor, &line.LineTotalMinor); err != nil {
			lineRows.Close()
			return InspectionQuote{}, err
		}
		quote.Lines = append(quote.Lines, line)
	}
	if err = lineRows.Err(); err != nil {
		lineRows.Close()
		return InspectionQuote{}, err
	}
	lineRows.Close()

	evidenceRows, err := tx.Query(ctx, `
		SELECT evidence_kind,evidence_reference
		FROM quote_evidence_refs WHERE quote_id=$1
		ORDER BY created_at,id
	`, quoteID)
	if err != nil {
		return InspectionQuote{}, err
	}
	quote.Evidence = make([]QuoteEvidence, 0)
	for evidenceRows.Next() {
		var evidence QuoteEvidence
		if err = evidenceRows.Scan(&evidence.Kind, &evidence.Reference); err != nil {
			evidenceRows.Close()
			return InspectionQuote{}, err
		}
		quote.Evidence = append(quote.Evidence, evidence)
	}
	if err = evidenceRows.Err(); err != nil {
		evidenceRows.Close()
		return InspectionQuote{}, err
	}
	evidenceRows.Close()

	decisionRows, err := tx.Query(ctx, `
		SELECT id,quote_id,actor_identity_id,actor_role,action,reason,created_at
		FROM quote_decisions WHERE quote_id=$1
		ORDER BY created_at,id
	`, quoteID)
	if err != nil {
		return InspectionQuote{}, err
	}
	quote.Decisions = make([]QuoteDecision, 0)
	for decisionRows.Next() {
		var decision QuoteDecision
		if err = decisionRows.Scan(&decision.ID, &decision.QuoteID, &decision.ActorIdentityID,
			&decision.ActorRole, &decision.Action, &decision.Reason, &decision.CreatedAt); err != nil {
			decisionRows.Close()
			return InspectionQuote{}, err
		}
		quote.Decisions = append(quote.Decisions, decision)
	}
	if err = decisionRows.Err(); err != nil {
		decisionRows.Close()
		return InspectionQuote{}, err
	}
	decisionRows.Close()

	return quote, nil
}
