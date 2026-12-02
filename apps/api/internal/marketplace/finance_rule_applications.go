package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

const financeApplicationColumns = `id,tenant_id,idempotency_key,fingerprint,actor_id,source_order_id,
	source_attribution_id,rule_id,rule_version,market_id,currency,amount_minor,effect_kind,
	journal_id,entitlement_id,input_hash,application_hash,rule_snapshot,reason,applied_at`

type financeApplicationRow interface{ Scan(...any) error }

func scanFinanceApplication(row financeApplicationRow) (financerules.ApplicationRecord, error) {
	var r financerules.ApplicationRecord
	var journalID, entitlementID *string
	var snapshot []byte
	err := row.Scan(&r.ID,&r.TenantID,&r.IdempotencyKey,&r.Fingerprint,&r.ActorID,
		&r.SourceOrderID,&r.SourceAttributionID,&r.RuleID,&r.RuleVersion,&r.MarketID,
		&r.Currency,&r.AmountMinor,&r.EffectKind,&journalID,&entitlementID,
		&r.InputHash,&r.ApplicationHash,&snapshot,&r.Reason,&r.AppliedAt)
	if errors.Is(err,pgx.ErrNoRows) { return financerules.ApplicationRecord{},financerules.ErrApplicationUnavailable }
	if err!=nil { return financerules.ApplicationRecord{},err }
	if journalID!=nil { r.JournalID=*journalID }
	if entitlementID!=nil { r.EntitlementID=*entitlementID }
	r.RuleSnapshot=append(json.RawMessage(nil),snapshot...)
	r.AppliedAt=r.AppliedAt.UTC()
	return r,nil
}

func (s *Store) Resolve(ctx context.Context, tenantID, sourceID string) (financerules.SourceAttribution,error) {
	if s==nil || s.DB==nil || strings.TrimSpace(tenantID)=="" || strings.TrimSpace(sourceID)=="" {
		return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return financerules.SourceAttribution{},err }
	defer tx.Rollback(ctx)
	source,err:=resolveFinanceRuleSourceTx(ctx,tx,tenantID,sourceID)
	if err!=nil { return financerules.SourceAttribution{},err }
	if err=tx.Commit(ctx);err!=nil { return financerules.SourceAttribution{},err }
	return source,nil
}

// resolveFinanceRuleSourceTx follows the same order -> payment operation ->
// journal lock order as order capture attribution. It never trusts a request
// amount, tenant, market, currency or journal reference.
func resolveFinanceRuleSourceTx(ctx context.Context, tx pgx.Tx, tenantID, orderID string) (financerules.SourceAttribution,error) {
	var orderTenant,market,currency,status string
	var orderAmount int64
	err:=tx.QueryRow(ctx,`SELECT tenant_id,country_code,amount_minor,currency,status
		FROM orders WHERE id=$1 AND tenant_id=$2 FOR SHARE`,orderID,tenantID).
		Scan(&orderTenant,&market,&orderAmount,&currency,&status)
	if errors.Is(err,pgx.ErrNoRows) { return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable }
	if err!=nil { return financerules.SourceAttribution{},err }
	if orderTenant!=tenantID || !orderPaymentStatusEligible(status) { return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable }

	var attribution OrderPaymentAttribution
	err=tx.QueryRow(ctx,`SELECT id,tenant_id,order_id,operation_id,journal_id,market_code,
		amount_minor,currency,created_at FROM payment_order_attributions
		WHERE tenant_id=$1 AND order_id=$2 FOR SHARE`,tenantID,orderID).Scan(
		&attribution.ID,&attribution.TenantID,&attribution.OrderID,&attribution.OperationID,
		&attribution.JournalID,&attribution.MarketCode,&attribution.AmountMinor,
		&attribution.Currency,&attribution.CreatedAt)
	if errors.Is(err,pgx.ErrNoRows) { return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable }
	if err!=nil { return financerules.SourceAttribution{},err }
	if attribution.TenantID!=tenantID || attribution.OrderID!=orderID ||
		attribution.MarketCode!=strings.TrimSpace(market) || attribution.AmountMinor!=orderAmount ||
		attribution.Currency!=strings.TrimSpace(currency) || attribution.JournalID=="" {
		return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable
	}

	var opType,opStatus,opCurrency string
	var opAmount int64
	var opTenant,opOrder *string
	err=tx.QueryRow(ctx,`SELECT operation_type,status,amount_minor,currency,tenant_id,order_id
		FROM payment_operations WHERE id=$1 FOR SHARE`,attribution.OperationID).
		Scan(&opType,&opStatus,&opAmount,&opCurrency,&opTenant,&opOrder)
	if err!=nil { return financerules.SourceAttribution{},err }
	if opType!="capture" || opStatus!="succeeded" || opAmount!=orderAmount ||
		opCurrency!=attribution.Currency || opTenant==nil || opOrder==nil ||
		*opTenant!=tenantID || *opOrder!=orderID {
		return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable
	}
	var linkedJournal string
	err=tx.QueryRow(ctx,`SELECT journal_id FROM payment_ledger_links WHERE operation_id=$1 FOR SHARE`,
		attribution.OperationID).Scan(&linkedJournal)
	if err!=nil || linkedJournal!=attribution.JournalID {
		if err!=nil && !errors.Is(err,pgx.ErrNoRows) { return financerules.SourceAttribution{},err }
		return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable
	}
	var journalCurrency string
	err=tx.QueryRow(ctx,`SELECT currency FROM ledger_journals WHERE id=$1 FOR SHARE`,attribution.JournalID).Scan(&journalCurrency)
	if err!=nil { return financerules.SourceAttribution{},err }
	var debits,credits int64
	err=tx.QueryRow(ctx,`SELECT COALESCE(SUM(amount_minor) FILTER(WHERE side='debit'),0),
		COALESCE(SUM(amount_minor) FILTER(WHERE side='credit'),0)
		FROM ledger_entries WHERE journal_id=$1`,attribution.JournalID).Scan(&debits,&credits)
	if err!=nil { return financerules.SourceAttribution{},err }
	if journalCurrency!=attribution.Currency || debits<=0 || debits!=credits || debits!=attribution.AmountMinor {
		return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable
	}
	var marketCurrency string
	var marketEnabled bool
	err=tx.QueryRow(ctx,`SELECT currency,enabled FROM markets WHERE code=$1 FOR SHARE`,attribution.MarketCode).
		Scan(&marketCurrency,&marketEnabled)
	if err!=nil || marketCurrency!=attribution.Currency || !marketEnabled {
		if err!=nil && !errors.Is(err,pgx.ErrNoRows) { return financerules.SourceAttribution{},err }
		return financerules.SourceAttribution{},financerules.ErrApplicationUnavailable
	}
	return financerules.SourceAttribution{
		TenantID:tenantID,AttributionID:attribution.ID,Verified:true,
		Input:financerules.Input{MarketID:attribution.MarketCode,Currency:attribution.Currency,
			At:attribution.CreatedAt.UTC(),BasisMinor:attribution.AmountMinor,SourceID:orderID},
	},nil
}

