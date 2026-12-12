package b2bintegration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxDeliveryPayload = 256 * 1024
var (
	ErrDuplicateWebhook = errors.New("webhook event already claimed")
	ErrDeliveryInvalid = errors.New("webhook delivery is invalid")
)

type Subscription struct {
	ID string
	TenantID string
	Endpoint string
	Active bool
	RevokedAt *time.Time
}

type Delivery struct {
	ID string
	TenantID string
	SubscriptionID string
	EventID string
	EventType string
	SchemaVersion string
	Payload []byte
	Attempts int // attempts in the current replay generation
	TotalAttempts int // lifetime attempt number; never reset by replay
	State string
	LeaseToken string
	CreatedAt time.Time
}

type Secret struct {
	Version string
	Value []byte
}

type Attempt struct {
	Number int
	StartedAt time.Time
	FinishedAt time.Time
	HTTPStatus int
	Category string
	SecretVersion string
}

type DeliveryRepository interface {
	// ClaimDue must use a transaction and SKIP LOCKED, persist a lease token and
	// return due, non-terminal deliveries; the worker rechecks subscription state
	// and marks revoked subscriptions stopped rather than leaving them queued.
	ClaimDue(context.Context,time.Time,time.Time,int)([]Delivery,error)
	GetSubscription(context.Context,string,string)(Subscription,error)
	MarkDelivered(context.Context,Delivery,Attempt) error
	ScheduleRetry(context.Context,Delivery,Attempt,time.Time) error
	MarkDeadLetter(context.Context,Delivery,Attempt) error
	MarkStopped(context.Context,Delivery,Attempt) error
	GetDelivery(context.Context,string,string)(Delivery,error)
	ListAttempts(context.Context,string,string,int)([]Attempt,error)
	// Replay changes only delivery state/attempt scheduling and appends an audit;
	// it must preserve the original EventID, payload and subscription binding.
	Replay(context.Context,string,string,string,string,time.Time) error
}

type SecretResolver interface {
	Current(context.Context,string)(Secret,error)
}

type DeliveryWorkerConfig struct {
	BatchSize int
	MaxAttempts int
	Lease time.Duration
	Timeout time.Duration
	BaseBackoff time.Duration
	MaxBackoff time.Duration
	Now func()time.Time
	Jitter func(time.Duration)time.Duration
}

type EndpointPolicy interface { Validate(context.Context, url.URL) error }
type PayloadValidator interface { Validate(context.Context,string,string,[]byte) error }

type DeliveryWorker struct {
	Repository DeliveryRepository
	Secrets SecretResolver
	Endpoints EndpointPolicy
	Payloads PayloadValidator
	Client *http.Client
	Config DeliveryWorkerConfig
}

type DeliveryResult struct { Claimed,Delivered,Retried,DeadLettered,Stopped int }

