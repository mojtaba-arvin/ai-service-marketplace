package marketplace

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// postgresProfessionalExportAuditor persists only metadata and SHA-256 digests.
// It deliberately uses the transaction supplied by ExportProfessionalCRM.
type postgresProfessionalExportAuditor struct {
	store *Store
}

func (s *Store) ProfessionalExportAuditor() ProfessionalExportAuditor {
	return postgresProfessionalExportAuditor{store:s}
}

func validProfessionalExportDigest(value string) bool {
	if len(value)!=64 { return false }
	decoded,err:=hex.DecodeString(value)
	return err==nil && len(decoded)==32
}

func (a postgresProfessionalExportAuditor) RecordOrReplay(ctx context.Context,tx pgx.Tx,record ProfessionalExportAuditRecord)(time.Time,error){
	if a.store==nil || a.store.DB==nil || tx==nil {
		return time.Time{},ErrProfessionalExportAuditUnavailable
	}
	if !validProfessionalExportDigest(record.ExportID) ||
		!validProfessionalExportDigest(record.RequestSHA256) ||
		!validProfessionalExportDigest(record.ContentSHA256) ||
		record.TenantID=="" || record.ActorIdentityID=="" ||
		record.Rows<0 || record.Rows>professionalExportMaxRows ||
		record.Format!="csv" || record.PeriodStart.IsZero() ||
		record.PeriodEnd.IsZero() || !record.PeriodEnd.After(record.PeriodStart) ||
		record.PeriodEnd.Sub(record.PeriodStart)>professionalExportMaxPeriod {
		return time.Time{},ErrProfessionalCRMInput
	}

	var createdAt time.Time
	err:=tx.QueryRow(ctx,`
		INSERT INTO professional_export_audits
			(export_id,tenant_id,actor_identity_id,request_sha256,content_sha256,
			 row_count,format,period_start,period_end)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT(export_id) DO NOTHING
		RETURNING created_at
	`,record.ExportID,record.TenantID,record.ActorIdentityID,record.RequestSHA256,
		record.ContentSHA256,record.Rows,record.Format,record.PeriodStart.UTC(),record.PeriodEnd.UTC()).Scan(&createdAt)
	if err==nil { return createdAt,nil }
	if !errors.Is(err,pgx.ErrNoRows) { return time.Time{},err }

	var existing ProfessionalExportAuditRecord
	err=tx.QueryRow(ctx,`
		SELECT export_id,tenant_id,actor_identity_id,request_sha256,content_sha256,
			row_count,format,period_start,period_end,created_at
		FROM professional_export_audits
		WHERE export_id=$1
		FOR UPDATE
	`,record.ExportID).Scan(
		&existing.ExportID,&existing.TenantID,&existing.ActorIdentityID,
		&existing.RequestSHA256,&existing.ContentSHA256,&existing.Rows,
		&existing.Format,&existing.PeriodStart,&existing.PeriodEnd,&createdAt)
	if err!=nil { return time.Time{},err }
	if existing.TenantID!=record.TenantID ||
		existing.ActorIdentityID!=record.ActorIdentityID ||
		existing.RequestSHA256!=record.RequestSHA256 ||
		existing.ContentSHA256!=record.ContentSHA256 ||
		existing.Rows!=record.Rows || existing.Format!=record.Format ||
		!existing.PeriodStart.Equal(record.PeriodStart) ||
		!existing.PeriodEnd.Equal(record.PeriodEnd) {
		return time.Time{},ErrProfessionalExportIdempotencyConflict
	}
	return createdAt,nil
}

var _ ProfessionalExportAuditor = postgresProfessionalExportAuditor{}
