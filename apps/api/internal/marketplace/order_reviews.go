package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	reviewdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/reviews"
)

var (
	ErrOrderReviewNotFound = errors.New("order review not found")
	ErrOrderReviewNotEligible = errors.New("order is not eligible for review")
	ErrOrderReviewConflict = errors.New("order review request conflicts with an existing review")
	ErrOrderReviewAppealUnavailable = errors.New("order review appeal is unavailable")
)

const (
	OrderReviewCustomerToProfessional = "customer_to_professional"
	OrderReviewProfessionalToCustomer = "professional_to_customer"
)

var orderReviewIdempotencyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,199}$`)

type OrderReview struct {
	ID string `json:"id"`
	PolicyVersion string `json:"policy_version"`
	OrderID string `json:"order_id"`
	Direction string `json:"direction"`
	ReviewerRole string `json:"reviewer_role"`
	Rating int `json:"rating"`
	Text string `json:"text,omitempty"`
	Dimensions map[string]int `json:"dimensions,omitempty"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
	ModerationStatus string `json:"moderation_status"`
	PublicationStatus string `json:"publication_status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type PublicProviderReview struct {
	Rating int `json:"rating"`
	Text string `json:"text,omitempty"`
	Dimensions map[string]int `json:"dimensions,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type PublicProviderReviewSummary struct {
	Count int `json:"count"`
	AverageRating float64 `json:"average_rating"`
}

type PublicProviderReviewPage struct {
	Summary PublicProviderReviewSummary `json:"summary"`
	Items []PublicProviderReview `json:"items"`
}

type OrderReviewAppeal struct {
	ID string `json:"id"`
	ReviewID string `json:"review_id"`
	OriginalModeratorIdentityID string `json:"-"`
	Reason string `json:"reason"`
	Status string `json:"status"`
	DecisionReason string `json:"decision_reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
}

type OrderReviewAppealQueueItem struct {
	ID string `json:"id"`
	ReviewID string `json:"review_id"`
	AppellantIdentityID string `json:"appellant_identity_id"`
	OriginalModeratorIdentityID string `json:"original_moderator_identity_id"`
	Reason string `json:"reason"`
	Status string `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

const orderReviewSelect = `SELECT id,policy_version,order_id,direction,reviewer_role,rating,review_text,dimensions,
	private_evidence_refs,moderation_status,publication_status,created_at,updated_at
	FROM order_reviews`

func scanOrderReview(row pgx.Row) (OrderReview, error) {
	var item OrderReview
	var dimensions, evidence []byte
	err := row.Scan(&item.ID,&item.PolicyVersion,&item.OrderID,&item.Direction,&item.ReviewerRole,&item.Rating,
		&item.Text,&dimensions,&evidence,&item.ModerationStatus,&item.PublicationStatus,
		&item.CreatedAt,&item.UpdatedAt)
	if err != nil { return OrderReview{},err }
	if len(dimensions)>0 {
		if err=json.Unmarshal(dimensions,&item.Dimensions); err!=nil { return OrderReview{},err }
	}
	if len(evidence)>0 {
		if err=json.Unmarshal(evidence,&item.EvidenceRefs); err!=nil { return OrderReview{},err }
	}
	if item.Dimensions==nil { item.Dimensions=map[string]int{} }
	if item.EvidenceRefs==nil { item.EvidenceRefs=[]string{} }
	return item,nil
}

func orderReviewRequestHash(tenantID,orderID,reviewerID,direction string,input reviewdomain.Submission) (string,error) {
	payload:=struct {
		TenantID string `json:"tenant_id"`
		OrderID string `json:"order_id"`
		ReviewerID string `json:"reviewer_id"`
		Direction string `json:"direction"`
		Submission reviewdomain.Submission `json:"submission"`
	}{tenantID,orderID,reviewerID,direction,input}
	raw,err:=json.Marshal(payload)
	if err!=nil { return "",err }
	sum:=sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]),nil
}

