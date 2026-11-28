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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var (
	ErrProfessionalCRMForbidden = errors.New("professional CRM access denied")
	ErrProfessionalCRMInput = errors.New("invalid professional CRM request")
	ErrProfessionalCRMJobNotFound = errors.New("professional job not found")
	ErrProfessionalExportTooLarge = errors.New("professional CRM export exceeds its row or byte limit")
	ErrProfessionalExportIdempotencyConflict = errors.New("professional export idempotency key reused with different content")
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
	Status string `json:"attribution_status"`
	Reason string `json:"reason"`
}

type ProfessionalIncomeReport struct {
	From time.Time `json:"from"`
	To time.Time `json:"to"`
	AttributionAvailable bool `json:"attribution_available"`
	IncludedSources int `json:"included_sources"`
	UnattributedOrders []ProfessionalIncomeUnavailableOrder `json:"unattributed_orders"`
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

type professionalExportAudit struct {
	ExportID string `json:"export_id"`
	RequestSHA256 string `json:"request_sha256"`
	ContentSHA256 string `json:"content_sha256"`
	Rows int `json:"rows"`
	Format string `json:"format"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd time.Time `json:"period_end"`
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

// GetProfessionalIncomeReport deliberately reports attribution gaps instead of
// estimating income. The current Finance schema has no explicit order-to-payment
// relation; payment_ledger_links only connects payment operations to journals.
// Order price snapshots are not payment or income evidence.
func (s *Store) GetProfessionalIncomeReport(ctx context.Context, actor Actor, from, to time.Time, limit int) (ProfessionalIncomeReport, error) {
	if err := authorizeProfessionalCRM(actor); err != nil {
		return ProfessionalIncomeReport{}, err
	}
	if validateProfessionalPeriod(from, to) != nil || limit < 1 || limit > professionalExportMaxRows {
		return ProfessionalIncomeReport{}, ErrProfessionalCRMInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return ProfessionalIncomeReport{}, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `
		SELECT o.id,o.currency
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$1 AND p.tenant_id=$2
		WHERE o.tenant_id=$2 AND o.created_at >= $3 AND o.created_at < $4
		ORDER BY o.created_at DESC,o.id DESC
		LIMIT $5
	`, actor.SubjectID, actor.TenantID, from.UTC(), to.UTC(), limit+1)
	if err != nil {
		return ProfessionalIncomeReport{}, err
	}
	unattributed := make([]ProfessionalIncomeUnavailableOrder, 0, limit)
	for rows.Next() {
		var item ProfessionalIncomeUnavailableOrder
		if err = rows.Scan(&item.OrderID, &item.Currency); err != nil {
			rows.Close()
			return ProfessionalIncomeReport{}, err
		}
		if len(unattributed) == limit {
			rows.Close()
			return ProfessionalIncomeReport{}, ErrProfessionalExportTooLarge
		}
		item.Status = "unavailable"
		item.Reason = "no explicit order-to-payment attribution exists"
		unattributed = append(unattributed, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return ProfessionalIncomeReport{}, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalIncomeReport{}, err
	}
	return ProfessionalIncomeReport{
		From: from.UTC(), To: to.UTC(), AttributionAvailable: false,
		IncludedSources: 0, UnattributedOrders: unattributed, ExcludedCount: len(unattributed),
		Notice: "Income totals are unavailable until Finance provides an explicit immutable order-payment attribution contract. Order prices are not treated as income; currencies are not aggregated.",
	}, nil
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
	request.From = request.From.UTC()
	request.To = request.To.UTC()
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

// ExportProfessionalCRM returns a bounded, contact-redacted CSV. Its audit event
// stores only hashes, row count and period metadata. A same-key replay succeeds
// only when both the request and immutable export bytes still match.
func (s *Store) ExportProfessionalCRM(ctx context.Context, actor Actor, input ProfessionalCRMExportRequest) (ProfessionalCRMExport, error) {
	if err := authorizeProfessionalCRM(actor); err != nil {
		return ProfessionalCRMExport{}, err
	}
	request, err := normalizeProfessionalExportRequest(input)
	if err != nil {
		return ProfessionalCRMExport{}, err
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
			COALESCE(customer.phone_e164,''),o.created_at
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$1 AND p.tenant_id=$2
		LEFT JOIN phone_identities customer ON customer.id=o.customer_id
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

	var existingPayload []byte
	var existingCreatedAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT payload,created_at FROM outbox_events
		WHERE aggregate_type='professional_export' AND aggregate_id=$1
		  AND event_type='professional.crm_export.created'
		ORDER BY id LIMIT 1
	`, exportID).Scan(&existingPayload, &existingCreatedAt)
	if err == nil {
		var event outbox.DomainEvent
		var audit professionalExportAudit
		if json.Unmarshal(existingPayload, &event) != nil || json.Unmarshal(event.Data, &audit) != nil ||
			audit.ExportID != exportID || audit.RequestSHA256 != requestHash || audit.ContentSHA256 != contentHash {
			return ProfessionalCRMExport{}, ErrProfessionalExportIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ProfessionalCRMExport{}, err
		}
		return ProfessionalCRMExport{ID: exportID, Rows: audit.Rows, SHA256: contentHash, CreatedAt: existingCreatedAt, CSV: csvBytes}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalCRMExport{}, err
	}

	audit := professionalExportAudit{
		ExportID: exportID, RequestSHA256: requestHash, ContentSHA256: contentHash,
		Rows: len(jobs), Format: "csv", PeriodStart: request.From, PeriodEnd: request.To,
	}
	data, err := json.Marshal(audit)
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	now := time.Now().UTC()
	eventID, err := newID()
	if err != nil {
		return ProfessionalCRMExport{}, err
	}
	if _, err = outbox.AppendDomainEvent(ctx, tx, outbox.DomainEvent{
		ID: eventID, Type: "professional.crm_export.created", Version: 1,
		OccurredAt: now, TenantID: actor.TenantID,
		Aggregate: outbox.EventAggregate{Type: "professional_export", ID: exportID},
		Data: data,
	}); err != nil {
		return ProfessionalCRMExport{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalCRMExport{}, err
	}
	return ProfessionalCRMExport{ID: exportID, Rows: len(jobs), SHA256: contentHash, CreatedAt: now, CSV: csvBytes}, nil
}
