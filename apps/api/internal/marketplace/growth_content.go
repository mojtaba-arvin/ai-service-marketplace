package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

// GrowthTargetResolver is the integration seam to the owning Catalog and
// Platform public boundaries. Implementations must resolve exact market,
// locale, service and region visibility using this transaction and fail closed.
type GrowthTargetResolver interface {
	ResolveGrowthTarget(ctx context.Context, tx pgx.Tx, menuID, marketCode, locale, serviceCode, regionCode string) (GrowthTarget, error)
}

type GrowthTarget struct {
	ServiceSlug string
	RegionSlug  string
}

type GrowthContentDraftInput struct {
	MenuID        string          `json:"menu_id"`
	ServiceCode   string          `json:"service_code"`
	MarketCode    string          `json:"market_code"`
	RegionCode    string          `json:"region_code"`
	Locale        string          `json:"locale"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	BodyMarkdown  string          `json:"body_markdown"`
	StructuredData json.RawMessage `json:"structured_data"`
	Provenance    json.RawMessage `json:"provenance"`
	Reason        string          `json:"reason"`
}

type GrowthContentVersion struct {
	ID          string
	MenuID      string
	ServiceCode string
	MarketCode  string
	RegionCode  string
	Locale      string
	Version     int
	ServiceSlug string
	RegionSlug  string
	Title       string
	Description string
	BodyMarkdown string
	StructuredData json.RawMessage
	Provenance  json.RawMessage
	Status      string
	CreatedBy   string
	CreatedAt   time.Time
	ReviewedBy  *string
	ReviewedAt  *time.Time
	ReviewReason string
	PublishedBy *string
	PublishedAt *time.Time
	ScheduledFor *time.Time
	ScheduledBy *string
	UnpublishedBy *string
	UnpublishedAt *time.Time
}

var (
	ErrGrowthContentNotFound = errors.New("growth content version not found")
	ErrGrowthContentInput = errors.New("invalid growth content input")
	ErrGrowthContentTransition = errors.New("invalid growth content transition")
	ErrGrowthTargetUnavailable = errors.New("growth content target is not publicly eligible")
)

func authorizeGrowthActionTx(ctx context.Context, tx pgx.Tx, actor Actor, action Action) error {
	if actor.TenantID != platformTenantID {
		return ErrForbidden
	}
	return authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, action)
}

func validateGrowthProvenance(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > 16*1024 || !json.Valid(raw) {
		return ErrGrowthContentInput
	}
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil || p == nil {
		return ErrGrowthContentInput
	}
	origin, _ := p["origin"].(string)
	switch origin {
	case "human":
		return nil
	case "ai":
		for _, key := range []string{"provider", "model", "prompt_version", "generated_at"} {
			if value, ok := p[key].(string); !ok || strings.TrimSpace(value) == "" {
				return ErrGrowthContentInput
			}
		}
		return nil
	default:
		return ErrGrowthContentInput
	}
}

func growthContentEvent(ctx context.Context, tx pgx.Tx, id, market, actor, action, reason string, before, after any) error {
	if strings.TrimSpace(reason) == "" || len(reason) > 500 {
		return ErrGrowthContentInput
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil { return err }
	afterJSON, err := json.Marshal(after)
	if err != nil { return err }
	_, err = tx.Exec(ctx, `
		INSERT INTO growth_content_events
			(content_version_id,market_code,actor_identity_id,action,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb)
	`, id, market, actor, action, reason, beforeJSON, afterJSON)
	return err
}

func (s *Store) CreateGrowthContentDraft(ctx context.Context, actor Actor, resolver GrowthTargetResolver, in GrowthContentDraftInput) (GrowthContentVersion, error) {
	in.MenuID = strings.TrimSpace(in.MenuID)
	in.ServiceCode = strings.TrimSpace(in.ServiceCode)
	in.MarketCode = strings.TrimSpace(in.MarketCode)
	in.RegionCode = strings.TrimSpace(in.RegionCode)
	in.Locale = strings.TrimSpace(in.Locale)
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Reason = strings.TrimSpace(in.Reason)
	if resolver == nil || in.MenuID == "" || in.ServiceCode == "" || in.MarketCode == "" ||
		in.RegionCode == "" || in.Locale == "" || in.Reason == "" || len(in.Reason) > 500 ||
		len(in.StructuredData) > 16*1024 || !json.Valid(in.StructuredData) ||
		validateGrowthProvenance(in.Provenance) != nil {
		return GrowthContentVersion{}, ErrGrowthContentInput
	}
	var structured map[string]any
	if err := json.Unmarshal(in.StructuredData, &structured); err != nil || structured == nil {
		return GrowthContentVersion{}, ErrGrowthContentInput
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return GrowthContentVersion{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeGrowthActionTx(ctx, tx, actor, ActionGrowthContentAuthor); err != nil {
		return GrowthContentVersion{}, err
	}
	target, err := resolver.ResolveGrowthTarget(ctx, tx, in.MenuID, in.MarketCode, in.Locale, in.ServiceCode, in.RegionCode)
	if err != nil { return GrowthContentVersion{}, fmt.Errorf("%w: %v", ErrGrowthTargetUnavailable, err) }
	page := growthcontent.Page{
		Key: growthcontent.Key{Market:in.MarketCode,Locale:in.Locale,Service:in.ServiceCode,Region:in.RegionCode},
		Version:1, ServiceSlug:target.ServiceSlug, RegionSlug:target.RegionSlug,
		Title:in.Title, Description:in.Description, Body:in.BodyMarkdown, Status:growthcontent.StatusDraft,
	}
	if err = growthcontent.Validate(page); err != nil { return GrowthContentVersion{}, ErrGrowthContentInput }

	lockKey := strings.Join([]string{in.MenuID,in.MarketCode,in.RegionCode,in.Locale}, "|")
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockKey); err != nil {
		return GrowthContentVersion{}, err
	}
	var version int
	if err = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version_no),0)+1 FROM growth_content_versions
		WHERE menu_id=$1 AND market_code=$2 AND region_code=$3 AND locale=$4
	`, in.MenuID,in.MarketCode,in.RegionCode,in.Locale).Scan(&version); err != nil {
		return GrowthContentVersion{}, err
	}
	id, err := newID()
	if err != nil { return GrowthContentVersion{}, err }
	var result GrowthContentVersion
	err = tx.QueryRow(ctx, `
		INSERT INTO growth_content_versions
			(id,menu_id,service_code,market_code,region_code,locale,version_no,service_slug,region_slug,
			 title,description,body_markdown,structured_data,provenance,status,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14::jsonb,'draft',$15)
		RETURNING id,menu_id,service_code,market_code,region_code,locale,version_no,service_slug,region_slug,
			title,description,body_markdown,structured_data,provenance,status,created_by,created_at
	`, id,in.MenuID,in.ServiceCode,in.MarketCode,in.RegionCode,in.Locale,version,target.ServiceSlug,target.RegionSlug,
		in.Title,in.Description,in.BodyMarkdown,in.StructuredData,in.Provenance,actor.SubjectID).Scan(
		&result.ID,&result.MenuID,&result.ServiceCode,&result.MarketCode,&result.RegionCode,&result.Locale,&result.Version,
		&result.ServiceSlug,&result.RegionSlug,&result.Title,&result.Description,&result.BodyMarkdown,
		&result.StructuredData,&result.Provenance,&result.Status,&result.CreatedBy,&result.CreatedAt)
	if err != nil { return GrowthContentVersion{}, err }
	if err = growthContentEvent(ctx,tx,id,in.MarketCode,actor.SubjectID,"created",in.Reason,map[string]any{},map[string]any{"status":"draft","version":version}); err != nil {
		return GrowthContentVersion{}, err
	}
	if err = tx.Commit(ctx); err != nil { return GrowthContentVersion{}, err }
	return result,nil
}