func (w DeliveryWorker) RunOnce(ctx context.Context)(DeliveryResult,error){
	var result DeliveryResult
	if w.Repository==nil || w.Secrets==nil || w.Endpoints==nil || w.Payloads==nil || w.Client==nil || w.Config.BatchSize<1 ||
		w.Config.BatchSize>500 || w.Config.MaxAttempts<1 || w.Config.MaxAttempts>25 ||
		w.Config.Lease<=0 || w.Config.Timeout<=0 || w.Config.BaseBackoff<=0 ||
		w.Config.MaxBackoff<w.Config.BaseBackoff {
		return result,ErrDeliveryInvalid
	}
	now:=w.Config.Now
	if now==nil { now=time.Now }
	started:=now().UTC()
	rows,err:=w.Repository.ClaimDue(ctx,started,started.Add(w.Config.Lease),w.Config.BatchSize)
	if err!=nil{return result,fmt.Errorf("claim webhook deliveries: %w",err)}
	result.Claimed=len(rows)
	for _,delivery:=range rows {
		if !validDelivery(delivery) {
			attempt:=Attempt{Number:delivery.TotalAttempts+1,StartedAt:started,FinishedAt:now().UTC(),Category:"invalid_delivery"}
			if err:=w.Repository.MarkDeadLetter(ctx,delivery,attempt);err!=nil{return result,err}
			result.DeadLettered++;continue
		}
		var payloadErr error
		if validator,ok:=w.Payloads.(interface{ ValidateDelivery(context.Context,Delivery) error });ok {
			payloadErr=validator.ValidateDelivery(ctx,delivery)
		} else {
			payloadErr=w.Payloads.Validate(ctx,delivery.EventType,delivery.SchemaVersion,delivery.Payload)
		}
		if payloadErr!=nil{
			attempt:=Attempt{Number:delivery.TotalAttempts+1,StartedAt:started,FinishedAt:now().UTC(),Category:"invalid_payload"}
			if err:=w.Repository.MarkDeadLetter(ctx,delivery,attempt);err!=nil{return result,err}
			result.DeadLettered++;continue
		}
		subscription,err:=w.Repository.GetSubscription(ctx,delivery.TenantID,delivery.SubscriptionID)
		if err!=nil || !subscription.Active || subscription.RevokedAt!=nil || subscription.TenantID!=delivery.TenantID {
			attempt:=Attempt{Number:delivery.TotalAttempts+1,StartedAt:started,FinishedAt:now().UTC(),Category:"subscription_revoked"}
			if markErr:=w.Repository.MarkStopped(ctx,delivery,attempt);markErr!=nil{return result,markErr}
			result.Stopped++;continue
		}
		secret,err:=w.Secrets.Current(ctx,subscription.ID)
		if err!=nil || len(secret.Value)<minimumPepperBytes || strings.TrimSpace(secret.Version)=="" {
			zeroSecret(secret.Value)
			attempt:=Attempt{Number:delivery.TotalAttempts+1,StartedAt:started,FinishedAt:now().UTC(),Category:"secret_unavailable"}
			if err:=w.recordFailure(ctx,delivery,attempt,now,&result);err!=nil{return result,err}
			continue
		}
		subscription,err=w.Repository.GetSubscription(ctx,delivery.TenantID,delivery.SubscriptionID)
		if err!=nil || !subscription.Active || subscription.RevokedAt!=nil || subscription.TenantID!=delivery.TenantID {
			zeroSecret(secret.Value)
			attempt:=Attempt{Number:delivery.TotalAttempts+1,StartedAt:started,FinishedAt:now().UTC(),Category:"subscription_revoked"}
			if markErr:=w.Repository.MarkStopped(ctx,delivery,attempt);markErr!=nil{return result,markErr}
			result.Stopped++;continue
		}
		attempt:=Attempt{Number:delivery.TotalAttempts+1,StartedAt:now().UTC(),SecretVersion:secret.Version}
		status,category,sendErr:=w.send(ctx,subscription,delivery,secret,now().UTC())
		zeroSecret(secret.Value)
		attempt.HTTPStatus=status
		attempt.Category=category
		attempt.FinishedAt=now().UTC()
		if sendErr==nil {
			if err:=w.Repository.MarkDelivered(ctx,delivery,attempt);err!=nil{return result,fmt.Errorf("persist webhook delivery: %w",err)}
			result.Delivered++;continue
		}
		if category=="permanent_failure" {
			if err:=w.Repository.MarkDeadLetter(ctx,delivery,attempt);err!=nil{return result,err}
			result.DeadLettered++;continue
		}
		if err:=w.recordFailure(ctx,delivery,attempt,now,&result);err!=nil{return result,err}
	}
	return result,nil
}

