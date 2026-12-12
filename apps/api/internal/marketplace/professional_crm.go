package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrProfessionalCRMForbidden = errors.New("professional CRM access denied")
	ErrProfessionalCRMInput = errors.New("invalid professional CRM request")
	ErrProfessionalCRMJobNotFound = errors.New("professional job not found")
	ErrProfessionalExportTooLarge = errors.New("professional CRM export exceeds its row or byte limit")
	ErrProfessionalExportAuditUnavailable = errors.New("professional export audit contract is unavailable")
	ErrProfessionalExportIdempotencyConflict = errors.New("professional export idempotency key reused with different content")
	ErrProfessionalIncomeTotalOverflow = errors.New("professional income total exceeds integer minor-unit range")
)

const (
	professionalCRMDefaultLimit = 50
	professionalCRMMaxLimit = 100
	professionalExportMaxRows = 500
	professionalExportMaxBytes = 1 << 20
	professionalExportMaxPeriod = 366 * 24 * time.Hour
)

type ProfessionalCRMCursor struct {
	CreatedAt time.Time
	OrderID string
}

type ProfessionalCRMJob struct {
	OrderID string `json:"order_id"`
	Status string `json:"status"`
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	CountryCode *string `json:"country_code,omitempty"`
	RegionCode *string `json:"region_code,omitempty"`
	CityCode *string `json:"city_code,omitempty"`
	AreaCode *string `json:"area_code,omitempty"`
	CustomerPhoneMasked string `json:"customer_phone_masked,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type ProfessionalCRMPage struct {
	Items []ProfessionalCRMJob `json:"items"`
	HasMore bool `json:"has_more"`
	NextCursor *ProfessionalCRMCursor `json:"next_cursor,omitempty"`
}

type ProfessionalIncomeUnavailableOrder struct {
	OrderID string `json:"order_id"`
	Currency string `json:"order_currency"`
	Status string `json:"income_attribution_status"`
	Reason string `json:"reason"`
}

type ProfessionalIncomeSource struct {
	CaseID string `json:"finance_case_id"`
	CaseType string `json:"finance_case_type"`
	TenantID string `json:"tenant_id"`
	ProfessionalIdentityID string `json:"professional_identity_id"`
	ProviderID string `json:"provider_id"`
	OrderID string `json:"order_id"`
	PaymentOperationID string `json:"payment_operation_id"`
	SourceAttributionID string `json:"source_attribution_id"`
	SourceJournalID string `json:"source_capture_journal_id"`
	PayoutJournalID string `json:"payout_journal_id"`
	SettlementMappingID string `json:"settlement_mapping_id"`
	ReversalOfCaseID string `json:"reversal_of_case_id,omitempty"`
	AmountMinor int64 `json:"amount_minor"`
	SignedAmountMinor int64 `json:"signed_amount_minor"`
	Currency string `json:"currency"`
	IsReversal bool `json:"is_reversal"`
	ReconciledAt time.Time `json:"reconciled_at"`
}

type ProfessionalIncomeExcludedSource struct {
	CaseID string `json:"finance_case_id"`
	CaseType string `json:"finance_case_type"`
	OrderID string `json:"order_id"`
	PaymentOperationID string `json:"payment_operation_id"`
	SourceAttributionID string `json:"source_attribution_id"`
	SourceJournalID string `json:"source_capture_journal_id"`
	PayoutJournalID string `json:"payout_journal_id,omitempty"`
	SettlementMappingID string `json:"settlement_mapping_id,omitempty"`
	ReversalOfCaseID string `json:"reversal_of_case_id,omitempty"`
	ReconciledAt *time.Time `json:"reconciled_at,omitempty"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	Reason string `json:"reason"`
}

type ProfessionalIncomeCurrencyTotal struct {
	Currency string `json:"currency"`
	TotalMinor int64 `json:"total_minor"`
	SourceCount int `json:"source_count"`
}