type growthContentState struct {
	ID string
	MenuID string
	ServiceCode string
	MarketCode string
	RegionCode string
	Locale string
	Status string
	CreatedBy string
	ReviewedBy *string
	PublishedBy *string
	ScheduledFor *time.Time
}

func lockGrowthContent(ctx context.Context, tx pgx.Tx, id string) (growthContentState,error) {
	var v growthContentState
	err:=tx.QueryRow(ctx,`
		SELECT id,menu_id,service_code,market_code,region_code,locale,status,created_by,reviewed_by,published_by,scheduled_for
		FROM growth_content_versions WHERE id=$1 FOR UPDATE
	`,id).Scan(&v.ID,&v.MenuID,&v.ServiceCode,&v.MarketCode,&v.RegionCode,&v.Locale,&v.Status,&v.CreatedBy,&v.ReviewedBy,&v.PublishedBy,&v.ScheduledFor)
	if errors.Is(err,pgx.ErrNoRows) { return growthContentState{},ErrGrowthContentNotFound }
	return v,err
}

func (s *Store) SubmitGrowthContent(ctx context.Context, actor Actor, id, reason string) error {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{}); if err!=nil{return err}; defer tx.Rollback(ctx)
	if err=authorizeGrowthActionTx(ctx,tx,actor,ActionGrowthContentAuthor);err!=nil{return err}
	v,err:=lockGrowthContent(ctx,tx,id);if err!=nil{return err}
	if v.CreatedBy!=actor.SubjectID || v.Status!="draft" { return ErrGrowthContentTransition }
	if err=growthContentEvent(ctx,tx,id,v.MarketCode,actor.SubjectID,"submitted",reason,map[string]any{"status":v.Status},map[string]any{"status":"submitted"});err!=nil{return err}
	if _,err=tx.Exec(ctx,`UPDATE growth_content_versions SET status='submitted' WHERE id=$1`,id);err!=nil{return err}
	return tx.Commit(ctx)
}