func financeApplicationFingerprint(tenantID,actorID,sourceID,attributionID,reason string, rule financerules.Rule, result financerules.Result) (string,error) {
	payload:=struct {
		TenantID string `json:"tenant_id"`
		ActorID string `json:"actor_id"`
		MarketID string `json:"market_id"`
		SourceID string `json:"source_id"`
		AttributionID string `json:"attribution_id"`
		RuleID string `json:"rule_id"`
		RuleVersion int `json:"rule_version"`
		InputHash string `json:"input_hash"`
		ApplicationHash string `json:"application_hash"`
		Reason string `json:"reason"`
	}{tenantID,actorID,rule.MarketID,sourceID,attributionID,rule.ID,rule.Version,result.InputHash,result.ApplicationHash,reason}
	encoded,err:=json.Marshal(payload);if err!=nil{return "",err}
	sum:=sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]),nil
}

func financeStableEffectKey(tenantID,idempotencyKey string) string {
	sum:=sha256.Sum256([]byte(tenantID+"\x00"+idempotencyKey))
	return "finance-rule-"+hex.EncodeToString(sum[:])
}

func financeApplicationReversalFingerprint(original financerules.ApplicationRecord, reversal financerules.ApplicationReversal) (string,error) {
	payload,err:=json.Marshal(struct {
		TenantID string `json:"tenant_id"`
		ActorID string `json:"actor_id"`
		ApplicationID string `json:"application_id"`
		OriginalHash string `json:"original_hash"`
		IdempotencyKey string `json:"idempotency_key"`
		Reason string `json:"reason"`
	}{reversal.TenantID,reversal.ActorID,original.ID,original.Fingerprint,reversal.IdempotencyKey,reversal.Reason})
	if err!=nil{return "",err}
	sum:=sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]),nil
}

func financeApplicationReversalID(tenantID,idempotencyKey string) string {
	sum:=sha256.Sum256([]byte(tenantID+"\x00"+idempotencyKey))
	return "finance-reversal-"+hex.EncodeToString(sum[:])
}

