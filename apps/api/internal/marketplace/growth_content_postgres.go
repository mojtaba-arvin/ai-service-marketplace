package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

const growthContentVersionColumns = `id,tenant_id,market_code,locale,service_id,region_code,version,
	service_slug,region_slug,title,description,structured_data,body,status,
	author_identity_id,reviewer_identity_id,publisher_identity_id,approval_reference,
	ai_origin,ai_provider,ai_model,ai_prompt_version,ai_generated_at,ai_source_references,
	created_at,updated_at,submitted_at,approved_at,published_at,scheduled_for`

type growthContentRow interface { Scan(...any) error }

func scanGrowthContentVersion(row growthContentRow) (growthcontent.Version,error) {
	var v growthcontent.Version
	var status string
	var structuredData,sourceReferences []byte
	var reviewer,publisher pgtype.Text
	var generatedAt,submittedAt,approvedAt,publishedAt,scheduledFor pgtype.Timestamptz
	var updatedAt time.Time
	err:=row.Scan(
		&v.ID,&v.TenantID,&v.Page.Market,&v.Page.Locale,&v.Page.Service,&v.Page.Region,&v.Page.Version,
		&v.Page.ServiceSlug,&v.Page.RegionSlug,&v.Page.Title,&v.Page.Description,&structuredData,&v.Page.Body,&status,
		&v.AuthorIdentityID,&reviewer,&publisher,&v.ApprovalReference,
		&v.AIProvenance.Origin,&v.AIProvenance.Provider,&v.AIProvenance.Model,&v.AIProvenance.PromptVersion,
		&generatedAt,&sourceReferences,&v.CreatedAt,&updatedAt,&submittedAt,&approvedAt,&publishedAt,&scheduledFor,
	)
	if errors.Is(err,pgx.ErrNoRows) { return growthcontent.Version{},growthcontent.ErrNotFound }
	if err!=nil { return growthcontent.Version{},err }
	v.Page.TenantID=v.TenantID
	v.Page.Status=growthcontent.Status(status)
	v.Page.StructuredData=append(json.RawMessage(nil),structuredData...)
	if reviewer.Valid { v.ReviewerIdentityID=reviewer.String }
	if publisher.Valid { v.PublisherIdentityID=publisher.String }
	if generatedAt.Valid { v.AIProvenance.GeneratedAt=generatedAt.Time.UTC() }
	if err=json.Unmarshal(sourceReferences,&v.AIProvenance.SourceReferences);err!=nil { return growthcontent.Version{},err }
	v.CreatedAt=v.CreatedAt.UTC()
	if submittedAt.Valid { v.SubmittedAt=submittedAt.Time.UTC() }
	if approvedAt.Valid { v.ApprovedAt=approvedAt.Time.UTC() }
	if publishedAt.Valid { v.PublishedAt=publishedAt.Time.UTC();v.Page.PublishedAt=v.PublishedAt }
	if scheduledFor.Valid { v.Page.ScheduledFor=scheduledFor.Time.UTC() }
	_ = updatedAt
	return v,nil
}

type postgresGrowthContentRepository struct { store *Store }

func (s *Store) GrowthContentService() growthcontent.Service {
	return growthcontent.Service{
		Repository:postgresGrowthContentRepository{store:s},
		Grants:postgresGrowthContentGrants{store:s},
		Eligibility:postgresGrowthContentEligibility{store:s},
	}
}

