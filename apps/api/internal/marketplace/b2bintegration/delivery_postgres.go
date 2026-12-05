package b2bintegration

import (
    "context"
    "crypto/rand"
    "encoding/hex"
    "encoding/json"
    "reflect"
    "errors"
    "strings"
    "strconv"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/jackc/pgx/v5/pgconn"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var ErrDeliveryRepository = errors.New("webhook delivery repository operation failed")

type PostgresDeliveryRepository struct { DB *pgxpool.Pool }

func newDeliveryID() (string,error) {
    var raw [16]byte
    if _,err:=rand.Read(raw[:]);err!=nil{return "",err}
    return hex.EncodeToString(raw[:]),nil
}

func (r PostgresDeliveryRepository) ClaimDue(ctx context.Context, now, leaseUntil time.Time, limit int) ([]Delivery,error) {
    if r.DB==nil||now.IsZero()||!leaseUntil.After(now)||limit<1||limit>500{return nil,ErrDeliveryInvalid}
    leaseDurationMicros:=leaseUntil.Sub(now).Microseconds()
    if leaseDurationMicros<1{return nil,ErrDeliveryInvalid}
    tx,err:=r.DB.BeginTx(ctx,pgx.TxOptions{IsoLevel:pgx.ReadCommitted})
    if err!=nil{return nil,ErrDeliveryRepository}
    defer tx.Rollback(ctx)
    rows,err:=tx.Query(ctx,`
        SELECT d.id,d.tenant_id,d.subscription_id,d.event_id,d.event_type,d.schema_version,
               d.payload,d.attempts_since_replay,d.total_attempts,d.state
        FROM b2b_webhook_deliveries d
        WHERE ((d.state IN ('pending','retry') AND d.next_attempt_at<=clock_timestamp())
            OR (d.state='leased' AND d.lease_expires_at<=clock_timestamp()))
        ORDER BY d.next_attempt_at,d.created_at,d.id
        LIMIT $1
        FOR UPDATE OF d SKIP LOCKED
    `,limit)
    if err!=nil{return nil,ErrDeliveryRepository}
    claimed:=make([]Delivery,0,limit)
    for rows.Next(){
        var d Delivery
        if err=rows.Scan(&d.ID,&d.TenantID,&d.SubscriptionID,&d.EventID,&d.EventType,&d.SchemaVersion,&d.Payload,&d.Attempts,&d.TotalAttempts,&d.State);err!=nil{rows.Close();return nil,ErrDeliveryRepository}
        claimed=append(claimed,d)
    }
    rowsErr:=rows.Err();rows.Close()
    if rowsErr!=nil{return nil,ErrDeliveryRepository}
    for i:=range claimed {
        token,tokenErr:=newDeliveryID()
        if tokenErr!=nil{return nil,ErrDeliveryRepository}
        tag,updateErr:=tx.Exec(ctx,`
            UPDATE b2b_webhook_deliveries
            SET state='leased',
                lease_token=$1,
                lease_expires_at=clock_timestamp()+($2::bigint * interval '1 microsecond'),
                updated_at=clock_timestamp()
            WHERE tenant_id=$3 AND id=$4
        `,token,leaseDurationMicros,claimed[i].TenantID,claimed[i].ID)
        if updateErr!=nil||tag.RowsAffected()!=1{return nil,ErrDeliveryRepository}
        claimed[i].LeaseToken=token
        claimed[i].State="leased"
    }
    if err=tx.Commit(ctx);err!=nil{return nil,ErrDeliveryRepository}
    return claimed,nil
}

func (r PostgresDeliveryRepository) GetSubscription(ctx context.Context,tenantID,id string)(Subscription,error){
    var s Subscription
    if r.DB==nil{return s,ErrDeliveryRepository}
    err:=r.DB.QueryRow(ctx,`
        SELECT id,tenant_id,endpoint,active,revoked_at
        FROM b2b_webhook_subscriptions WHERE tenant_id=$1 AND id=$2
    `,tenantID,id).Scan(&s.ID,&s.TenantID,&s.Endpoint,&s.Active,&s.RevokedAt)
    if errors.Is(err,pgx.ErrNoRows){return Subscription{},ErrDeliveryInvalid}
    if err!=nil{return Subscription{},ErrDeliveryRepository}
    return s,nil
}

func (r PostgresDeliveryRepository) MarkDelivered(ctx context.Context,d Delivery,a Attempt)error{
    return r.transition(ctx,d,a,"delivered",nil)
}
func (r PostgresDeliveryRepository) ScheduleRetry(ctx context.Context,d Delivery,a Attempt,next time.Time)error{
    if next.IsZero(){return ErrDeliveryInvalid}
    return r.transition(ctx,d,a,"retry",&next)
}
func (r PostgresDeliveryRepository) MarkDeadLetter(ctx context.Context,d Delivery,a Attempt)error{
    return r.transition(ctx,d,a,"dead_letter",nil)
}
func (r PostgresDeliveryRepository) MarkStopped(ctx context.Context,d Delivery,a Attempt)error{
    return r.transition(ctx,d,a,"stopped",nil)
}

func (r PostgresDeliveryRepository) transition(ctx context.Context,d Delivery,a Attempt,state string,next *time.Time)error{
    if r.DB==nil||d.ID==""||d.TenantID==""||d.LeaseToken==""||a.Number<1||a.StartedAt.IsZero()||a.FinishedAt.IsZero()||strings.TrimSpace(a.Category)==""||len(a.Category)>80||len(a.SecretVersion)>120 {
        return ErrDeliveryInvalid
    }
    tx,err:=r.DB.BeginTx(ctx,pgx.TxOptions{})
    if err!=nil{return ErrDeliveryRepository}
    defer tx.Rollback(ctx)
    var currentLease string
    var attemptsSinceReplay,totalAttempts int
    err=tx.QueryRow(ctx,"SELECT lease_token,attempts_since_replay,total_attempts FROM b2b_webhook_deliveries WHERE tenant_id=$1 AND id=$2 AND state='leased' AND lease_expires_at>clock_timestamp() FOR UPDATE",d.TenantID,d.ID).Scan(&currentLease,&attemptsSinceReplay,&totalAttempts)
    if err!=nil||currentLease==""||currentLease!=d.LeaseToken||a.Number!=totalAttempts+1{return ErrDeliveryInvalid}
    attemptID,idErr:=newDeliveryID()
    if idErr!=nil{return ErrDeliveryRepository}
    _,err=tx.Exec(ctx,`
        INSERT INTO b2b_webhook_delivery_attempts
            (id,tenant_id,delivery_id,attempt_number,started_at,finished_at,http_status,category,secret_version)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
    `,attemptID,d.TenantID,d.ID,a.Number,a.StartedAt,a.FinishedAt,a.HTTPStatus,a.Category,a.SecretVersion)
    if err!=nil{return ErrDeliveryRepository}
    var tag pgconn.CommandTag
    if state=="retry" {
        tag,err=tx.Exec(ctx,`
            UPDATE b2b_webhook_deliveries
            SET state='retry',attempts_since_replay=$1,total_attempts=$2,next_attempt_at=$3,lease_token=NULL,lease_expires_at=NULL,updated_at=clock_timestamp()
            WHERE tenant_id=$4 AND id=$5 AND lease_token=$6 AND lease_expires_at>clock_timestamp()
        `,attemptsSinceReplay+1,a.Number,*next,d.TenantID,d.ID,d.LeaseToken)
    } else {
        tag,err=tx.Exec(ctx,`
            UPDATE b2b_webhook_deliveries
            SET state=$1,attempts_since_replay=$2,total_attempts=$3,lease_token=NULL,lease_expires_at=NULL,updated_at=clock_timestamp()
            WHERE tenant_id=$4 AND id=$5 AND lease_token=$6 AND lease_expires_at>clock_timestamp()
        `,state,attemptsSinceReplay+1,a.Number,d.TenantID,d.ID,d.LeaseToken)
    }
    if err!=nil||tag.RowsAffected()!=1{return ErrDeliveryRepository}
    if err=tx.Commit(ctx);err!=nil{return ErrDeliveryRepository}
    return nil
}

func (r PostgresDeliveryRepository) GetDelivery(ctx context.Context,tenantID,id string)(Delivery,error){
    var d Delivery
    if r.DB==nil{return d,ErrDeliveryRepository}
    err:=r.DB.QueryRow(ctx,`
        SELECT id,tenant_id,subscription_id,event_id,event_type,schema_version,payload,attempts_since_replay,total_attempts,state,created_at
        FROM b2b_webhook_deliveries WHERE tenant_id=$1 AND id=$2
    `,tenantID,id).Scan(&d.ID,&d.TenantID,&d.SubscriptionID,&d.EventID,&d.EventType,&d.SchemaVersion,&d.Payload,&d.Attempts,&d.TotalAttempts,&d.State,&d.CreatedAt)
    if errors.Is(err,pgx.ErrNoRows){return Delivery{},ErrDeliveryInvalid}
    if err!=nil{return Delivery{},ErrDeliveryRepository}
    return d,nil
}

func (r PostgresDeliveryRepository) ListAttempts(ctx context.Context,tenantID,id string,limit int)([]Attempt,error){
    if r.DB==nil||tenantID==""||id==""{return nil,ErrDeliveryInvalid}
    if limit<1||limit>100{limit=100}
    rows,err:=r.DB.Query(ctx,`
        SELECT attempt_number,started_at,finished_at,http_status,category,secret_version
        FROM b2b_webhook_delivery_attempts
        WHERE tenant_id=$1 AND delivery_id=$2
        ORDER BY attempt_number DESC LIMIT $3
    `,tenantID,id,limit)
    if err!=nil{return nil,ErrDeliveryRepository}
    defer rows.Close()
    out:=make([]Attempt,0,limit)
    for rows.Next(){
        var a Attempt
        if err=rows.Scan(&a.Number,&a.StartedAt,&a.FinishedAt,&a.HTTPStatus,&a.Category,&a.SecretVersion);err!=nil{return nil,ErrDeliveryRepository}
        out=append(out,a)
    }
    if err=rows.Err();err!=nil{return nil,ErrDeliveryRepository}
    return out,nil
}

func (r PostgresDeliveryRepository) Replay(ctx context.Context,tenantID,actorID,id,reason string,now time.Time)error{
    if r.DB==nil||tenantID==""||actorID==""||id==""||strings.TrimSpace(reason)==""||len(reason)>500||now.IsZero(){return ErrDeliveryInvalid}
    tx,err:=r.DB.BeginTx(ctx,pgx.TxOptions{})
    if err!=nil{return ErrDeliveryRepository}
    defer tx.Rollback(ctx)
    var state string
    var subscriptionActive bool
    var subscriptionRevokedAt *time.Time
    err=tx.QueryRow(ctx,`
        SELECT d.state,s.active,s.revoked_at
        FROM b2b_webhook_deliveries d
        JOIN b2b_webhook_subscriptions s ON s.id=d.subscription_id AND s.tenant_id=d.tenant_id
        WHERE d.tenant_id=$1 AND d.id=$2
        FOR UPDATE OF d,s
    `,tenantID,id).Scan(&state,&subscriptionActive,&subscriptionRevokedAt)
    if errors.Is(err,pgx.ErrNoRows){return ErrDeliveryInvalid}
    if err!=nil||state!="dead_letter"||!subscriptionActive||subscriptionRevokedAt!=nil{return ErrDeliveryInvalid}
    var canManage bool
    err=tx.QueryRow(ctx,`
        SELECT EXISTS(
            SELECT 1 FROM operator_action_grants g
            JOIN identity_memberships im ON im.identity_id=g.identity_id AND im.tenant_id=g.tenant_id
            WHERE g.tenant_id=$1 AND g.identity_id=$2
              AND g.action='b2b:webhooks:manage' AND g.revoked_at IS NULL
              AND im.role='operator' AND im.status='active'
        )
    `,tenantID,actorID).Scan(&canManage)
    if err!=nil||!canManage{return ErrAccessDenied}
    tag,err:=tx.Exec(ctx,`
        UPDATE b2b_webhook_deliveries
        SET state='pending',attempts_since_replay=0,next_attempt_at=$1,lease_token=NULL,lease_expires_at=NULL,updated_at=$1
        WHERE tenant_id=$2 AND id=$3 AND state='dead_letter'
    `,now,tenantID,id)
    if err!=nil||tag.RowsAffected()!=1{return ErrDeliveryRepository}
    auditID,idErr:=newDeliveryID()
    if idErr!=nil{return ErrDeliveryRepository}
    if _,err=tx.Exec(ctx,`
        INSERT INTO b2b_webhook_delivery_replay_events(id,tenant_id,delivery_id,actor_identity_id,reason,created_at)
        VALUES($1,$2,$3,$4,$5,$6)
    `,auditID,tenantID,id,actorID,strings.TrimSpace(reason),now);err!=nil{return ErrDeliveryRepository}
    if err=tx.Commit(ctx);err!=nil{return ErrDeliveryRepository}
    return nil
}

type PostgresEventClaimStore struct { DB *pgxpool.Pool }

func (s PostgresEventClaimStore) Claim(ctx context.Context,tenantID,eventID string,expiresAt time.Time)(bool,error){
    if s.DB==nil||strings.TrimSpace(tenantID)==""||!validEventID(eventID)||expiresAt.IsZero(){return false,ErrInvalidWebhook}
    tag,err:=s.DB.Exec(ctx,`
        INSERT INTO b2b_webhook_receiver_event_claims(tenant_id,event_id,expires_at)
        VALUES($1,$2,$3)
        ON CONFLICT(tenant_id,event_id) DO UPDATE
        SET expires_at=EXCLUDED.expires_at,created_at=clock_timestamp()
        WHERE b2b_webhook_receiver_event_claims.expires_at<=clock_timestamp()
    `,tenantID,eventID,expiresAt.UTC())
    if err!=nil{return false,ErrDeliveryRepository}
    return tag.RowsAffected()==1,nil
}

var _ DeliveryRepository = PostgresDeliveryRepository{}
var _ EventClaimStore = PostgresEventClaimStore{}


// EnqueueCanonicalEvent transactionally fans one already-validated canonical
// tenant event to every currently active subscription. The unique tenant,
// subscription and event key makes outbox retries idempotent.
func (r PostgresDeliveryRepository) EnqueueCanonicalEvent(ctx context.Context, event outbox.DomainEvent, payload []byte) error {
	if r.DB == nil || outbox.ValidateDomainEvent(event) != nil || len(payload) == 0 ||
		len(payload) > maxDeliveryPayload || !json.Valid(payload) {
		return ErrDeliveryInvalid
	}
	var parsed outbox.DomainEvent
	if json.Unmarshal(payload, &parsed) != nil || parsed.ID != event.ID || parsed.Type != event.Type ||
		parsed.Version != event.Version || parsed.TenantID != event.TenantID ||
		parsed.Aggregate != event.Aggregate || !parsed.OccurredAt.Equal(event.OccurredAt) ||
		parsed.CorrelationID != event.CorrelationID || parsed.CausationID != event.CausationID ||
		!reflect.DeepEqual(parsed.Metadata,event.Metadata) || string(parsed.Data) != string(event.Data) {
		return ErrDeliveryInvalid
	}
	tx, err := r.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil { return ErrDeliveryRepository }
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT id,tenant_id,endpoint,active,revoked_at
		FROM b2b_webhook_subscriptions
		WHERE tenant_id=$1 AND active=true AND revoked_at IS NULL
		ORDER BY id
		LIMIT 501
		FOR SHARE
	`, event.TenantID)
	if err != nil { return ErrDeliveryRepository }
	subscriptions := make([]Subscription, 0)
	for rows.Next() {
		var sub Subscription
		if err = rows.Scan(&sub.ID,&sub.TenantID,&sub.Endpoint,&sub.Active,&sub.RevokedAt); err != nil {
			rows.Close(); return ErrDeliveryRepository
		}
		subscriptions = append(subscriptions,sub)
	}
	if err = rows.Err(); err != nil { rows.Close(); return ErrDeliveryRepository }
	rows.Close()
	if len(subscriptions) > 500 { return ErrDeliveryInvalid }

	schemaVersion := strconv.Itoa(event.Version)
	for _, sub := range subscriptions {
		id, idErr := newDeliveryID()
		if idErr != nil { return ErrDeliveryRepository }
		tag, insertErr := tx.Exec(ctx, `
			INSERT INTO b2b_webhook_deliveries
				(id,tenant_id,subscription_id,event_id,event_type,schema_version,payload,state)
			VALUES($1,$2,$3,$4,$5,$6,$7,'pending')
			ON CONFLICT (tenant_id,subscription_id,event_id) DO NOTHING
		`, id, event.TenantID, sub.ID, event.ID, event.Type, schemaVersion, payload)
		if insertErr != nil { return ErrDeliveryRepository }
		if tag.RowsAffected() == 0 {
			var existingType, existingVersion string
			var existingPayload []byte
			if err = tx.QueryRow(ctx, `
				SELECT event_type,schema_version,payload
				FROM b2b_webhook_deliveries
				WHERE tenant_id=$1 AND subscription_id=$2 AND event_id=$3
				FOR SHARE
			`, event.TenantID, sub.ID, event.ID).Scan(&existingType,&existingVersion,&existingPayload); err != nil {
				return ErrDeliveryRepository
			}
			if existingType != event.Type || existingVersion != schemaVersion || string(existingPayload) != string(payload) {
				return ErrDeliveryInvalid
			}
		}
	}
	if err = tx.Commit(ctx); err != nil { return ErrDeliveryRepository }
	return nil
}

type DeliveryStateCounts struct {
	Due int64
	Leased int64
	Delivered int64
	Retry int64
	DeadLetter int64
	Stopped int64
}

func (r PostgresDeliveryRepository) CountStates(ctx context.Context) (DeliveryStateCounts, error) {
	var counts DeliveryStateCounts
	if r.DB == nil { return counts, ErrDeliveryRepository }
	err := r.DB.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE state IN ('pending','retry') AND next_attempt_at<=clock_timestamp()),
			count(*) FILTER (WHERE state='leased'),
			count(*) FILTER (WHERE state='delivered'),
			count(*) FILTER (WHERE state='retry'),
			count(*) FILTER (WHERE state='dead_letter'),
			count(*) FILTER (WHERE state='stopped')
		FROM b2b_webhook_deliveries
	`).Scan(&counts.Due,&counts.Leased,&counts.Delivered,&counts.Retry,&counts.DeadLetter,&counts.Stopped)
	if err != nil { return DeliveryStateCounts{}, ErrDeliveryRepository }
	return counts,nil
}