type ProfessionalIncomeReport struct {
	From time.Time `json:"from"`
	To time.Time `json:"to"`
	IncomeAttributionAvailable bool `json:"income_attribution_available"`
	IncludedSources int `json:"included_sources"`
	Sources []ProfessionalIncomeSource `json:"sources"`
	TotalsByCurrency []ProfessionalIncomeCurrencyTotal `json:"totals_by_currency"`
	ExcludedSources []ProfessionalIncomeExcludedSource `json:"excluded_sources"`
	ExcludedOrders []ProfessionalIncomeUnavailableOrder `json:"excluded_orders"`
	ExcludedCount int `json:"excluded_count"`
	Notice string `json:"notice"`
}

type ProfessionalCRMExportRequest struct {
	IdempotencyKey string
	From time.Time
	To time.Time
	Limit int
}

type ProfessionalCRMExport struct {
	ID string `json:"id"`
	Rows int `json:"rows"`
	SHA256 string `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
	CSV []byte `json:"-"`
}

// ProfessionalExportAuditRecord is the minimal, contact-free audit metadata.
// The integration-owned adapter must persist it in an append-only tenant-scoped
// audit store and enforce same-key/same-hash replay inside the supplied transaction.
type ProfessionalExportAuditRecord struct {
	ExportID string
	TenantID string
	ActorIdentityID string
	RequestSHA256 string
	ContentSHA256 string
	Rows int
	Format string
	PeriodStart time.Time
	PeriodEnd time.Time
}

type ProfessionalExportAuditor interface {
	RecordOrReplay(ctx context.Context, tx pgx.Tx, record ProfessionalExportAuditRecord) (time.Time, error)
}

type professionalExportRequestHash struct {
	From time.Time `json:"from"`
	To time.Time `json:"to"`
	Limit int `json:"limit"`
	Format string `json:"format"`
}

func authorizeProfessionalCRM(actor Actor) error {
	if actor.Role != RoleProfessional || strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" {
		return ErrProfessionalCRMForbidden
	}
	if err := Authorize(actor, Resource{TenantID: actor.TenantID, AssignedProfessionalID: actor.SubjectID}, ActionOrderRead); err != nil {
		return ErrProfessionalCRMForbidden
	}
	return nil
}

func validateProfessionalCRMCursor(cursor *ProfessionalCRMCursor) error {
	if cursor == nil {
		return nil
	}
	if cursor.CreatedAt.IsZero() || strings.TrimSpace(cursor.OrderID) == "" || len(cursor.OrderID) > 200 {
		return ErrProfessionalCRMInput
	}
	return nil
}

func professionalCRMLimit(limit int) (int, error) {
	if limit == 0 {
		return professionalCRMDefaultLimit, nil
	}
	if limit < 1 || limit > professionalCRMMaxLimit {
		return 0, ErrProfessionalCRMInput
	}
	return limit, nil
}

func maskProfessionalContact(phone string) string {
	digits := make([]rune, 0, len(phone))
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	if len(digits) == 0 {
		return ""
	}
	visible := 2
	if len(digits) < visible {
		visible = len(digits)
	}
	return strings.Repeat("•", 8) + string(digits[len(digits)-visible:])
}

func scanProfessionalCRMJob(row pgx.Row) (ProfessionalCRMJob, error) {
	var job ProfessionalCRMJob
	var phone string
	err := row.Scan(&job.OrderID, &job.Status, &job.ScheduledAt, &job.CountryCode,
		&job.RegionCode, &job.CityCode, &job.AreaCode, &phone, &job.CreatedAt)
	if err == nil {
		job.CustomerPhoneMasked = maskProfessionalContact(phone)
	}
	return job, err
}

const professionalCRMJobSelect = `
	SELECT o.id,o.status,o.scheduled_at,o.country_code,o.region_code,o.city_code,o.area_code,
		COALESCE(customer.phone_e164,''),o.created_at
	FROM orders o
	JOIN provider_profiles p
	  ON p.id=o.assigned_provider_id AND p.identity_id=$1 AND p.tenant_id=$2
	LEFT JOIN phone_identities customer ON customer.id=o.customer_id
	WHERE o.tenant_id=$2 AND o.assigned_provider_id=p.id
`

func (s *Store) ListProfessionalCRM(ctx context.Context, actor Actor, limit int, cursor *ProfessionalCRMCursor) (ProfessionalCRMPage, error) {
	if err := authorizeProfessionalCRM(actor); err != nil {
		return ProfessionalCRMPage{}, err
	}
	limit, err := professionalCRMLimit(limit)
	if err != nil || validateProfessionalCRMCursor(cursor) != nil {
		return ProfessionalCRMPage{}, ErrProfessionalCRMInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return ProfessionalCRMPage{}, err
	}
	defer tx.Rollback(ctx)

	query := professionalCRMJobSelect
	args := []any{actor.SubjectID, actor.TenantID}
	if cursor != nil {
		query += ` AND (o.created_at,o.id)<($3,$4)`
		args = append(args, cursor.CreatedAt, cursor.OrderID)
	}
	query += ` ORDER BY o.created_at DESC,o.id DESC LIMIT $` + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return ProfessionalCRMPage{}, err
	}
	items := make([]ProfessionalCRMJob, 0, limit+1)
	for rows.Next() {
		job, scanErr := scanProfessionalCRMJob(rows)
		if scanErr != nil {
			rows.Close()
			return ProfessionalCRMPage{}, scanErr
		}
		items = append(items, job)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return ProfessionalCRMPage{}, err
	}
	rows.Close()
	page := ProfessionalCRMPage{Items: items}
	if len(items) > limit {
		page.HasMore = true
		page.Items = page.Items[:limit]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = &ProfessionalCRMCursor{CreatedAt: last.CreatedAt, OrderID: last.OrderID}
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalCRMPage{}, err
	}
	return page, nil
}

func (s *Store) GetProfessionalCRMJob(ctx context.Context, actor Actor, orderID string) (ProfessionalCRMJob, error) {
	if err := authorizeProfessionalCRM(actor); err != nil {
		return ProfessionalCRMJob{}, err
	}
	orderID = strings.TrimSpace(orderID)
	if orderID == "" || len(orderID) > 200 {
		return ProfessionalCRMJob{}, ErrProfessionalCRMInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return ProfessionalCRMJob{}, err
	}
	defer tx.Rollback(ctx)
	job, err := scanProfessionalCRMJob(tx.QueryRow(ctx, professionalCRMJobSelect+` AND o.id=$3`, actor.SubjectID, actor.TenantID, orderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalCRMJob{}, ErrProfessionalCRMJobNotFound
	}
	if err != nil {
		return ProfessionalCRMJob{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalCRMJob{}, err
	}
	return job, nil
}

func validateProfessionalPeriod(from, to time.Time) error {
	if from.IsZero() || to.IsZero() || !to.After(from) || to.Sub(from) > professionalExportMaxPeriod {
		return ErrProfessionalCRMInput
	}
	return nil
}

// GetProfessionalIncomeReport uses Finance-owned reconciled payable allocations as
// the only income-bearing evidence. Capture attribution is read only to distinguish
// missing payment evidence from a gross capture that has no payable allocation.
func (s *Store) GetProfessionalIncomeReport(ctx context.Context, actor Actor, from, to time.Time, limit int) (ProfessionalIncomeReport, error) {
	if err := authorizeProfessionalCRM(actor); err != nil {
		return ProfessionalIncomeReport{}, err
	}
	if validateProfessionalPeriod(from, to) != nil || limit < 1 || limit > professionalExportMaxRows {
		return ProfessionalIncomeReport{}, ErrProfessionalCRMInput
	}

	allocations, err := s.ListFinanceProfessionalPayableAllocations(ctx, actor, from, to, limit)
	if errors.Is(err, ErrFinanceProfessionalPayableAllocationTooLarge) {
		return ProfessionalIncomeReport{}, ErrProfessionalExportTooLarge
	}
	if err != nil {
		return ProfessionalIncomeReport{}, err
	}

	report := ProfessionalIncomeReport{
		From: from.UTC(), To: to.UTC(), IncomeAttributionAvailable: true,
		Sources: make([]ProfessionalIncomeSource, 0, len(allocations)),
		TotalsByCurrency: make([]ProfessionalIncomeCurrencyTotal, 0),
		ExcludedSources: make([]ProfessionalIncomeExcludedSource, 0),
		ExcludedOrders: make([]ProfessionalIncomeUnavailableOrder, 0),
		Notice: "Income totals include only Finance-owned reconciled payout allocations. Exact full payout reversals are separate negative source records and are netted in their original currency. Refunds, chargebacks, failed, unknown, unreconciled and incomplete sources are excluded with reasons. Gross customer captures and order price snapshots are never professional income. Finance case sources use the case update/reconciliation time window; orders without a Finance case in that window are listed separately using order creation time.",
	}

	caseOrders := make(map[string]struct{}, len(allocations))
	totals := make(map[string]*ProfessionalIncomeCurrencyTotal)
	const maxInt64 = int64(1<<63 - 1)
	const minInt64 = -1 << 63
	for _, allocation := range allocations {
		if allocation.CaseID == "" || allocation.OrderID == "" {
			return ProfessionalIncomeReport{}, ErrProfessionalCRMInput
		}
		caseOrders[allocation.OrderID] = struct{}{}
		if !allocation.Included {
			if allocation.ExclusionReason == "" {
				return ProfessionalIncomeReport{}, ErrProfessionalCRMInput
			}
			report.ExcludedSources = append(report.ExcludedSources, ProfessionalIncomeExcludedSource{
				CaseID: allocation.CaseID, CaseType: allocation.CaseType, OrderID: allocation.OrderID,
				PaymentOperationID: allocation.SourcePaymentOperationID, SourceAttributionID: allocation.SourceAttributionID,
				SourceJournalID: allocation.SourceJournalID, PayoutJournalID: allocation.ReconciledJournalID,
				SettlementMappingID: allocation.SettlementMappingID, ReversalOfCaseID: allocation.ReversalOfCaseID,
				ReconciledAt: allocation.ReconciledAt,
				AmountMinor: allocation.AmountMinor, Currency: allocation.Currency, Reason: allocation.ExclusionReason,
			})
			continue
		}
		if allocation.AmountMinor <= 0 || allocation.Currency == "" || allocation.ReconciledAt == nil ||
			(allocation.CaseType != FinanceCasePayout && allocation.CaseType != FinanceCasePayoutReversal) ||
			allocation.IsReversal != (allocation.CaseType == FinanceCasePayoutReversal) ||
			(allocation.IsReversal && allocation.ReversalOfCaseID == "") ||
			allocation.TenantID != actor.TenantID || allocation.ProfessionalIdentityID != actor.SubjectID ||
			allocation.ProviderID == "" || allocation.SourcePaymentOperationID == "" ||
			allocation.SourceAttributionID == "" || allocation.SourceJournalID == "" ||
			allocation.ReconciledJournalID == "" || allocation.SettlementMappingID == "" {
			return ProfessionalIncomeReport{}, ErrProfessionalCRMInput
		}
		signedAmount := allocation.AmountMinor
		if allocation.IsReversal {
			signedAmount = -signedAmount
		}
		total := totals[allocation.Currency]
		if total == nil {
			total = &ProfessionalIncomeCurrencyTotal{Currency: allocation.Currency}
			totals[allocation.Currency] = total
		}
		if signedAmount > 0 && total.TotalMinor > maxInt64-signedAmount ||
			signedAmount < 0 && total.TotalMinor < minInt64-signedAmount {
			return ProfessionalIncomeReport{}, ErrProfessionalIncomeTotalOverflow
		}
		total.TotalMinor += signedAmount
		total.SourceCount++
		report.Sources = append(report.Sources, ProfessionalIncomeSource{
			CaseID: allocation.CaseID, CaseType: allocation.CaseType, TenantID: allocation.TenantID,
			ProfessionalIdentityID: allocation.ProfessionalIdentityID, ProviderID: allocation.ProviderID,
			OrderID: allocation.OrderID, PaymentOperationID: allocation.SourcePaymentOperationID,
			SourceAttributionID: allocation.SourceAttributionID, SourceJournalID: allocation.SourceJournalID,
			PayoutJournalID: allocation.ReconciledJournalID, SettlementMappingID: allocation.SettlementMappingID,
			ReversalOfCaseID: allocation.ReversalOfCaseID, AmountMinor: allocation.AmountMinor,
			SignedAmountMinor: signedAmount, Currency: allocation.Currency, IsReversal: allocation.IsReversal,
			ReconciledAt: allocation.ReconciledAt.UTC(),
		})
	}

	caseOrderIDs := make([]string, 0, len(caseOrders))
	for orderID := range caseOrders {
		caseOrderIDs = append(caseOrderIDs, orderID)
	}
	sort.Strings(caseOrderIDs)

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return ProfessionalIncomeReport{}, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `
		SELECT o.id,o.currency,a.id,po.id
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$1 AND p.tenant_id=$2
		LEFT JOIN payment_order_attributions a
		  ON a.tenant_id=o.tenant_id AND a.order_id=o.id
		LEFT JOIN payment_operations po
		  ON po.id=a.operation_id AND po.tenant_id=a.tenant_id AND po.order_id=a.order_id
			AND po.operation_type='capture' AND po.status='succeeded'
			AND po.amount_minor=a.amount_minor AND po.currency=a.currency AND a.currency=o.currency
		WHERE o.tenant_id=$2 AND o.created_at >= $3 AND o.created_at < $4
			AND NOT (o.id=ANY($5::text[]))
		ORDER BY o.created_at DESC,o.id DESC
		LIMIT $6
	`, actor.SubjectID, actor.TenantID, from.UTC(), to.UTC(), caseOrderIDs, limit+1)
	if err != nil {
		return ProfessionalIncomeReport{}, err
	}
	for rows.Next() {
		var item ProfessionalIncomeUnavailableOrder
		var attributionID, paymentOperationID *string
		if err = rows.Scan(&item.OrderID, &item.Currency, &attributionID, &paymentOperationID); err != nil {
			rows.Close()
			return ProfessionalIncomeReport{}, err
		}
		if len(report.ExcludedOrders) == limit {
			rows.Close()
			return ProfessionalIncomeReport{}, ErrProfessionalExportTooLarge
		}
		item.Status = "professional_income_unavailable"
		switch {
		case attributionID == nil:
			item.Reason = "missing_order_payment_attribution"
		case paymentOperationID == nil:
			item.Reason = "unverified_order_payment_capture"
		default:
			item.Reason = "verified_gross_capture_without_payable_allocation_in_report_window"
		}
		report.ExcludedOrders = append(report.ExcludedOrders, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return ProfessionalIncomeReport{}, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalIncomeReport{}, err
	}
	if len(report.Sources)+len(report.ExcludedSources)+len(report.ExcludedOrders) > limit {
		return ProfessionalIncomeReport{}, ErrProfessionalExportTooLarge
	}

	currencies := make([]string, 0, len(totals))
	for currency := range totals {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	for _, currency := range currencies {
		report.TotalsByCurrency = append(report.TotalsByCurrency, *totals[currency])
	}
	report.IncludedSources = len(report.Sources)
	report.ExcludedCount = len(report.ExcludedSources) + len(report.ExcludedOrders)
	return report, nil
}

func normalizeProfessionalExportRequest(request ProfessionalCRMExportRequest) (ProfessionalCRMExportRequest, error) {
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if request.IdempotencyKey == "" || len(request.IdempotencyKey) > 200 ||
		validateProfessionalPeriod(request.From, request.To) != nil {
		return ProfessionalCRMExportRequest{}, ErrProfessionalCRMInput
	}
	if request.Limit == 0 {
		request.Limit = professionalExportMaxRows
	}
	if request.Limit < 1 || request.Limit > professionalExportMaxRows {
		return ProfessionalCRMExportRequest{}, ErrProfessionalCRMInput
	}
	request.From = request.From.UTC().Truncate(time.Microsecond)
	request.To = request.To.UTC().Truncate(time.Microsecond)
	return request, nil
}

func professionalExportID(actor Actor, key string) string {
	sum := sha256.Sum256([]byte(actor.TenantID + "\x00" + actor.SubjectID + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

func professionalExportHash(request ProfessionalCRMExportRequest) string {
	payload, _ := json.Marshal(professionalExportRequestHash{
		From: request.From, To: request.To, Limit: request.Limit, Format: "csv",
	})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func safeProfessionalCSVCell(value string) string {
	first := strings.TrimLeft(value, " \t\r\n\v\f")
	if first != "" && strings.ContainsRune("=+-@", rune(first[0])) {
		return "'" + value
	}
	return value
}

func professionalCSV(jobs []ProfessionalCRMJob) ([]byte, error) {
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	if err := writer.Write([]string{"order_id", "created_at", "status", "scheduled_at", "country_code", "region_code", "city_code", "area_code"}); err != nil {
		return nil, err
	}
	for _, job := range jobs {
		scheduled := ""
		if job.ScheduledAt != nil {
			scheduled = job.ScheduledAt.UTC().Format(time.RFC3339Nano)
		}
		values := []string{job.OrderID, job.CreatedAt.UTC().Format(time.RFC3339Nano), job.Status,
			scheduled, valueOrEmpty(job.CountryCode), valueOrEmpty(job.RegionCode),
			valueOrEmpty(job.CityCode), valueOrEmpty(job.AreaCode)}
		for i := range values {
			values[i] = safeProfessionalCSVCell(values[i])
		}
		if err := writer.Write(values); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	if buffer.Len() > professionalExportMaxBytes {
		return nil, ErrProfessionalExportTooLarge
	}
	return buffer.Bytes(), nil
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ExportProfessionalCRM returns a bounded, contact-redacted CSV only when an
// integration-owned append-only auditor is supplied. Audit persistence and
// same-key/same-content replay occur inside the same database transaction.
func (s *Store) ExportProfessionalCRM(ctx context.Context, actor Actor, input ProfessionalCRMExportRequest, auditor ProfessionalExportAuditor) (ProfessionalCRMExport, error) {
	if err := authorizeProfessionalCRM(actor); err != nil {
		return ProfessionalCRMExport{}, err
	}
	request, err := normalizeProfessionalExportRequest(input)
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	if auditor == nil {
		return ProfessionalCRMExport{}, ErrProfessionalExportAuditUnavailable
	}
	exportID := professionalExportID(actor, request.IdempotencyKey)
	requestHash := professionalExportHash(request)

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, exportID); err != nil {
		return ProfessionalCRMExport{}, err
	}

	rows, err := tx.Query(ctx, `
		SELECT o.id,o.status,o.scheduled_at,o.country_code,o.region_code,o.city_code,o.area_code,
			''::text,o.created_at
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$1 AND p.tenant_id=$2
		WHERE o.tenant_id=$2 AND o.created_at >= $3 AND o.created_at < $4
		ORDER BY o.created_at DESC,o.id DESC
		LIMIT $5
	`, actor.SubjectID, actor.TenantID, request.From, request.To, request.Limit+1)
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	jobs := make([]ProfessionalCRMJob, 0, request.Limit)
	for rows.Next() {
		job, scanErr := scanProfessionalCRMJob(rows)
		if scanErr != nil {
			rows.Close()
			return ProfessionalCRMExport{}, scanErr
		}
		if len(jobs) == request.Limit {
			rows.Close()
			return ProfessionalCRMExport{}, ErrProfessionalExportTooLarge
		}
		jobs = append(jobs, job)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return ProfessionalCRMExport{}, err
	}
	rows.Close()
	csvBytes, err := professionalCSV(jobs)
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	contentSum := sha256.Sum256(csvBytes)
	contentHash := hex.EncodeToString(contentSum[:])

	record := ProfessionalExportAuditRecord{
		ExportID: exportID, TenantID: actor.TenantID, ActorIdentityID: actor.SubjectID,
		RequestSHA256: requestHash, ContentSHA256: contentHash, Rows: len(jobs),
		Format: "csv", PeriodStart: request.From, PeriodEnd: request.To,
	}
	createdAt, err := auditor.RecordOrReplay(ctx, tx, record)
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	if createdAt.IsZero() {
		return ProfessionalCRMExport{}, ErrProfessionalCRMInput
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalCRMExport{}, err
	}
	return ProfessionalCRMExport{ID: exportID, Rows: len(jobs), SHA256: contentHash, CreatedAt: createdAt, CSV: csvBytes}, nil
}
