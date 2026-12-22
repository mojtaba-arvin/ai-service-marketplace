package marketplace

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrQuoteVariationNotFound = errors.New("quote variation not found")

type QuoteVariation struct {
	ID string `json:"id"`
	QuoteID string `json:"quote_id"`
	RevisionNo int `json:"revision_no"`
	BaseAmountMinor int64 `json:"base_amount_minor"`
	AmountDeltaMinor int64 `json:"amount_delta_minor"`
	ProposedTotalMinor int64 `json:"proposed_total_minor"`
	ScopeDelta string `json:"scope_delta"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

func latestVariationAction(ctx context.Context,tx pgx.Tx,variationID string) (string,error) {
	var action string
	err:=tx.QueryRow(ctx,`SELECT action FROM quote_variation_decisions WHERE variation_id=$1`,variationID).Scan(&action)
	if errors.Is(err,pgx.ErrNoRows) { return "",nil }
	return action,err
}

func findVariationDecision(ctx context.Context, tx pgx.Tx, variationID string, actor Actor, action, reason string) (QuoteDecision, bool, error) {
	var decision QuoteDecision
	err := tx.QueryRow(ctx, `
		SELECT id,variation_id,actor_identity_id,actor_role,action,reason,created_at
		FROM quote_variation_decisions
		WHERE variation_id=$1 AND actor_identity_id=$2 AND action=$3 AND reason=$4
		LIMIT 1
	`, variationID, actor.SubjectID, action, reason).Scan(&decision.ID, &decision.VariationID,
		&decision.ActorIdentityID, &decision.ActorRole, &decision.Action, &decision.Reason, &decision.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) { return QuoteDecision{}, false, nil }
	if err != nil { return QuoteDecision{}, false, err }
	return decision, true, nil
}

func (s *Store) ProposeQuoteVariation(ctx context.Context,actor Actor,quoteID,scopeDelta string,amountDelta int64,expiresAt time.Time) (QuoteVariation,error) {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return QuoteVariation{},err }
	defer tx.Rollback(ctx)
	variation,err:=s.proposeQuoteVariationTx(ctx,tx,actor,quoteID,scopeDelta,amountDelta,expiresAt,"")
	if err!=nil { return QuoteVariation{},err }
	if err=tx.Commit(ctx); err!=nil { return QuoteVariation{},err }
	return variation,nil
}

func (s *Store) ApproveQuoteVariation(ctx context.Context,actor Actor,variationID string) (QuoteDecision,error) {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return QuoteDecision{},err }
	defer tx.Rollback(ctx)
	decision,_,err:=s.approveQuoteVariationTx(ctx,tx,actor,variationID,"")
	if err!=nil { return QuoteDecision{},err }
	if err=tx.Commit(ctx); err!=nil { return QuoteDecision{},err }
	return decision,nil
}

func (s *Store) RejectQuoteVariation(ctx context.Context,actor Actor,variationID,reason string) (QuoteDecision,error) {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return QuoteDecision{},err }
	defer tx.Rollback(ctx)
	decision,_,err:=s.rejectQuoteVariationTx(ctx,tx,actor,variationID,reason,"")
	if err!=nil { return QuoteDecision{},err }
	if err=tx.Commit(ctx); err!=nil { return QuoteDecision{},err }
	return decision,nil
}