func (w DeliveryWorker) send(ctx context.Context,sub Subscription,d Delivery,secret Secret,at time.Time)(int,string,error){
	u,err:=url.Parse(sub.Endpoint)
	if err!=nil || u.Scheme!="https" || u.Host=="" || u.User!=nil || u.Fragment!="" || u.RawQuery!="" {
		return 0,"permanent_failure",ErrDeliveryInvalid
	}
	if err:=w.Endpoints.Validate(ctx,*u);err!=nil {
		if errors.Is(err,ErrEndpointResolution) || errors.Is(err,context.Canceled) || errors.Is(err,context.DeadlineExceeded) { return 0,"transient_failure",errors.New("webhook endpoint validation unavailable") }
		return 0,"permanent_failure",ErrDeliveryInvalid
	}
	signature,err:=SignWebhook(secret.Value,at,d.EventID,d.Payload)
	if err!=nil{return 0,"permanent_failure",err}
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,u.String(),bytes.NewReader(d.Payload))
	if err!=nil{return 0,"permanent_failure",err}
	req.Header.Set("Content-Type","application/json")
	req.Header.Set("User-Agent","ai-service-marketplace-webhooks/1")
	req.Header.Set("X-Marketplace-Event-ID",d.EventID)
	req.Header.Set("X-Marketplace-Event-Type",d.EventType)
	req.Header.Set("X-Marketplace-Schema-Version",d.SchemaVersion)
	req.Header.Set("X-Marketplace-Timestamp",at.UTC().Format(time.RFC3339))
	req.Header.Set("X-Marketplace-Signature",signature)
	client:=*w.Client
	client.Timeout=w.Config.Timeout
	client.CheckRedirect=func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}
	response,err:=client.Do(req)
	if err!=nil{return 0,"transient_failure",errors.New("webhook receiver unavailable")}
	defer response.Body.Close()
	_,_ = io.CopyN(io.Discard,response.Body,4096)
	if response.StatusCode>=200 && response.StatusCode<300{return response.StatusCode,"delivered",nil}
	if response.StatusCode==408 || response.StatusCode==425 || response.StatusCode==429 || response.StatusCode>=500 {
		return response.StatusCode,"transient_failure",fmt.Errorf("receiver status %d",response.StatusCode)
	}
	return response.StatusCode,"permanent_failure",fmt.Errorf("receiver status %d",response.StatusCode)
}

func (w DeliveryWorker) recordFailure(ctx context.Context,d Delivery,a Attempt,now func()time.Time,result *DeliveryResult)error{
	if d.Attempts+1>=w.Config.MaxAttempts {
		if err:=w.Repository.MarkDeadLetter(ctx,d,a);err!=nil{return err}
		result.DeadLettered++;return nil
	}
	next:=now().UTC().Add(w.backoff(d.Attempts+1))
	if err:=w.Repository.ScheduleRetry(ctx,d,a,next);err!=nil{return fmt.Errorf("schedule webhook retry: %w",err)}
	result.Retried++;return nil
}

func (w DeliveryWorker) backoff(attempt int)time.Duration{
	delay:=w.Config.BaseBackoff
	for i:=1;i<attempt && delay<w.Config.MaxBackoff;i++ {
		if delay>w.Config.MaxBackoff/2 {delay=w.Config.MaxBackoff;break}
		delay*=2
	}
	if delay>w.Config.MaxBackoff {delay=w.Config.MaxBackoff}
	jitter:=w.Config.Jitter
	if jitter==nil {jitter=randomJitter}
	out:=jitter(delay)
	if out<0 {return 0}
	if out>w.Config.MaxBackoff {return w.Config.MaxBackoff}
	return out
}

func randomJitter(delay time.Duration)time.Duration{
	var raw [8]byte
	if _,err:=rand.Read(raw[:]);err!=nil{return delay}
	fraction:=binary.LittleEndian.Uint64(raw[:])%401
	// Bounded deterministic range of 0.8x–1.2x. Scale by quotient and
	// remainder to avoid overflowing time.Duration near its maximum.
	factor:=int64(800+fraction)
	d:=int64(delay)
	max:=int64(1<<63-1)
	if factor>1000 && d>max/factor*1000 { return time.Duration(max) }
	scaled:=(d/1000)*factor+(d%1000)*factor/1000
	if scaled>max { return time.Duration(max) }
	return time.Duration(scaled)
}