func (s *Store) Apply(ctx context.Context, application financerules.ApplicationRecord, effect financerules.ApplicationEffect) (financerules.ApplicationRecord,bool,error) {
	if s==nil || s.DB==nil || application.TenantID=="" || application.ActorID=="" ||
		application.IdempotencyKey=="" || application.Fingerprint=="" || application.SourceOrderID=="" ||
		application.SourceAttributionID=="" || application.RuleID=="" || application.RuleVersion<1 ||
		application.ID!="" || application.JournalID!="" ||
		application.EntitlementID!="" || application.Reason=="" || len(application.Reason)>500 {
		return financerules.ApplicationRecord{},false,financerules.ErrInvalidInput
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return financerules.ApplicationRecord{},false,err}
	defer tx.Rollback(ctx)
	if err=authorizeFinanceRuleTx(ctx,tx,application.TenantID,application.ActorID,financerules.ActionApply);err!=nil {
		return financerules.ApplicationRecord{},false,financerules.ErrApplicationDenied
	}
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,
		application.TenantID+":"+application.IdempotencyKey);err!=nil{return financerules.ApplicationRecord{},false,err}
	existing,err:=scanFinanceApplication(tx.QueryRow(ctx,`SELECT `+financeApplicationColumns+`
		FROM finance_rule_applications WHERE tenant_id=$1 AND idempotency_key=$2 FOR UPDATE`,
		application.TenantID,application.IdempotencyKey))
	if err==nil {
		if existing.Fingerprint!=application.Fingerprint { return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict }
		if err=tx.Commit(ctx);err!=nil{return financerules.ApplicationRecord{},false,err}
		return existing,true,nil
	}
	if !errors.Is(err,financerules.ErrApplicationUnavailable) { return financerules.ApplicationRecord{},false,err }

	source,err:=resolveFinanceRuleSourceTx(ctx,tx,application.TenantID,application.SourceOrderID)
	if err!=nil{return financerules.ApplicationRecord{},false,err}
	if !source.Verified || source.AttributionID!=application.SourceAttributionID { return financerules.ApplicationRecord{},false,financerules.ErrApplicationUnavailable }
	rule,err:=scanFinanceRuleRecord(tx.QueryRow(ctx,`SELECT `+financeRuleColumns+`
		FROM finance_rule_versions WHERE tenant_id=$1 AND rule_id=$2 AND version=$3 FOR SHARE`,
		application.TenantID,application.RuleID,application.RuleVersion))
	if err!=nil{return financerules.ApplicationRecord{},false,err}
	if rule.Rule.Status!=financerules.StatusActive || rule.Rule.MarketID!=source.Input.MarketID ||
		rule.Rule.Currency!=source.Input.Currency { return financerules.ApplicationRecord{},false,financerules.ErrApplicationUnavailable }
	result,err:=financerules.Calculate(rule.Rule,source.Input)
	if err!=nil || result.PreviewOnly { return financerules.ApplicationRecord{},false,financerules.ErrInvalidRule }
	fingerprint,err:=financeApplicationFingerprint(application.TenantID,application.ActorID,
		application.SourceOrderID,application.SourceAttributionID,application.Reason,rule.Rule,result)
	if err!=nil{return financerules.ApplicationRecord{},false,err}
	if fingerprint!=application.Fingerprint || result.AmountMinor!=application.AmountMinor ||
		result.InputHash!=application.InputHash || result.ApplicationHash!=application.ApplicationHash ||
		!bytes.Equal(result.RuleSnapshot,application.RuleSnapshot) {
		return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
	}
	expectedKind:=financerules.EffectNoop
	if result.AmountMinor>0 {
		if rule.Rule.ValueClass==financerules.Cash { expectedKind=financerules.EffectCash
		} else if rule.Rule.ValueClass==financerules.NonCashEntitlement { expectedKind=financerules.EffectEntitlement
		} else { return financerules.ApplicationRecord{},false,financerules.ErrInvalidRule }
	}
	if effect.Kind!=expectedKind || application.EffectKind!=expectedKind {
		return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
	}
	if effect.Cash!=nil && effect.Entitlement!=nil { return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict }
	var journalID,entitlementID string
	switch expectedKind {
	case financerules.EffectCash:
		request:=effect.Cash
		if request==nil || request.IdempotencyKey!=financeStableEffectKey(application.TenantID,application.IdempotencyKey) ||
			request.TenantID!=application.TenantID || request.MarketID!=application.MarketID ||
			request.SourceOrderID!=application.SourceOrderID || request.AttributionID!=application.SourceAttributionID ||
			request.RuleID!=application.RuleID || request.RuleVersion!=application.RuleVersion ||
			string(request.Kind)!=string(rule.Rule.Kind) || request.Currency!=application.Currency ||
			request.AmountMinor!=application.AmountMinor || !bytes.Equal(request.RuleSnapshot,application.RuleSnapshot) {
			return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
		}
		mapping,resolveErr:=ResolveFinanceLedgerAccountMappingTx(ctx,tx,application.TenantID,
			application.MarketID,application.Currency,string(rule.Rule.Kind),string(rule.Rule.ValueClass))
		if resolveErr!=nil{return financerules.ApplicationRecord{},false,financerules.ErrApplicationUnavailable}
		description:=fmt.Sprintf("Finance rule %s v%d application for order %s",application.RuleID,application.RuleVersion,application.SourceOrderID)
		journal,postErr:=postFinanceJournalTx(ctx,tx,request.IdempotencyKey,application.Currency,description,[]JournalLine{
			{AccountCode:mapping.DebitAccountCode,Side:"debit",AmountMinor:application.AmountMinor,Currency:application.Currency},
			{AccountCode:mapping.CreditAccountCode,Side:"credit",AmountMinor:application.AmountMinor,Currency:application.Currency},
		})
		if postErr!=nil{return financerules.ApplicationRecord{},false,postErr}
		journalID=journal.ID
	case financerules.EffectEntitlement:
		request:=effect.Entitlement
		if request==nil || request.IdempotencyKey!=financeStableEffectKey(application.TenantID,application.IdempotencyKey) ||
			request.TenantID!=application.TenantID || request.MarketID!=application.MarketID ||
			request.SourceOrderID!=application.SourceOrderID || request.AttributionID!=application.SourceAttributionID ||
			request.RuleID!=application.RuleID || request.RuleVersion!=application.RuleVersion ||
			string(request.Kind)!=string(rule.Rule.Kind) || request.Currency!=application.Currency ||
			request.ValueMinor!=application.AmountMinor || request.State!=financerules.EntitlementIssued ||
			!bytes.Equal(request.RuleSnapshot,application.RuleSnapshot) {
			return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
		}
		entitlementID,err=newID();if err!=nil{return financerules.ApplicationRecord{},false,err}
	case financerules.EffectNoop:
		if effect.Cash!=nil || effect.Entitlement!=nil || application.AmountMinor!=0 {
			return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
		}
	default:
		return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
	}
	// Capture the issuance timestamp immediately before the atomic application
	// and entitlement inserts. The caller's clock is never used for expiry.
	if err=tx.QueryRow(ctx,`SELECT clock_timestamp()`).Scan(&application.AppliedAt);err!=nil{return financerules.ApplicationRecord{},false,err}
	application.AppliedAt=application.AppliedAt.UTC()
	var entitlementExpiresAt *time.Time
	if expectedKind==financerules.EffectEntitlement {
		switch rule.Rule.EntitlementExpiryPolicy {
		case "",financerules.EntitlementExpiryNone:
			// Legacy versions without a policy preserve their historical no-expiry behavior.
		case financerules.EntitlementExpiryAfterDuration:
			if rule.Rule.EntitlementExpiryDurationSeconds==nil{return financerules.ApplicationRecord{},false,financerules.ErrInvalidRule}
			expiresAt:=application.AppliedAt.Add(time.Duration(*rule.Rule.EntitlementExpiryDurationSeconds)*time.Second)
			if !expiresAt.After(application.AppliedAt){return financerules.ApplicationRecord{},false,financerules.ErrInvalidRule}
			entitlementExpiresAt=&expiresAt
		default:
			return financerules.ApplicationRecord{},false,financerules.ErrInvalidRule
		}
	}
	id,err:=newID();if err!=nil{return financerules.ApplicationRecord{},false,err}
	_,err=tx.Exec(ctx,`INSERT INTO finance_rule_applications(
		id,tenant_id,idempotency_key,fingerprint,actor_id,source_order_id,source_attribution_id,
		rule_id,rule_version,market_id,currency,amount_minor,effect_kind,journal_id,entitlement_id,
		input_hash,application_hash,rule_snapshot,reason,applied_at
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''),NULLIF($15,''),
		$16,$17,$18::jsonb,$19,$20)`,
		id,application.TenantID,application.IdempotencyKey,application.Fingerprint,application.ActorID,
		application.SourceOrderID,application.SourceAttributionID,application.RuleID,application.RuleVersion,
		application.MarketID,application.Currency,application.AmountMinor,string(expectedKind),journalID,
		entitlementID,application.InputHash,application.ApplicationHash,[]byte(application.RuleSnapshot),
		application.Reason,application.AppliedAt.UTC())
	if err!=nil {
		var pgErr *pgconn.PgError
		if errors.As(err,&pgErr) && pgErr.Code=="23505" &&
			pgErr.ConstraintName=="finance_rule_applications_one_rule_version_per_order_idx" {
			return financerules.ApplicationRecord{},false,financerules.ErrApplicationConflict
		}
		return financerules.ApplicationRecord{},false,err
	}
	if expectedKind==financerules.EffectEntitlement {
		_,err=tx.Exec(ctx,`INSERT INTO finance_entitlements(
			id,tenant_id,application_id,kind,value_class,value_minor,currency,rule_id,rule_version,
			source_order_id,source_attribution_id,state,expires_at,issued_at,last_actor_id,last_reason,updated_at
		) VALUES($1,$2,$3,$4,'non_cash_entitlement',$5,$6,$7,$8,$9,$10,'issued',$11,$12,$13,$14,$12)`,
			entitlementID,application.TenantID,id,string(rule.Rule.Kind),application.AmountMinor,
			application.Currency,application.RuleID,application.RuleVersion,application.SourceOrderID,
			application.SourceAttributionID,entitlementExpiresAt,application.AppliedAt.UTC(),application.ActorID,application.Reason)
		if err!=nil{return financerules.ApplicationRecord{},false,err}
	}
	application.ID=id;application.JournalID=journalID;application.EntitlementID=entitlementID
	if err=tx.Commit(ctx);err!=nil{return financerules.ApplicationRecord{},false,err}
	return application,false,nil
}