func (s *Store) SubmitOrderReview(ctx context.Context,actor Actor,orderID,idempotencyKey string,input reviewdomain.Submission) (OrderReview,bool,error) {
	orderID=strings.TrimSpace(orderID)
	idempotencyKey=strings.TrimSpace(idempotencyKey)
	if s==nil||s.DB==nil||orderID==""||actor.SubjectID==""||actor.TenantID==""||
		(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional)||!orderReviewIdempotencyPattern.MatchString(idempotencyKey) {
		return OrderReview{},false,ErrOrderReviewConflict
	}
	policy:=reviewdomain.DefaultPolicy()
	normalized,normalizeErr:=policy.NormalizeStrict(input)
	if normalizeErr!=nil { return OrderReview{},false,normalizeErr }
	input=normalized
	direction:=""
	if actor.Role==RoleCustomer { direction=OrderReviewCustomerToProfessional } else { direction=OrderReviewProfessionalToCustomer }
	requestHash,err:=orderReviewRequestHash(actor.TenantID,orderID,actor.SubjectID,direction,input)
	if err!=nil { return OrderReview{},false,err }

	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return OrderReview{},false,err }
	defer tx.Rollback(ctx)

	orderContext,err:=s.GetOrderReviewContextTx(ctx,tx,actor.TenantID,orderID,true)
	if err!=nil { return OrderReview{},false,err }
	customerID:=orderContext.CustomerIdentityID
	professionalID:=orderContext.AssignedProfessionalIdentityID
	orderState:=string(orderContext.State)
	if actor.Role==RoleCustomer && customerID!=actor.SubjectID { return OrderReview{},false,ErrOrderNotFound }
	if actor.Role==RoleProfessional && (professionalID==""||professionalID!=actor.SubjectID) { return OrderReview{},false,ErrOrderNotFound }
	if !reviewdomain.IsCompletedOrderState(orderState) { return OrderReview{},false,ErrOrderReviewNotEligible }
	revieweeID:=customerID
	if actor.Role==RoleCustomer { revieweeID=professionalID }
	if revieweeID==""||revieweeID==actor.SubjectID { return OrderReview{},false,ErrOrderReviewNotEligible }

	var membershipExists bool
	if err=tx.QueryRow(ctx,`
		SELECT EXISTS(SELECT 1 FROM identity_memberships
		 WHERE identity_id=$1 AND tenant_id=$2 AND role=$3 AND status='active')
	`,actor.SubjectID,actor.TenantID,string(actor.Role)).Scan(&membershipExists);err!=nil{return OrderReview{},false,err}
	if !membershipExists { return OrderReview{},false,ErrForbidden }

	existing,err:=scanOrderReview(tx.QueryRow(ctx,orderReviewSelect+`
		WHERE tenant_id=$1 AND order_id=$2 AND reviewer_identity_id=$3 AND idempotency_key=$4
	`,actor.TenantID,orderID,actor.SubjectID,idempotencyKey))
	if err==nil {
		var storedHash string
		if err=tx.QueryRow(ctx,`SELECT request_sha256 FROM order_reviews WHERE id=$1 AND tenant_id=$2`,existing.ID,actor.TenantID).Scan(&storedHash);err!=nil{return OrderReview{},false,err}
		if storedHash!=requestHash { return OrderReview{},false,ErrOrderReviewConflict }
		if err=tx.Commit(ctx);err!=nil{return OrderReview{},false,err}
		existing.EvidenceRefs=input.EvidenceRefs
		return existing,false,nil
	}
	if !errors.Is(err,pgx.ErrNoRows) { return OrderReview{},false,err }
	if err=policy.ValidateSubmission(input,orderContext.CompletedAt,time.Now().UTC());err!=nil {
		return OrderReview{},false,err
	}

	id,err:=newID()
	if err!=nil{return OrderReview{},false,err}
	dimensionsJSON,err:=json.Marshal(input.Dimensions)
	if err!=nil{return OrderReview{},false,err}
	evidenceJSON,err:=json.Marshal(input.EvidenceRefs)
	if err!=nil{return OrderReview{},false,err}
	now:=time.Now().UTC()
	var createdID string
	err=tx.QueryRow(ctx,`
		INSERT INTO order_reviews(id,policy_version,tenant_id,order_id,direction,reviewer_identity_id,reviewer_role,
			reviewee_identity_id,rating,review_text,dimensions,private_evidence_refs,idempotency_key,
			request_sha256,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12::jsonb,$13,$14,$15,$15)
		ON CONFLICT (tenant_id,order_id,direction) DO NOTHING
		RETURNING id
	`,id,policy.Version,actor.TenantID,orderID,direction,actor.SubjectID,string(actor.Role),revieweeID,input.Rating,
		input.Text,dimensionsJSON,evidenceJSON,idempotencyKey,requestHash,now).Scan(&createdID)
	if errors.Is(err,pgx.ErrNoRows) { return OrderReview{},false,ErrOrderReviewConflict }
	if err!=nil{return OrderReview{},false,err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO order_review_events(tenant_id,review_id,order_id,action,actor_identity_id,actor_role,
			reason,from_moderation_status,to_moderation_status,from_publication_status,to_publication_status,created_at)
		VALUES($1,$2,$3,'submitted',$4,$5,'',NULL,'pending',NULL,'pending_pair',$6)
	`,actor.TenantID,id,orderID,actor.SubjectID,string(actor.Role),now);err!=nil{return OrderReview{},false,err}
	if err=tx.Commit(ctx);err!=nil{return OrderReview{},false,err}
	return OrderReview{ID:id,PolicyVersion:policy.Version,OrderID:orderID,Direction:direction,ReviewerRole:string(actor.Role),Rating:input.Rating,
		Text:input.Text,Dimensions:input.Dimensions,EvidenceRefs:input.EvidenceRefs,ModerationStatus:"pending",
		PublicationStatus:"pending_pair",CreatedAt:now,UpdatedAt:now},true,nil
}

func (s *Store) GetOrderReviewPair(ctx context.Context,actor Actor,orderID string) ([]OrderReview,error) {
	if s==nil||s.DB==nil||orderID==""||actor.SubjectID==""||actor.TenantID==""||
		(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional) { return nil,ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	orderContext,err:=s.GetOrderReviewContextTx(ctx,tx,actor.TenantID,orderID,true)
	if err!=nil { return nil,err }
	customerID:=orderContext.CustomerIdentityID
	professionalID:=orderContext.AssignedProfessionalIdentityID
	orderState:=string(orderContext.State)
	if (actor.Role==RoleCustomer&&customerID!=actor.SubjectID)||(actor.Role==RoleProfessional&&professionalID!=actor.SubjectID) {
		return nil,ErrOrderNotFound
	}
	if err=publishOrderReviewPairTx(ctx,tx,actor.TenantID,orderID,orderState,actor.SubjectID,string(actor.Role),time.Now().UTC());err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,orderReviewSelect+`
		WHERE tenant_id=$1 AND order_id=$2 ORDER BY direction
	`,actor.TenantID,orderID)
	if err!=nil{return nil,err}
	items:=make([]OrderReview,0,2)
	for rows.Next(){
		item,scanErr:=scanOrderReview(rows)
		if scanErr!=nil{rows.Close();return nil,scanErr}
		items=append(items,item)
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	var customerState,professionalState reviewdomain.ReviewState
	for _,item:=range items{
		state:=reviewdomain.ReviewState{Exists:true,ModerationStatus:item.ModerationStatus,PublicationStatus:item.PublicationStatus}
		if item.Direction==OrderReviewCustomerToProfessional{customerState=state}else if item.Direction==OrderReviewProfessionalToCustomer{professionalState=state}
	}
	pairPublished:=reviewdomain.IsPairPublic(customerState,professionalState,orderState)
	result:=make([]OrderReview,0,len(items))
	for _,item:=range items{
		own:=(actor.Role==RoleCustomer&&item.Direction==OrderReviewCustomerToProfessional)||
			(actor.Role==RoleProfessional&&item.Direction==OrderReviewProfessionalToCustomer)
		if own||pairPublished{
			if !own { item.EvidenceRefs=nil }
			result=append(result,item)
		}
	}
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return result,nil
}

func insertOrderReviewEvent(ctx context.Context,tx pgx.Tx,tenantID string,review OrderReview,action,actorID,actorRole,reason,fromModeration,toModeration,fromPublication,toPublication string,appealID any,at time.Time) error {
	_,err:=tx.Exec(ctx,`
		INSERT INTO order_review_events(tenant_id,review_id,order_id,appeal_id,action,actor_identity_id,
			actor_role,reason,from_moderation_status,to_moderation_status,from_publication_status,
			to_publication_status,created_at)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,NULLIF($9,''),NULLIF($10,''),NULLIF($11,''),NULLIF($12,''),$13)
	`,tenantID,review.ID,review.OrderID,appealID,action,actorID,actorRole,reason,fromModeration,toModeration,
		fromPublication,toPublication,at)
	return err
}

func publishOrderReviewPairTx(ctx context.Context,tx pgx.Tx,tenantID,orderID,orderState,actorID,actorRole string,now time.Time) error {
	rows,err:=tx.Query(ctx,orderReviewSelect+`
		WHERE tenant_id=$1 AND order_id=$2
		ORDER BY direction
		FOR UPDATE
	`,tenantID,orderID)
	if err!=nil{return err}
	pair:=make([]OrderReview,0,2)
	for rows.Next(){
		item,scanErr:=scanOrderReview(rows)
		if scanErr!=nil{rows.Close();return scanErr}
		pair=append(pair,item)
	}
	if err=rows.Err();err!=nil{rows.Close();return err}
	rows.Close()
	if len(pair)!=2{return nil}
	var customer,professional reviewdomain.ReviewState
	for _,item:=range pair{
		state:=reviewdomain.ReviewState{Exists:true,ModerationStatus:item.ModerationStatus,PublicationStatus:item.PublicationStatus}
		if item.Direction==OrderReviewCustomerToProfessional{customer=state}else if item.Direction==OrderReviewProfessionalToCustomer{professional=state}
	}
	if !reviewdomain.CanPublishPair(customer,professional,orderState){return nil}
	for _,item:=range pair{
		if item.PublicationStatus=="published"{continue}
		if item.PublicationStatus!="pending_pair"{continue}
		if err=insertOrderReviewEvent(ctx,tx,tenantID,item,"pair_published",actorID,actorRole,"",item.ModerationStatus,item.ModerationStatus,
			"pending_pair","published",nil,now);err!=nil{return err}
		if _,err=tx.Exec(ctx,`
			UPDATE order_reviews SET publication_status='published',published_at=$2,updated_at=$2
			WHERE id=$1 AND tenant_id=$3 AND publication_status='pending_pair'
		`,item.ID,now,tenantID);err!=nil{return err}
	}
	return nil
}

func (s *Store) ListOrderReviewModerationQueue(ctx context.Context,actor Actor) ([]OrderReview,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleOperator{return nil,ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewModerate);err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,orderReviewSelect+`
		WHERE tenant_id=$1 AND moderation_status='pending'
		ORDER BY created_at,id LIMIT 200
	`,actor.TenantID)
	if err!=nil{return nil,err}
	items:=make([]OrderReview,0)
	for rows.Next(){
		item,scanErr:=scanOrderReview(rows)
		if scanErr!=nil{rows.Close();return nil,scanErr}
		items=append(items,item)
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return items,nil
}

func (s *Store) ModerateOrderReview(ctx context.Context,actor Actor,reviewID,decision,reason string) (OrderReview,error) {
	reviewID=strings.TrimSpace(reviewID);decision=strings.TrimSpace(decision);reason=strings.TrimSpace(reason)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||reviewID==""||reason==""||len(reason)>1000||
		(decision!="approve"&&decision!="hide"&&decision!="reject"){return OrderReview{},ErrOrderReviewConflict}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return OrderReview{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewModerate);err!=nil{return OrderReview{},err}
	var orderID string
	if err=tx.QueryRow(ctx,`SELECT order_id FROM order_reviews WHERE id=$1 AND tenant_id=$2`,reviewID,actor.TenantID).Scan(&orderID);errors.Is(err,pgx.ErrNoRows){
		return OrderReview{},ErrOrderReviewNotFound
	}else if err!=nil{return OrderReview{},err}
	orderContext,contextErr:=s.GetOrderReviewContextTx(ctx,tx,actor.TenantID,orderID,true)
	if contextErr!=nil{return OrderReview{},contextErr}
	item,err:=scanOrderReview(tx.QueryRow(ctx,orderReviewSelect+`
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`,reviewID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return OrderReview{},ErrOrderReviewNotFound}
	if err!=nil{return OrderReview{},err}
	var reviewerID,revieweeID string
	if err=tx.QueryRow(ctx,`SELECT reviewer_identity_id,reviewee_identity_id FROM order_reviews WHERE id=$1 AND tenant_id=$2`,reviewID,actor.TenantID).Scan(&reviewerID,&revieweeID);err!=nil{return OrderReview{},err}
	if item.ID==""||item.OrderID==""||item.ReviewerRole==""||item.PublicationStatus=="withdrawn"||
		(item.ModerationStatus!="pending"&&!(decision=="hide"&&item.ModerationStatus=="approved")) {
		return OrderReview{},ErrOrderReviewConflict
	}
	if actor.SubjectID==""||actor.SubjectID==reviewerID||actor.SubjectID==revieweeID { return OrderReview{},ErrForbidden }
	next:="approved";action:="moderation_approved";nextPublication:=item.PublicationStatus
	if decision=="hide"{next="hidden";action="moderation_hidden";if nextPublication=="published"{nextPublication="pending_pair"}}
	if decision=="reject"{next="rejected";action="moderation_rejected"}
	now:=time.Now().UTC()
	if err=insertOrderReviewEvent(ctx,tx,actor.TenantID,item,action,actor.SubjectID,string(actor.Role),reason,
		item.ModerationStatus,next,item.PublicationStatus,nextPublication,nil,now);err!=nil{return OrderReview{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE order_reviews SET moderation_status=$2,moderated_by_identity_id=$3,moderation_reason=$4,
			publication_status=$5,published_at=CASE WHEN $5='pending_pair' THEN NULL ELSE published_at END,updated_at=$6
		WHERE id=$1 AND tenant_id=$7
	`,item.ID,next,actor.SubjectID,reason,nextPublication,now,actor.TenantID);err!=nil{return OrderReview{},err}
	item.ModerationStatus=next;item.PublicationStatus=nextPublication;item.UpdatedAt=now
	if err=publishOrderReviewPairTx(ctx,tx,actor.TenantID,item.OrderID,string(orderContext.State),actor.SubjectID,string(actor.Role),now);err!=nil{return OrderReview{},err}
	item,err=scanOrderReview(tx.QueryRow(ctx,orderReviewSelect+` WHERE id=$1 AND tenant_id=$2`,reviewID,actor.TenantID))
	if err!=nil{return OrderReview{},err}
	if err=tx.Commit(ctx);err!=nil{return OrderReview{},err}
	return item,nil
}