func validDelivery(d Delivery)bool{
	return strings.TrimSpace(d.ID)!="" && strings.TrimSpace(d.TenantID)!="" &&
		strings.TrimSpace(d.SubscriptionID)!="" && validEventID(d.EventID) &&
		strings.TrimSpace(d.EventType)!="" && strings.TrimSpace(d.SchemaVersion)!="" &&
		len(d.Payload)>0 && len(d.Payload)<=maxDeliveryPayload && json.Valid(d.Payload) &&
		strings.TrimSpace(d.LeaseToken)!="" && d.State=="leased" && d.Attempts>=0 && d.TotalAttempts>=0
}

func zeroSecret(secret []byte){for i:=range secret{secret[i]=0}}

type OperatorGrantChecker interface {
	HasGrant(context.Context,string,string,string)(bool,error)
}

type DeliveryAdmin struct { Repository DeliveryRepository; Grants OperatorGrantChecker }

type DeliverySummary struct { ID string; TenantID string; SubscriptionID string; EventID string; EventType string; SchemaVersion string; Attempts int; State string; CreatedAt time.Time }

func (a DeliveryAdmin) Inspect(ctx context.Context,tenantID,actorID,deliveryID string)(DeliverySummary,[]Attempt,error){
	if a.Repository==nil || a.Grants==nil || !adminScopeValid(tenantID,actorID,deliveryID){return DeliverySummary{},nil,ErrAccessDenied}
	ok,err:=a.Grants.HasGrant(ctx,tenantID,actorID,"b2b:webhooks:read")
	if err!=nil || !ok{return DeliverySummary{},nil,ErrAccessDenied}
	d,err:=a.Repository.GetDelivery(ctx,tenantID,deliveryID);if err!=nil{return DeliverySummary{},nil,err}
	attempts,err:=a.Repository.ListAttempts(ctx,tenantID,deliveryID,100)
	return DeliverySummary{ID:d.ID,TenantID:d.TenantID,SubscriptionID:d.SubscriptionID,EventID:d.EventID,EventType:d.EventType,SchemaVersion:d.SchemaVersion,Attempts:d.TotalAttempts,State:d.State,CreatedAt:d.CreatedAt},attempts,err
}

func (a DeliveryAdmin) Replay(ctx context.Context,tenantID,actorID,deliveryID,reason string,now time.Time)error{
	if a.Repository==nil || a.Grants==nil || !adminScopeValid(tenantID,actorID,deliveryID) || strings.TrimSpace(reason)=="" || len(reason)>500 || now.IsZero(){return ErrAccessDenied}
	ok,err:=a.Grants.HasGrant(ctx,tenantID,actorID,"b2b:webhooks:manage")
	if err!=nil || !ok{return ErrAccessDenied}
	return a.Repository.Replay(ctx,tenantID,actorID,deliveryID,strings.TrimSpace(reason),now.UTC())
}

func adminScopeValid(tenantID,actorID,deliveryID string)bool{
	return strings.TrimSpace(tenantID)!="" && strings.TrimSpace(actorID)!="" && strings.TrimSpace(deliveryID)!=""
}

type EventClaimStore interface {
	Claim(context.Context,string,string,time.Time)(bool,error)
}

// VerifyAndClaimReceiverEvent verifies the exact signed bytes and durably claims
// the tenant/event ID before a receiver performs any side effect.
func VerifyAndClaimReceiverEvent(ctx context.Context,store EventClaimStore,tenantID string,secret []byte,timestamp time.Time,eventID string,body []byte,signature string,now time.Time,maxSkew time.Duration,expiresAt time.Time)error{
	if store==nil || strings.TrimSpace(tenantID)=="" || maxSkew<=0 ||
		!expiresAt.After(now.Add(maxSkew)) || !expiresAt.After(timestamp.Add(maxSkew)) {return ErrInvalidWebhook}
	if err:=VerifyWebhook(secret,timestamp,eventID,body,signature,now,maxSkew);err!=nil{return err}
	claimed,err:=store.Claim(ctx,tenantID,eventID,expiresAt.UTC())
	if err!=nil{return fmt.Errorf("claim webhook event: %w",err)}
	if !claimed{return ErrDuplicateWebhook}
	return nil
}