func postFinanceJournalTx(ctx context.Context,tx pgx.Tx,key,currency,description string,lines []JournalLine)(LedgerJournal,error) {
	key=strings.TrimSpace(key);currency=strings.ToUpper(strings.TrimSpace(currency));description=strings.TrimSpace(description)
	if key=="" || len(key)>200 { return LedgerJournal{},ErrLedgerInvalidJournal }
	for i:=range lines { lines[i].Currency=currency }
	if _,_,err:=validateJournal(currency,description,lines);err!=nil{return LedgerJournal{},err}
	hash:=canonicalJournalHash(currency,description,"",lines)
	if _,found,err:=(&Store{}).existingJournalByKey(ctx,tx,key,hash);err!=nil{return LedgerJournal{},err
	}else if found{return LedgerJournal{},financerules.ErrApplicationConflict}
	checked:=map[string]bool{}
	for _,line:=range lines {
		if checked[line.AccountCode]{continue};checked[line.AccountCode]=true
		var enabled bool
		err:=tx.QueryRow(ctx,`SELECT enabled FROM ledger_accounts WHERE account_code=$1 AND currency=$2 FOR SHARE`,
			line.AccountCode,currency).Scan(&enabled)
		if errors.Is(err,pgx.ErrNoRows){return LedgerJournal{},ErrLedgerAccountNotFound}
		if err!=nil{return LedgerJournal{},err};if !enabled{return LedgerJournal{},ErrLedgerAccountDisabled}
	}
	id,err:=newID();if err!=nil{return LedgerJournal{},err}
	journal,_,err:=scanJournal(tx.QueryRow(ctx,`INSERT INTO ledger_journals(id,idempotency_key,currency,description,request_hash)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(idempotency_key) DO NOTHING
		RETURNING id,idempotency_key,currency,description,reversal_of_id,created_at,request_hash`,
		id,key,currency,description,hash))
	if errors.Is(err,pgx.ErrNoRows){return LedgerJournal{},financerules.ErrApplicationConflict}
	if err!=nil{return LedgerJournal{},err}
	for _,line:=range lines {
		if _,err=tx.Exec(ctx,`INSERT INTO ledger_entries(journal_id,account_code,side,amount_minor)
			VALUES($1,$2,$3,$4)`,journal.ID,line.AccountCode,line.Side,line.AmountMinor);err!=nil{return LedgerJournal{},err}
	}
	return journal,nil
}