func (s *Store) ReviewGrowthContent(ctx context.Context, actor Actor, id, decision, reason string) error {
	if decision!="approved" && decision!="rejected" { return ErrGrowthContentInput }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return err};defer tx.Rollback(ctx)
	if err=authorizeGrowthActionTx(ctx,tx,actor,ActionGrowthContentReview);err!=nil{return err}
	v,err:=lockGrowthContent(ctx,tx,id);if err!=nil{return err}
	if v.Status!="submitted" || v.CreatedBy==actor.SubjectID { return ErrGrowthContentTransition }
	if err=growthContentEvent(ctx,tx,id,v.MarketCode,actor.SubjectID,decision,reason,map[string]any{"status":v.Status},map[string]any{"status":decision});err!=nil{return err}
	_,err=tx.Exec(ctx,`
		UPDATE growth_content_versions SET status=$2,reviewed_by=$3,reviewed_at=now(),review_reason=$4
		WHERE id=$1
	`,id,decision,actor.SubjectID,strings.TrimSpace(reason))
	if err!=nil{return err}
	return tx.Commit(ctx)
}

func (s *Store) PublishGrowthContent(ctx context.Context, actor Actor, resolver GrowthTargetResolver, id string, scheduledFor *time.Time, reason string) error {
	if resolver==nil || strings.TrimSpace(reason)=="" { return ErrGrowthContentInput }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return err};defer tx.Rollback(ctx)
	if err=authorizeGrowthActionTx(ctx,tx,actor,ActionGrowthContentPublish);err!=nil{return err}
	v,err:=lockGrowthContent(ctx,tx,id);if err!=nil{return err}
	if v.CreatedBy==actor.SubjectID || (v.ReviewedBy!=nil && *v.ReviewedBy==actor.SubjectID) { return ErrGrowthContentTransition }
	if v.Status!="approved" && v.Status!="scheduled" { return ErrGrowthContentTransition }
	if _,err=resolver.ResolveGrowthTarget(ctx,tx,v.MenuID,v.MarketCode,v.Locale,v.ServiceCode,v.RegionCode);err!=nil {
		return fmt.Errorf("%w: %v",ErrGrowthTargetUnavailable,err)
	}
	now:=time.Now().UTC()
	if v.Status=="scheduled" {
		if v.ScheduledFor==nil || v.ScheduledFor.After(now) || scheduledFor!=nil { return ErrGrowthContentTransition }
		if err=growthContentEvent(ctx,tx,id,v.MarketCode,actor.SubjectID,"published",reason,map[string]any{"status":"scheduled"},map[string]any{"status":"published"});err!=nil{return err}
		_,err=tx.Exec(ctx,`UPDATE growth_content_versions SET status='published',published_by=$2,published_at=$3,scheduled_for=NULL WHERE id=$1`,id,actor.SubjectID,now)
	} else if scheduledFor!=nil && scheduledFor.After(now) {
		if err=growthContentEvent(ctx,tx,id,v.MarketCode,actor.SubjectID,"scheduled",reason,map[string]any{"status":"approved"},map[string]any{"status":"scheduled"});err!=nil{return err}
		_,err=tx.Exec(ctx,`UPDATE growth_content_versions SET status='scheduled',scheduled_for=$2,scheduled_by=$3 WHERE id=$1`,id,*scheduledFor,actor.SubjectID)
	} else {
		if err=growthContentEvent(ctx,tx,id,v.MarketCode,actor.SubjectID,"published",reason,map[string]any{"status":"approved"},map[string]any{"status":"published"});err!=nil{return err}
		_,err=tx.Exec(ctx,`UPDATE growth_content_versions SET status='published',published_by=$2,published_at=$3 WHERE id=$1`,id,actor.SubjectID,now)
	}
	if err!=nil{return err}
	return tx.Commit(ctx)
}

func (s *Store) UnpublishGrowthContent(ctx context.Context, actor Actor, id, reason string) error {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return err};defer tx.Rollback(ctx)
	if err=authorizeGrowthActionTx(ctx,tx,actor,ActionGrowthContentPublish);err!=nil{return err}
	v,err:=lockGrowthContent(ctx,tx,id);if err!=nil{return err}
	if v.Status!="published" || v.CreatedBy==actor.SubjectID || (v.ReviewedBy!=nil && *v.ReviewedBy==actor.SubjectID) { return ErrGrowthContentTransition }
	if err=growthContentEvent(ctx,tx,id,v.MarketCode,actor.SubjectID,"unpublished",reason,map[string]any{"status":"published"},map[string]any{"status":"unpublished"});err!=nil{return err}
	_,err=tx.Exec(ctx,`UPDATE growth_content_versions SET status='unpublished',unpublished_by=$2,unpublished_at=now() WHERE id=$1`,id,actor.SubjectID)
	if err!=nil{return err}
	return tx.Commit(ctx)
}