func (r postgresGrowthContentRepository) CreateDraft(ctx context.Context,v growthcontent.Version) (growthcontent.Version,error) {
	if r.store==nil||r.store.DB==nil{return growthcontent.Version{},growthcontent.ErrInvalid}
	if strings.TrimSpace(v.TenantID)==""||strings.TrimSpace(v.AuthorIdentityID)==""||v.CreatedAt.IsZero(){return growthcontent.Version{},growthcontent.ErrInvalid}
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return growthcontent.Version{},err};defer tx.Rollback(ctx)
	actor:=Actor{SubjectID:v.AuthorIdentityID,TenantID:v.TenantID,Role:RoleOperator}
	if err=authorizeGrowthContentTx(ctx,tx,actor,growthcontent.ActionAuthor);err!=nil{return growthcontent.Version{},err}
	lockKey:=strings.Join([]string{v.TenantID,v.Page.Market,v.Page.Locale,v.Page.Service,v.Page.Region},`\x00`)
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,lockKey);err!=nil{return growthcontent.Version{},err}
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(version),0)+1 FROM growth_content_versions
		WHERE tenant_id=$1 AND market_code=$2 AND locale=$3 AND service_id=$4 AND region_code=$5`,
		v.TenantID,v.Page.Market,v.Page.Locale,v.Page.Service,v.Page.Region).Scan(&v.Page.Version);err!=nil{return growthcontent.Version{},err}
	id,err:=newID();if err!=nil{return growthcontent.Version{},err};v.ID=id
	v.Page.Status=growthcontent.StatusDraft
	v.Page.PublishedAt=time.Time{};v.Page.ScheduledFor=time.Time{}
	if v.AIProvenance.Origin==""{v.AIProvenance.Origin=`human`}
	sourceReferences,err:=json.Marshal(v.AIProvenance.SourceReferences);if err!=nil{return growthcontent.Version{},err}
	var generatedAt any
	if !v.AIProvenance.GeneratedAt.IsZero(){generatedAt=v.AIProvenance.GeneratedAt.UTC()}
	var structuredData any
	if len(v.Page.StructuredData)>0{structuredData=[]byte(v.Page.StructuredData)}
	_,err=tx.Exec(ctx,`
		INSERT INTO growth_content_versions
			(id,tenant_id,market_code,locale,service_id,region_code,version,service_slug,region_slug,
			 title,description,structured_data,body,status,author_identity_id,approval_reference,
			 ai_origin,ai_provider,ai_model,ai_prompt_version,ai_generated_at,ai_source_references,
			 created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13,'draft',$14,'',
			$15,$16,$17,$18,$19,$20::jsonb,$21,$21)
	`,v.ID,v.TenantID,v.Page.Market,v.Page.Locale,v.Page.Service,v.Page.Region,v.Page.Version,
		v.Page.ServiceSlug,v.Page.RegionSlug,v.Page.Title,v.Page.Description,structuredData,v.Page.Body,
		v.AuthorIdentityID,v.AIProvenance.Origin,v.AIProvenance.Provider,v.AIProvenance.Model,
		v.AIProvenance.PromptVersion,generatedAt,sourceReferences,v.CreatedAt.UTC())
	if err!=nil{return growthcontent.Version{},err}
	after,_:=json.Marshal(map[string]any{`status`:string(growthcontent.StatusDraft),`version`:v.Page.Version,
		`market`:v.Page.Market,`locale`:v.Page.Locale,`service`:v.Page.Service,`region`:v.Page.Region,
		`author_identity_id`:v.AuthorIdentityID,`ai_origin`:v.AIProvenance.Origin})
	eventID,err:=newID();if err!=nil{return growthcontent.Version{},err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO growth_content_lifecycle_events
			(id,version_id,tenant_id,event_type,from_status,to_status,actor_kind,actor_identity_id,
			 reason,approval_reference,before_state,after_state,created_at)
		VALUES($1,$2,$3,'created',NULL,'draft','operator',$4,'draft_created','', '{}'::jsonb,$5::jsonb,$6)
	`,eventID,v.ID,v.TenantID,v.AuthorIdentityID,after,v.CreatedAt.UTC());err!=nil{return growthcontent.Version{},err}
	if err=tx.Commit(ctx);err!=nil{return growthcontent.Version{},err}
	return v,nil
}

func (r postgresGrowthContentRepository) GetVersion(ctx context.Context,tenantID,id string)(growthcontent.Version,error){
	if r.store==nil||r.store.DB==nil||strings.TrimSpace(tenantID)==""||strings.TrimSpace(id)==""{return growthcontent.Version{},growthcontent.ErrInvalid}
	return scanGrowthContentVersion(r.store.DB.QueryRow(ctx,`SELECT `+growthContentVersionColumns+`
		FROM growth_content_versions WHERE tenant_id=$1 AND id=$2`,tenantID,id))
}