func (s *Store) GetApplication(ctx context.Context,tenantID,applicationID string)(financerules.ApplicationRecord,error) {
	if s==nil || s.DB==nil || tenantID=="" || applicationID=="" { return financerules.ApplicationRecord{},financerules.ErrApplicationUnavailable }
	return scanFinanceApplication(s.DB.QueryRow(ctx,`SELECT `+financeApplicationColumns+`
		FROM finance_rule_applications WHERE tenant_id=$1 AND id=$2`,tenantID,applicationID))
}

func (s *Store) GetByIdempotencyKey(ctx context.Context,tenantID,key string)(financerules.ApplicationRecord,error) {
	if s==nil || s.DB==nil || tenantID=="" || key=="" { return financerules.ApplicationRecord{},financerules.ErrApplicationUnavailable }
	return scanFinanceApplication(s.DB.QueryRow(ctx,`SELECT `+financeApplicationColumns+`
		FROM finance_rule_applications WHERE tenant_id=$1 AND idempotency_key=$2`,tenantID,key))
}

func (s *Store) Reverse(ctx context.Context,original financerules.ApplicationRecord,reversal financerules.ApplicationReversal)(financerules.ApplicationReversal,bool,error) {
	if s==nil || s.DB==nil || original.ID=="" || reversal.ID=="" || reversal.TenantID!=original.TenantID ||
		reversal.ApplicationID!=original.ID || reversal.ActorID=="" || reversal.Fingerprint=="" ||
		reversal.IdempotencyKey=="" || strings.TrimSpace(reversal.IdempotencyKey)!=reversal.IdempotencyKey ||
		len(reversal.IdempotencyKey)>200 || strings.TrimSpace(reversal.Reason)=="" ||
		len(reversal.Reason)>500 || reversal.CreatedAt.IsZero() {
		return financerules.ApplicationReversal{},false,financerules.ErrInvalidInput
	}
	expectedID:=financeApplicationReversalID(reversal.TenantID,reversal.IdempotencyKey)
	expectedFingerprint,fpErr:=financeApplicationReversalFingerprint(original,reversal)
	if fpErr!=nil{return financerules.ApplicationReversal{},false,fpErr}
	if reversal.ID!=expectedID || reversal.Fingerprint!=expectedFingerprint {
		return financerules.ApplicationReversal{},false,financerules.ErrApplicationConflict
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return financerules.ApplicationReversal{},false,err}
	defer tx.Rollback(ctx)
	if err=authorizeFinanceRuleTx(ctx,tx,reversal.TenantID,reversal.ActorID,financerules.ActionReverseApplication);err!=nil {
		return financerules.ApplicationReversal{},false,financerules.ErrApplicationDenied
	}
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,
		reversal.TenantID+":"+reversal.IdempotencyKey);err!=nil{return financerules.ApplicationReversal{},false,err}
	existing,err:=scanFinanceReversal(tx.QueryRow(ctx,`SELECT id,tenant_id,application_id,idempotency_key,
		fingerprint,actor_id,reason,reversal_journal_id,revoked_entitlement_id,created_at
		FROM finance_rule_application_reversals WHERE tenant_id=$1 AND idempotency_key=$2 FOR UPDATE`,
		reversal.TenantID,reversal.IdempotencyKey))
	if err==nil {
		if existing.ApplicationID!=reversal.ApplicationID || existing.Fingerprint!=reversal.Fingerprint {
			return financerules.ApplicationReversal{},false,financerules.ErrApplicationConflict
		}
		if err=tx.Commit(ctx);err!=nil{return financerules.ApplicationReversal{},false,err}
		return existing,true,nil
	}
	if !errors.Is(err,financerules.ErrApplicationUnavailable){return financerules.ApplicationReversal{},false,err}
	locked,err:=scanFinanceApplication(tx.QueryRow(ctx,`SELECT `+financeApplicationColumns+`
		FROM finance_rule_applications WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,reversal.TenantID,reversal.ApplicationID))
	if err!=nil{return financerules.ApplicationReversal{},false,err}
	if locked.Fingerprint!=original.Fingerprint || locked.Fingerprint=="" || locked.EffectKind==financerules.EffectNoop {
		return financerules.ApplicationReversal{},false,financerules.ErrApplicationNotReversible
	}
	var existingID string
	err=tx.QueryRow(ctx,`SELECT id FROM finance_rule_application_reversals WHERE application_id=$1`,
		locked.ID).Scan(&existingID)
	if err==nil{return financerules.ApplicationReversal{},false,financerules.ErrApplicationNotReversible}
	if !errors.Is(err,pgx.ErrNoRows){return financerules.ApplicationReversal{},false,err}
	switch locked.EffectKind {
	case financerules.EffectCash:
		if locked.JournalID=="" { return financerules.ApplicationReversal{},false,financerules.ErrApplicationNotReversible }
		journal,reverseErr:=reverseFinanceJournalTx(ctx,tx,reversal.ID,locked.JournalID,
			"Finance rule application reversal "+locked.ID)
		if reverseErr!=nil{return financerules.ApplicationReversal{},false,reverseErr}
		reversal.ReversalJournalID=journal.ID
	case financerules.EffectEntitlement:
		if locked.EntitlementID=="" { return financerules.ApplicationReversal{},false,financerules.ErrApplicationNotReversible }
		tag,updateErr:=tx.Exec(ctx,`UPDATE finance_entitlements SET state='revoked',revoked_at=$2,
			last_actor_id=$3,last_reason=$4,updated_at=$2
			WHERE id=$1 AND tenant_id=$5 AND state='issued'`,
			locked.EntitlementID,reversal.CreatedAt.UTC(),reversal.ActorID,reversal.Reason,reversal.TenantID)
		if updateErr!=nil{return financerules.ApplicationReversal{},false,updateErr}
		if tag.RowsAffected()!=1{return financerules.ApplicationReversal{},false,financerules.ErrApplicationNotReversible}
		reversal.RevokedEntitlementID=locked.EntitlementID
	default:
		return financerules.ApplicationReversal{},false,financerules.ErrApplicationNotReversible
	}
	_,err=tx.Exec(ctx,`INSERT INTO finance_rule_application_reversals(
		id,tenant_id,application_id,idempotency_key,fingerprint,actor_id,reason,
		reversal_journal_id,revoked_entitlement_id,created_at
	) VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,''),$10)`,
		reversal.ID,reversal.TenantID,reversal.ApplicationID,reversal.IdempotencyKey,
		reversal.Fingerprint,reversal.ActorID,reversal.Reason,reversal.ReversalJournalID,
		reversal.RevokedEntitlementID,reversal.CreatedAt.UTC())
	if err!=nil{return financerules.ApplicationReversal{},false,err}
	if err=tx.Commit(ctx);err!=nil{return financerules.ApplicationReversal{},false,err}
	return reversal,false,nil
}

func scanFinanceReversal(row pgx.Row)(financerules.ApplicationReversal,error) {
	var r financerules.ApplicationReversal
	var journalID,entitlementID *string
	err:=row.Scan(&r.ID,&r.TenantID,&r.ApplicationID,&r.IdempotencyKey,&r.Fingerprint,
		&r.ActorID,&r.Reason,&journalID,&entitlementID,&r.CreatedAt)
	if errors.Is(err,pgx.ErrNoRows){return financerules.ApplicationReversal{},financerules.ErrApplicationUnavailable}
	if err!=nil{return financerules.ApplicationReversal{},err}
	if journalID!=nil{r.ReversalJournalID=*journalID};if entitlementID!=nil{r.RevokedEntitlementID=*entitlementID}
	r.CreatedAt=r.CreatedAt.UTC()
	return r,nil
}

func reverseFinanceJournalTx(ctx context.Context,tx pgx.Tx,key,originalID,description string)(LedgerJournal,error) {
	var currency string
	err:=tx.QueryRow(ctx,`SELECT currency FROM ledger_journals WHERE id=$1 FOR UPDATE`,originalID).Scan(&currency)
	if errors.Is(err,pgx.ErrNoRows){return LedgerJournal{},ErrLedgerJournalNotFound};if err!=nil{return LedgerJournal{},err}
	rows,err:=tx.Query(ctx,`SELECT account_code,side,amount_minor FROM ledger_entries WHERE journal_id=$1 ORDER BY account_code,side,amount_minor`,originalID)
	if err!=nil{return LedgerJournal{},err}
	lines:=make([]JournalLine,0)
	for rows.Next(){var line JournalLine;if err=rows.Scan(&line.AccountCode,&line.Side,&line.AmountMinor);err!=nil{rows.Close();return LedgerJournal{},err}
		line.Currency=currency;if line.Side=="debit"{line.Side="credit"}else{line.Side="debit"};lines=append(lines,line)}
	if err=rows.Err();err!=nil{rows.Close();return LedgerJournal{},err};rows.Close()
	if _,_,err=validateJournal(currency,description,lines);err!=nil{return LedgerJournal{},err}
	hash:=canonicalJournalHash(currency,description,originalID,lines)
	if existing,found,lookupErr:=(&Store{}).existingJournalByKey(ctx,tx,key,hash);lookupErr!=nil{return LedgerJournal{},lookupErr
	}else if found{if existing.ReversalOfID==nil||*existing.ReversalOfID!=originalID{return LedgerJournal{},ErrLedgerIdempotencyConflict};return existing,nil}
	var prior string
	err=tx.QueryRow(ctx,`SELECT id FROM ledger_journals WHERE reversal_of_id=$1`,originalID).Scan(&prior)
	if err==nil{return LedgerJournal{},ErrLedgerAlreadyReversed};if !errors.Is(err,pgx.ErrNoRows){return LedgerJournal{},err}
	id,err:=newID();if err!=nil{return LedgerJournal{},err}
	journal,_,err:=scanJournal(tx.QueryRow(ctx,`INSERT INTO ledger_journals(id,idempotency_key,currency,description,request_hash,reversal_of_id)
		VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(idempotency_key) DO NOTHING
		RETURNING id,idempotency_key,currency,description,reversal_of_id,created_at,request_hash`,
		id,key,currency,description,hash,originalID))
	if errors.Is(err,pgx.ErrNoRows){return LedgerJournal{},ErrLedgerIdempotencyConflict};if err!=nil{return LedgerJournal{},err}
	for _,line:=range lines{if _,err=tx.Exec(ctx,`INSERT INTO ledger_entries(journal_id,account_code,side,amount_minor)
		VALUES($1,$2,$3,$4)`,journal.ID,line.AccountCode,line.Side,line.AmountMinor);err!=nil{return LedgerJournal{},err}}
	return journal,nil
}

func scanFinanceEntitlement(row pgx.Row)(financerules.EntitlementRecord,error) {
	var r financerules.EntitlementRecord
	var expires,redeemed,expired,revoked pgtype.Timestamptz
	err:=row.Scan(&r.ID,&r.TenantID,&r.Kind,&r.ValueClass,&r.ValueMinor,&r.Currency,&r.RuleID,
		&r.RuleVersion,&r.SourceOrderID,&r.SourceAttributionID,&r.State,&expires,&r.IssuedAt,
		&redeemed,&expired,&revoked)
	if errors.Is(err,pgx.ErrNoRows){return financerules.EntitlementRecord{},financerules.ErrApplicationUnavailable}
	if err!=nil{return financerules.EntitlementRecord{},err}
	if expires.Valid{v:=expires.Time.UTC();r.ExpiresAt=&v}
	if redeemed.Valid{r.RedeemedAt=redeemed.Time.UTC()}
	if expired.Valid{r.ExpiredAt=expired.Time.UTC()}
	if revoked.Valid{r.RevokedAt=revoked.Time.UTC()}
	r.IssuedAt=r.IssuedAt.UTC()
	return r,nil
}

const financeEntitlementColumns = `id,tenant_id,kind,value_class,value_minor,currency,rule_id,rule_version,
	source_order_id,source_attribution_id,state,expires_at,issued_at,redeemed_at,expired_at,revoked_at`

func (s *Store) GetEntitlement(ctx context.Context,tenantID,id string)(financerules.EntitlementRecord,error) {
	if s==nil||s.DB==nil||tenantID==""||id==""{return financerules.EntitlementRecord{},financerules.ErrApplicationUnavailable}
	return scanFinanceEntitlement(s.DB.QueryRow(ctx,`SELECT `+financeEntitlementColumns+
		` FROM finance_entitlements WHERE tenant_id=$1 AND id=$2`,tenantID,id))
}

func (s *Store) TransitionEntitlement(ctx context.Context,t financerules.EntitlementTransition)(financerules.EntitlementRecord,error) {
	if s==nil||s.DB==nil||t.TenantID==""||t.EntitlementID==""||t.ActorID==""||t.Reason==""||
		len(t.Reason)>500||t.At.IsZero()||t.Expected!=financerules.EntitlementStateIssued {
		return financerules.EntitlementRecord{},financerules.ErrInvalidInput
	}
	action:=financerules.Action("")
	switch t.Next {
	case financerules.EntitlementStateRedeemed:action=financerules.ActionRedeemEntitlement
	case financerules.EntitlementStateExpired:action=financerules.ActionExpireEntitlement
	case financerules.EntitlementStateRevoked:action=financerules.ActionRevokeEntitlement
	default:return financerules.EntitlementRecord{},financerules.ErrLifecycleConflict
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return financerules.EntitlementRecord{},err}
	defer tx.Rollback(ctx)
	if err=authorizeFinanceRuleTx(ctx,tx,t.TenantID,t.ActorID,action);err!=nil{return financerules.EntitlementRecord{},financerules.ErrApplicationDenied}
	record,err:=scanFinanceEntitlement(tx.QueryRow(ctx,`SELECT `+financeEntitlementColumns+
		` FROM finance_entitlements WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,t.TenantID,t.EntitlementID))
	if err!=nil{return financerules.EntitlementRecord{},err}
	if record.State!=t.Expected{return financerules.EntitlementRecord{},financerules.ErrLifecycleConflict}
	switch t.Next {
	case financerules.EntitlementStateRedeemed:
		if record.ExpiresAt!=nil&&!t.At.Before(*record.ExpiresAt){return financerules.EntitlementRecord{},financerules.ErrLifecycleConflict}
	case financerules.EntitlementStateExpired:
		if record.ExpiresAt==nil||t.At.Before(*record.ExpiresAt){return financerules.EntitlementRecord{},financerules.ErrLifecycleConflict}
	}
	var redeemed,expired,revoked any
	if t.Next==financerules.EntitlementStateRedeemed{redeemed=t.At.UTC()}
	if t.Next==financerules.EntitlementStateExpired{expired=t.At.UTC()}
	if t.Next==financerules.EntitlementStateRevoked{revoked=t.At.UTC()}
	_,err=tx.Exec(ctx,`UPDATE finance_entitlements SET state=$3,redeemed_at=$4,expired_at=$5,
		revoked_at=$6,last_actor_id=$7,last_reason=$8,updated_at=$9
		WHERE tenant_id=$1 AND id=$2`,t.TenantID,t.EntitlementID,string(t.Next),redeemed,expired,revoked,
		t.ActorID,strings.TrimSpace(t.Reason),t.At.UTC())
	if err!=nil{return financerules.EntitlementRecord{},err}
	result,err:=scanFinanceEntitlement(tx.QueryRow(ctx,`SELECT `+financeEntitlementColumns+
		` FROM finance_entitlements WHERE tenant_id=$1 AND id=$2`,t.TenantID,t.EntitlementID))
	if err!=nil{return financerules.EntitlementRecord{},err}
	if err=tx.Commit(ctx);err!=nil{return financerules.EntitlementRecord{},err}
	return result,nil
}

var _ financerules.SourceResolver = (*Store)(nil)
var _ financerules.ApplicationRepository = (*Store)(nil)
var _ financerules.ApplicationLookup = (*Store)(nil)
var _ financerules.ApplicationReversalRepository = (*Store)(nil)
var _ financerules.EntitlementRepository = (*Store)(nil)