func (s *Store) WithdrawOrderReview(ctx context.Context,actor Actor,reviewID,reason string) (OrderReview,error) {
	reviewID=strings.TrimSpace(reviewID);reason=strings.TrimSpace(reason)
	if s==nil||s.DB==nil||reviewID==""||reason==""||len(reason)>1000||
		(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional){return OrderReview{},ErrOrderReviewConflict}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return OrderReview{},err}
	defer tx.Rollback(ctx)
	item,err:=scanOrderReview(tx.QueryRow(ctx,orderReviewSelect+`
		WHERE id=$1 AND reviewer_identity_id=$2 AND tenant_id=$3 FOR UPDATE
	`,reviewID,actor.SubjectID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return OrderReview{},ErrOrderReviewNotFound}
	if err!=nil{return OrderReview{},err}
	if item.ReviewerRole!=string(actor.Role)||item.PublicationStatus=="withdrawn"{return OrderReview{},ErrOrderReviewConflict}
	now:=time.Now().UTC()
	if err=insertOrderReviewEvent(ctx,tx,actor.TenantID,item,"withdrawn",actor.SubjectID,string(actor.Role),reason,
		item.ModerationStatus,item.ModerationStatus,item.PublicationStatus,"withdrawn",nil,now);err!=nil{return OrderReview{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE order_reviews SET publication_status='withdrawn',withdrawn_at=$2,updated_at=$2
		WHERE id=$1 AND tenant_id=$3
	`,reviewID,now,actor.TenantID);err!=nil{return OrderReview{},err}
	item.PublicationStatus="withdrawn";item.UpdatedAt=now
	if err=tx.Commit(ctx);err!=nil{return OrderReview{},err}
	return item,nil
}

func (s *Store) SubmitOrderReviewAppeal(ctx context.Context,actor Actor,reviewID,reason string) (OrderReviewAppeal,error) {
	reviewID=strings.TrimSpace(reviewID);reason=strings.TrimSpace(reason)
	if s==nil||s.DB==nil||reviewID==""||reason==""||len(reason)>1000||
		(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional){return OrderReviewAppeal{},ErrOrderReviewConflict}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return OrderReviewAppeal{},err}
	defer tx.Rollback(ctx)
	item,err:=scanOrderReview(tx.QueryRow(ctx,orderReviewSelect+`
		WHERE id=$1 AND tenant_id=$2 AND reviewer_identity_id=$3 FOR UPDATE
	`,reviewID,actor.TenantID,actor.SubjectID))
	if errors.Is(err,pgx.ErrNoRows){return OrderReviewAppeal{},ErrOrderReviewNotFound}
	if err!=nil{return OrderReviewAppeal{},err}
	if item.ReviewerRole!=string(actor.Role)||(item.ModerationStatus!="hidden"&&item.ModerationStatus!="rejected"){return OrderReviewAppeal{},ErrOrderReviewAppealUnavailable}
	var existingAppeal bool
	if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM order_review_appeals WHERE tenant_id=$1 AND review_id=$2)`,actor.TenantID,reviewID).Scan(&existingAppeal);err!=nil{return OrderReviewAppeal{},err}
	if existingAppeal{return OrderReviewAppeal{},ErrOrderReviewAppealUnavailable}
	var originalModeratorID string
	if err=tx.QueryRow(ctx,`SELECT moderated_by_identity_id FROM order_reviews WHERE id=$1 AND tenant_id=$2`,reviewID,actor.TenantID).Scan(&originalModeratorID);err!=nil{return OrderReviewAppeal{},err}
	id,err:=newID();if err!=nil{return OrderReviewAppeal{},err}
	now:=time.Now().UTC()
	if _,err=tx.Exec(ctx,`
		INSERT INTO order_review_appeals(id,tenant_id,review_id,appellant_identity_id,original_moderator_identity_id,reason,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)
	`,id,actor.TenantID,reviewID,actor.SubjectID,originalModeratorID,reason,now);err!=nil{return OrderReviewAppeal{},err}
	if err=insertOrderReviewEvent(ctx,tx,actor.TenantID,item,"appeal_submitted",actor.SubjectID,string(actor.Role),reason,
		item.ModerationStatus,item.ModerationStatus,item.PublicationStatus,item.PublicationStatus,id,now);err!=nil{return OrderReviewAppeal{},err}
	if err=tx.Commit(ctx);err!=nil{return OrderReviewAppeal{},err}
	return OrderReviewAppeal{ID:id,ReviewID:reviewID,OriginalModeratorIdentityID:originalModeratorID,Reason:reason,Status:"pending",CreatedAt:now},nil
}

func (s *Store) DecideOrderReviewAppeal(ctx context.Context,actor Actor,appealID,decision,reason string) (OrderReviewAppeal,error) {
	appealID=strings.TrimSpace(appealID);decision=strings.TrimSpace(decision);reason=strings.TrimSpace(reason)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||appealID==""||reason==""||len(reason)>1000||
		(decision!="uphold"&&decision!="reverse"){return OrderReviewAppeal{},ErrOrderReviewConflict}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return OrderReviewAppeal{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewAppeal);err!=nil{return OrderReviewAppeal{},err}
	var reviewID,appellantID,appealReason,status,moderatedBy,revieweeID,orderID,moderationStatus,publicationStatus string
	var appealCreatedAt time.Time
	err=tx.QueryRow(ctx,`
		SELECT a.review_id,a.appellant_identity_id,a.reason,a.status,a.original_moderator_identity_id,
			r.reviewee_identity_id,r.order_id,r.moderation_status,r.publication_status,a.created_at
		FROM order_review_appeals a JOIN order_reviews r ON r.id=a.review_id AND r.tenant_id=a.tenant_id
		WHERE a.id=$1 AND a.tenant_id=$2
		FOR UPDATE OF a,r
	`,appealID,actor.TenantID).Scan(&reviewID,&appellantID,&appealReason,&status,&moderatedBy,&revieweeID,&orderID,&moderationStatus,&publicationStatus,&appealCreatedAt)
	if errors.Is(err,pgx.ErrNoRows){return OrderReviewAppeal{},ErrOrderReviewNotFound}
	if err!=nil{return OrderReviewAppeal{},err}
	if status!="pending"||actor.SubjectID==appellantID||actor.SubjectID==moderatedBy||actor.SubjectID==revieweeID{return OrderReviewAppeal{},ErrForbidden}
	item:=OrderReview{ID:reviewID,OrderID:orderID,ModerationStatus:moderationStatus,PublicationStatus:publicationStatus}
	now:=time.Now().UTC()
	next:="upheld";action:="appeal_upheld";nextModeration:=moderationStatus;nextPublication:=publicationStatus
	if decision=="reverse"{next="reversed";action="appeal_reversed";nextModeration="pending";nextPublication="pending_pair"}
	if err=insertOrderReviewEvent(ctx,tx,actor.TenantID,item,action,actor.SubjectID,string(actor.Role),reason,
		moderationStatus,nextModeration,publicationStatus,nextPublication,appealID,now);err!=nil{return OrderReviewAppeal{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE order_review_appeals SET status=$2,decided_by_identity_id=$3,decision_reason=$4,decided_at=$5
		WHERE id=$1 AND tenant_id=$6
	`,appealID,next,actor.SubjectID,reason,now,actor.TenantID);err!=nil{return OrderReviewAppeal{},err}
	if decision=="reverse"{
		if _,err=tx.Exec(ctx,`
			UPDATE order_reviews SET moderation_status='pending',moderated_by_identity_id=NULL,moderation_reason='',
				publication_status='pending_pair',published_at=NULL,updated_at=$2
			WHERE id=$1 AND tenant_id=$3
		`,reviewID,now,actor.TenantID);err!=nil{return OrderReviewAppeal{},err}
	}
	if err=tx.Commit(ctx);err!=nil{return OrderReviewAppeal{},err}
	return OrderReviewAppeal{ID:appealID,ReviewID:reviewID,OriginalModeratorIdentityID:moderatedBy,Reason:appealReason,Status:next,DecisionReason:reason,CreatedAt:appealCreatedAt,DecidedAt:&now},nil
}

func (s *Store) ListPublicProviderReviews(ctx context.Context,providerID string) (PublicProviderReviewPage,error) {
	providerID=strings.TrimSpace(providerID)
	if s==nil||s.DB==nil||providerID==""{return PublicProviderReviewPage{},ErrOrderReviewNotFound}
	subject,err:=s.ResolveProviderReviewSubject(ctx,providerID)
	if err!=nil{return PublicProviderReviewPage{},err}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return PublicProviderReviewPage{},err}
	defer tx.Rollback(ctx)

	// A resolved dispute may make an already-complete pair publishable again.
	// Reconcile pending pairs on the next public read using the Orders contract.
	pendingRows,err:=tx.Query(ctx,`
		SELECT DISTINCT order_id FROM order_reviews
		WHERE tenant_id=$1 AND reviewee_identity_id=$2
		  AND direction='customer_to_professional' AND publication_status='pending_pair'
		ORDER BY order_id LIMIT 5000
	`,subject.TenantID,subject.IdentityID)
	if err!=nil{return PublicProviderReviewPage{},err}
	pendingOrderIDs:=make([]string,0)
	for pendingRows.Next(){
		var id string
		if err=pendingRows.Scan(&id);err!=nil{pendingRows.Close();return PublicProviderReviewPage{},err}
		pendingOrderIDs=append(pendingOrderIDs,id)
	}
	if err=pendingRows.Err();err!=nil{pendingRows.Close();return PublicProviderReviewPage{},err}
	pendingRows.Close()
	now:=time.Now().UTC()
	for _,id:=range pendingOrderIDs{
		orderContext,contextErr:=s.GetOrderReviewContextTx(ctx,tx,subject.TenantID,id,true)
		if errors.Is(contextErr,ErrOrderNotFound){continue}
		if contextErr!=nil{return PublicProviderReviewPage{},contextErr}
		if err=publishOrderReviewPairTx(ctx,tx,subject.TenantID,id,string(orderContext.State),"","system",now);err!=nil{return PublicProviderReviewPage{},err}
	}

	rows,err:=tx.Query(ctx,`
		SELECT r.order_id,r.rating,r.review_text,r.dimensions,r.created_at
		FROM order_reviews r
		WHERE r.tenant_id=$1 AND r.reviewee_identity_id=$2
		  AND r.direction='customer_to_professional'
		  AND r.moderation_status='approved' AND r.publication_status='published'
		  AND EXISTS (
			SELECT 1 FROM order_reviews counterpart
			WHERE counterpart.tenant_id=r.tenant_id AND counterpart.order_id=r.order_id
			  AND counterpart.direction='professional_to_customer'
			  AND counterpart.moderation_status='approved' AND counterpart.publication_status='published'
		  )
		ORDER BY r.created_at DESC,r.id DESC
		LIMIT 5000
	`,subject.TenantID,subject.IdentityID)
	if err!=nil{return PublicProviderReviewPage{},err}
	type candidate struct{
		orderID string
		item PublicProviderReview
	}
	candidates:=make([]candidate,0)
	orderIDs:=make([]string,0)
	seenOrders:=make(map[string]struct{})
	for rows.Next(){
		var item PublicProviderReview
		var orderID string
		var dimensions []byte
		if err=rows.Scan(&orderID,&item.Rating,&item.Text,&dimensions,&item.CreatedAt);err!=nil{rows.Close();return PublicProviderReviewPage{},err}
		if len(dimensions)>0{if err=json.Unmarshal(dimensions,&item.Dimensions);err!=nil{rows.Close();return PublicProviderReviewPage{},err}}
		if item.Dimensions==nil{item.Dimensions=map[string]int{}}
		candidates=append(candidates,candidate{orderID:orderID,item:item})
		if _,ok:=seenOrders[orderID];!ok{seenOrders[orderID]=struct{}{};orderIDs=append(orderIDs,orderID)}
	}
	if err=rows.Err();err!=nil{rows.Close();return PublicProviderReviewPage{},err}
	rows.Close()
	states,err:=s.GetOrderReviewStatesTx(ctx,tx,subject.TenantID,orderIDs)
	if err!=nil{return PublicProviderReviewPage{},err}
	page:=PublicProviderReviewPage{Items:make([]PublicProviderReview,0)}
	var ratingTotal int64
	for _,candidate:=range candidates{
		state,ok:=states[candidate.orderID]
		if !ok||state==OrderLifecycleDisputed||!reviewdomain.IsCompletedOrderState(string(state)){continue}
		page.Summary.Count++
		ratingTotal+=int64(candidate.item.Rating)
		if len(page.Items)<100{page.Items=append(page.Items,candidate.item)}
	}
	if page.Summary.Count>0{
		page.Summary.AverageRating=float64(ratingTotal)/float64(page.Summary.Count)
	}
	if err=tx.Commit(ctx);err!=nil{return PublicProviderReviewPage{},err}
	return page,nil
}


func (s *Store) ListOrderReviewAppeals(ctx context.Context,actor Actor) ([]OrderReviewAppealQueueItem,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleOperator{return nil,ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewAppeal);err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,`
		SELECT a.id,a.review_id,a.appellant_identity_id,a.original_moderator_identity_id,
			a.reason,a.status,a.created_at
		FROM order_review_appeals a
		WHERE a.tenant_id=$1 AND a.status='pending'
		ORDER BY a.created_at,a.id LIMIT 200
	`,actor.TenantID)
	if err!=nil{return nil,err}
	items:=make([]OrderReviewAppealQueueItem,0)
	for rows.Next(){
		var item OrderReviewAppealQueueItem
		if err=rows.Scan(&item.ID,&item.ReviewID,&item.AppellantIdentityID,&item.OriginalModeratorIdentityID,
			&item.Reason,&item.Status,&item.CreatedAt);err!=nil{
			rows.Close();return nil,err
		}
		items=append(items,item)
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return items,nil
}