func (r postgresGrowthContentRepository) Transition(ctx context.Context,c growthcontent.TransitionCommand)(growthcontent.Version,error){
	if r.store==nil||r.store.DB==nil||strings.TrimSpace(c.TenantID)==""||strings.TrimSpace(c.VersionID)==""||
		strings.TrimSpace(c.ActorIdentityID)==""||strings.TrimSpace(c.Reason)==""||len(c.Reason)>500||c.At.IsZero(){
		return growthcontent.Version{},growthcontent.ErrInvalid
	}
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return growthcontent.Version{},err};defer tx.Rollback(ctx)
	current,err:=scanGrowthContentVersion(tx.QueryRow(ctx,`SELECT `+growthContentVersionColumns+`
		FROM growth_content_versions WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,c.TenantID,c.VersionID))
	if err!=nil{return growthcontent.Version{},err}
	if current.Page.Status!=c.ExpectedStatus||!growthContentTransitionAllowed(c.ExpectedStatus,c.NextStatus){return growthcontent.Version{},growthcontent.ErrConflict}
	systemScheduler:=c.ActorIdentityID==`system:growth-scheduler`&&c.RequiredGrant==""
	if systemScheduler {
		if c.ExpectedStatus!=growthcontent.StatusScheduled||
			(c.NextStatus!=growthcontent.StatusPublished&&c.NextStatus!=growthcontent.StatusCancelled)||
			c.PublisherIdentityID!=current.PublisherIdentityID{return growthcontent.Version{},growthcontent.ErrConflict}
	} else {
		if c.RequiredGrant!=growthContentRequiredGrant(c.ExpectedStatus,c.NextStatus){return growthcontent.Version{},growthcontent.ErrUnauthorized}
		actor:=Actor{SubjectID:c.ActorIdentityID,TenantID:c.TenantID,Role:RoleOperator}
		if err=authorizeGrowthContentTx(ctx,tx,actor,c.RequiredGrant);err!=nil{return growthcontent.Version{},err}
		if (c.RequiredGrant==growthcontent.ActionReview||c.RequiredGrant==growthcontent.ActionPublish)&&current.AuthorIdentityID==c.ActorIdentityID{return growthcontent.Version{},growthcontent.ErrConflict}
		if c.RequiredGrant==growthcontent.ActionAuthor&&current.AuthorIdentityID!=c.ActorIdentityID{return growthcontent.Version{},growthcontent.ErrConflict}
	}
	next:=c.NextStatus
	reason:=c.Reason
	if next==growthcontent.StatusScheduled||next==growthcontent.StatusPublished {
		eligible,checkErr:=growthContentEligibleQuery(ctx,tx,current.Page)
		if checkErr!=nil{return growthcontent.Version{},checkErr}
		if !eligible {
			if systemScheduler&&c.ExpectedStatus==growthcontent.StatusScheduled&&next==growthcontent.StatusPublished {
				next=growthcontent.StatusCancelled
				reason=`scheduled_publication_cancelled_ineligible`
			} else { return growthcontent.Version{},growthcontent.ErrIneligible }
		}
	}
	reviewerID:=current.ReviewerIdentityID
	publisherID:=current.PublisherIdentityID
	approvalReference:=current.ApprovalReference
	if next==growthcontent.StatusApproved||next==growthcontent.StatusRejected {
		reviewerID=c.ReviewerIdentityID
		if reviewerID==""{reviewerID=c.ActorIdentityID}
		approvalReference=c.ApprovalReference
	}
	if next==growthcontent.StatusScheduled||next==growthcontent.StatusPublished {
		if c.PublisherIdentityID!=""{publisherID=c.PublisherIdentityID}
	}
	if next==growthcontent.StatusRejected{approvalReference=""}
	if next==growthcontent.StatusPublished{approvalReference=current.ApprovalReference}
	var reviewer any
	if reviewerID!=""{reviewer=reviewerID}
	var publisher any
	if publisherID!=""{publisher=publisherID}
	var approvedAt any
	if next==growthcontent.StatusApproved{approvedAt=c.At.UTC()} else if !current.ApprovedAt.IsZero(){approvedAt=current.ApprovedAt.UTC()}
	var submittedAt any
	if next==growthcontent.StatusSubmitted{submittedAt=c.At.UTC()} else if !current.SubmittedAt.IsZero(){submittedAt=current.SubmittedAt.UTC()}
	var publishedAt any
	if next==growthcontent.StatusPublished {
		if current.PublishedAt.IsZero(){publishedAt=c.At.UTC()}else{publishedAt=current.PublishedAt.UTC()}
	} else if !current.PublishedAt.IsZero(){publishedAt=current.PublishedAt.UTC()}
	var scheduledFor any
	if next==growthcontent.StatusScheduled{scheduledFor=c.ScheduledFor.UTC()} else if next==growthcontent.StatusCancelled{scheduledFor=current.Page.ScheduledFor.UTC()}
	_,err=tx.Exec(ctx,`
		UPDATE growth_content_versions
		SET status=$3,updated_at=$4,submitted_at=$5,reviewer_identity_id=$6,
			approved_at=$7,approval_reference=$8,publisher_identity_id=$9,
			published_at=$10,scheduled_for=$11
		WHERE tenant_id=$1 AND id=$2
	`,c.TenantID,c.VersionID,string(next),c.At.UTC(),submittedAt,reviewer,approvedAt,approvalReference,publisher,publishedAt,scheduledFor)
	if err!=nil{return growthcontent.Version{},err}
	before,_:=json.Marshal(map[string]any{`status`:string(current.Page.Status),`reviewer_identity_id`:current.ReviewerIdentityID,
		`publisher_identity_id`:current.PublisherIdentityID,`approval_reference`:current.ApprovalReference,
		`published_at`:current.PublishedAt,`scheduled_for`:current.Page.ScheduledFor})
	after,_:=json.Marshal(map[string]any{`status`:string(next),`reviewer_identity_id`:reviewerID,
		`publisher_identity_id`:publisherID,`approval_reference`:approvalReference,
		`published_at`:publishedAt,`scheduled_for`:scheduledFor})
	eventID,err:=newID();if err!=nil{return growthcontent.Version{},err}
	var actorIdentity any=c.ActorIdentityID
	actorKind:=`operator`
	if systemScheduler{actorIdentity=nil;actorKind=`system`}
	if _,err=tx.Exec(ctx,`
		INSERT INTO growth_content_lifecycle_events
			(id,version_id,tenant_id,event_type,from_status,to_status,actor_kind,actor_identity_id,
			 reason,approval_reference,before_state,after_state,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12::jsonb,$13)
	`,eventID,c.VersionID,c.TenantID,string(next),string(current.Page.Status),string(next),actorKind,
		actorIdentity,reason,approvalReference,before,after,c.At.UTC());err!=nil{return growthcontent.Version{},err}
	result,err:=scanGrowthContentVersion(tx.QueryRow(ctx,`SELECT `+growthContentVersionColumns+`
		FROM growth_content_versions WHERE tenant_id=$1 AND id=$2`,c.TenantID,c.VersionID))
	if err!=nil{return growthcontent.Version{},err}
	if err=tx.Commit(ctx);err!=nil{return growthcontent.Version{},err}
	return result,nil
}

func (r postgresGrowthContentRepository) ListDueScheduled(ctx context.Context,now time.Time,limit int)([]growthcontent.Version,error){
	if r.store==nil||r.store.DB==nil||limit<1||limit>500{return nil,growthcontent.ErrInvalid}
	rows,err:=r.store.DB.Query(ctx,`SELECT `+growthContentVersionColumns+`
		FROM growth_content_versions WHERE status='scheduled' AND scheduled_for<=$1
		ORDER BY scheduled_for,tenant_id,id LIMIT $2`,now.UTC(),limit)
	if err!=nil{return nil,err};defer rows.Close()
	out:=make([]growthcontent.Version,0)
	for rows.Next(){v,scanErr:=scanGrowthContentVersion(rows);if scanErr!=nil{return nil,scanErr};out=append(out,v)}
	if err=rows.Err();err!=nil{return nil,err}
	return out,nil
}

func growthContentTransitionAllowed(from,to growthcontent.Status)bool{
	switch from{
	case growthcontent.StatusDraft:return to==growthcontent.StatusSubmitted
	case growthcontent.StatusSubmitted:return to==growthcontent.StatusApproved||to==growthcontent.StatusRejected
	case growthcontent.StatusApproved:return to==growthcontent.StatusScheduled||to==growthcontent.StatusPublished
	case growthcontent.StatusScheduled:return to==growthcontent.StatusPublished||to==growthcontent.StatusCancelled
	case growthcontent.StatusPublished:return to==growthcontent.StatusUnpublished||to==growthcontent.StatusRetired
	case growthcontent.StatusUnpublished:return to==growthcontent.StatusRetired
	default:return false
	}
}
func growthContentRequiredGrant(from,to growthcontent.Status)growthcontent.Action{
	switch{
	case from==growthcontent.StatusDraft&&to==growthcontent.StatusSubmitted:return growthcontent.ActionAuthor
	case from==growthcontent.StatusSubmitted&&(to==growthcontent.StatusApproved||to==growthcontent.StatusRejected):return growthcontent.ActionReview
	case (from==growthcontent.StatusApproved&&(to==growthcontent.StatusScheduled||to==growthcontent.StatusPublished))||
		(from==growthcontent.StatusPublished&&(to==growthcontent.StatusUnpublished||to==growthcontent.StatusRetired))||
		(from==growthcontent.StatusUnpublished&&to==growthcontent.StatusRetired):return growthcontent.ActionPublish
	default:return ""
	}
}
func authorizeGrowthContentTx(ctx context.Context,tx pgx.Tx,actor Actor,action growthcontent.Action)error{
	if actor.Role!=RoleOperator||actor.TenantID==""||actor.SubjectID==""||
		(action!=growthcontent.ActionAuthor&&action!=growthcontent.ActionReview&&action!=growthcontent.ActionPublish){return growthcontent.ErrUnauthorized}
	var membership string
	err:=tx.QueryRow(ctx,`SELECT identity_id FROM identity_memberships
		WHERE tenant_id=$1 AND identity_id=$2 AND role='operator' AND status='active' FOR SHARE`,actor.TenantID,actor.SubjectID).Scan(&membership)
	if errors.Is(err,pgx.ErrNoRows){return growthcontent.ErrUnauthorized};if err!=nil{return err}
	var grant string
	err=tx.QueryRow(ctx,`SELECT id FROM operator_action_grants
		WHERE tenant_id=$1 AND identity_id=$2 AND action=$3 AND revoked_at IS NULL FOR SHARE`,
		actor.TenantID,actor.SubjectID,string(action)).Scan(&grant)
	if errors.Is(err,pgx.ErrNoRows){return growthcontent.ErrUnauthorized};return err
}
type postgresGrowthContentGrants struct{store *Store}
func (g postgresGrowthContentGrants) HasGrant(ctx context.Context,tenantID,identityID string,action growthcontent.Action)(bool,error){
	if g.store==nil||g.store.DB==nil{return false,nil}
	if action!=growthcontent.ActionAuthor&&action!=growthcontent.ActionReview&&action!=growthcontent.ActionPublish{return false,nil}
	var allowed bool
	err:=g.store.DB.QueryRow(ctx,`SELECT EXISTS(
		SELECT 1 FROM identity_memberships m JOIN operator_action_grants g
		ON g.tenant_id=m.tenant_id AND g.identity_id=m.identity_id
		WHERE m.tenant_id=$1 AND m.identity_id=$2 AND m.role='operator'
		AND m.status='active' AND g.action=$3 AND g.revoked_at IS NULL)`,tenantID,identityID,string(action)).Scan(&allowed)
	return allowed,err
}

type growthContentQueryer interface{QueryRow(context.Context,string,...any)pgx.Row}
type postgresGrowthContentEligibility struct{store *Store}
func (e postgresGrowthContentEligibility) Eligible(ctx context.Context,p growthcontent.Page)(bool,error){
	if e.store==nil||e.store.DB==nil{return false,growthcontent.ErrIneligible}
	return growthContentEligibleQuery(ctx,e.store.DB,p)
}
func growthContentEligibleQuery(ctx context.Context,q growthContentQueryer,p growthcontent.Page)(bool,error){
	if p.TenantID==""||p.Market==""||p.Locale==""||p.Service==""||p.Region==""||p.ServiceSlug==""||p.RegionSlug==""{return false,nil}
	var eligible bool
	err:=q.QueryRow(ctx,`
		SELECT EXISTS(
			SELECT 1
			FROM markets m
			JOIN market_locales ml ON ml.market_code=m.code AND ml.locale=$2
			JOIN service_categories c ON c.id=$3 AND c.enabled=true AND c.slug=$5
			JOIN market_category_visibility v ON v.market_code=m.code AND v.category_id=c.id AND v.visible=true
			JOIN category_translations t ON t.market_code=m.code AND t.category_id=c.id AND t.locale=ml.locale
			WHERE m.code=$1 AND m.enabled=true AND length(m.code)=2
			AND EXISTS(
				SELECT 1 FROM provider_skills ps
				JOIN provider_profiles pp ON pp.id=ps.provider_id AND pp.active=true AND pp.verified_at IS NOT NULL
				JOIN provider_service_areas sa ON sa.provider_id=pp.id AND sa.active=true
				WHERE ps.category_id=c.id AND ps.verified_at IS NOT NULL
				  AND pp.tenant_id=$7 AND sa.country_code=m.code AND lower(sa.region_code)=lower($4)
				  AND regexp_replace(lower(sa.region_code),'[^a-z0-9]+','-','g')=$6
			)
		)
	`,p.Market,p.Locale,p.Service,p.Region,p.ServiceSlug,p.RegionSlug,p.TenantID).Scan(&eligible)
	if err!=nil{return false,fmt.Errorf("growth content eligibility lookup: %w",err)}
	return eligible,nil
}
