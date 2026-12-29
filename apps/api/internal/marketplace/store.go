package marketplace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

type Store struct {
	DB *pgxpool.Pool
	TrustRuntime *verification.Runtime
	ConsentService *consent.Service
}

type Order struct {
	ID string `json:"id"`
	CustomerID string `json:"customer_id"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	Status string `json:"status"`
	PriceVersionID *string `json:"price_version_id,omitempty"`
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	CountryCode *string `json:"country_code,omitempty"`
	RegionCode *string `json:"region_code,omitempty"`
	CityCode *string `json:"city_code,omitempty"`
	AreaCode *string `json:"area_code,omitempty"`
}

func newID() (string,error) {
	var b [16]byte
	if _,err:=rand.Read(b[:]); err!=nil { return "",err }
	return hex.EncodeToString(b[:]),nil
}

func (s *Store) CreateOrder(ctx context.Context, customerID, key string, amount int64, currency string) (Order,bool,error) {
	if customerID=="" || key=="" { return Order{},false,errors.New("customer_id and Idempotency-Key are required") }
	if len(key)>200 { return Order{},false,errors.New("Idempotency-Key is too long") }
	if err:=ValidateAmount(amount,currency); err!=nil { return Order{},false,err }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return Order{},false,err }
	defer tx.Rollback(ctx)

	id,err:=newID(); if err!=nil { return Order{},false,err }
	var createdID string
	err=tx.QueryRow(ctx,`
		INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status)
		VALUES($1,$2,$3,$4,$5,'requested')
		ON CONFLICT (customer_id,idempotency_key) DO NOTHING
		RETURNING id
	`,id,customerID,key,amount,currency).Scan(&createdID)
	if errors.Is(err,pgx.ErrNoRows) {
		var existing Order
		err=tx.QueryRow(ctx,`SELECT id,customer_id,amount_minor,currency,status FROM orders WHERE customer_id=$1 AND idempotency_key=$2`,customerID,key).
			Scan(&existing.ID,&existing.CustomerID,&existing.AmountMinor,&existing.Currency,&existing.Status)
		if err!=nil { return Order{},false,err }
		if existing.AmountMinor!=amount || existing.Currency!=currency { return Order{},false,errors.New("idempotency key reused with different request") }
		if err=tx.Commit(ctx); err!=nil { return Order{},false,err }
		return existing,false,nil
	}
	if err!=nil { return Order{},false,err }

	// This is a simulated test ledger, not a payment authorization or escrow.
	var journalID string
	err=tx.QueryRow(ctx,`INSERT INTO ledger_journals(id,idempotency_key,currency,description)
		VALUES($1,$2,$3,'walking-skeleton simulated order hold')
		ON CONFLICT(idempotency_key) DO NOTHING RETURNING id`,id,"order:"+id,currency).Scan(&journalID)
	if err!=nil { return Order{},false,fmt.Errorf("create test ledger journal: %w",err) }
	_,err=tx.Exec(ctx,`INSERT INTO ledger_entries(journal_id,account_code,side,amount_minor)
		VALUES($1,'customer_funds','debit',$2),($1,'provider_payable','credit',$2)`,journalID,amount)
	if err!=nil { return Order{},false,fmt.Errorf("post balanced test ledger: %w",err) }

	payload,_:=json.Marshal(map[string]string{"order_id":id,"status":"requested"})
	_,err=outbox.Append(ctx,tx,"order",id,"order.created",payload)
	if err!=nil { return Order{},false,err }
	if err=tx.Commit(ctx); err!=nil { return Order{},false,err }
	return Order{ID:id,CustomerID:customerID,AmountMinor:amount,Currency:currency,Status:"requested"},true,nil
}

func (s *Store) TransitionOrder(ctx context.Context, id, target string) (Order,error) {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return Order{},err }
	defer tx.Rollback(ctx)
	var current Order
	var tenantID,internalState string
	err=tx.QueryRow(ctx,`SELECT id,customer_id,amount_minor,currency,status,price_version_id,scheduled_at,country_code,region_code,city_code,area_code,COALESCE(tenant_id,''),COALESCE(internal_state,'') FROM orders WHERE id=$1 FOR UPDATE`,id).
		Scan(&current.ID,&current.CustomerID,&current.AmountMinor,&current.Currency,&current.Status,&current.PriceVersionID,&current.ScheduledAt,&current.CountryCode,&current.RegionCode,&current.CityCode,&current.AreaCode,&tenantID,&internalState)
	if err!=nil { return Order{},err }
	if current.Status==target { if err=tx.Commit(ctx); err!=nil{return Order{},err}; return current,nil }
	if !CanTransition(current.Status,target) { return Order{},ErrInvalidTransition }
	// This legacy transition method is only reachable in TestMode. For a
	// tenant-scoped fixture, preserve the internal graph with explicit synthetic
	// dispatch stages; production routes use actor-authenticated commands.
	if target=="accepted" && tenantID!="" {
		systemActor:=Actor{TenantID:tenantID,Role:Role("system")}
		switch OrderLifecycleState(internalState) {
		case OrderLifecycleRequested:
			if err=recordOrderLifecycleTransitionTx(ctx,tx,systemActor,id,OrderLifecycleRequested,OrderLifecycleMatching,"test_mode_dispatch_matching");err!=nil { return Order{},err }
			fallthrough
		case OrderLifecycleMatching:
			if err=recordOrderLifecycleTransitionTx(ctx,tx,systemActor,id,OrderLifecycleMatching,OrderLifecycleOffered,"test_mode_dispatch_offered");err!=nil { return Order{},err }
			fallthrough
		case OrderLifecycleOffered:
			if err=recordOrderLifecycleTransitionTx(ctx,tx,systemActor,id,OrderLifecycleOffered,OrderLifecycleAccepted,"test_mode_dispatch_accepted");err!=nil { return Order{},err }
		case OrderLifecycleAccepted:
			return Order{},ErrStaleOrderLifecycleTransition
		default:
			return Order{},ErrInvalidOrderLifecycleTransition
		}
	}
	_,err=tx.Exec(ctx,`UPDATE orders SET status=$2,updated_at=now() WHERE id=$1`,id,target)
	if err!=nil { return Order{},err }
	payload,_:=json.Marshal(map[string]string{"order_id":id,"from":current.Status,"to":target})
	_,err=outbox.Append(ctx,tx,"order",id,"order.state_changed",payload)
	if err!=nil { return Order{},err }
	current.Status=target
	if err=tx.Commit(ctx); err!=nil { return Order{},err }
	return current,nil
}

func (s *Store) Health(ctx context.Context) error {
	ctx,cancel:=context.WithTimeout(ctx,2*time.Second); defer cancel()
	return s.DB.Ping(ctx)
}

func (s *Store) GetOrderForCustomer(ctx context.Context,orderID,identityID string)(Order,error){
 if strings.TrimSpace(orderID)==""||strings.TrimSpace(identityID)==""{return Order{},ErrOrderNotFound}
 var result Order
 err:=s.DB.QueryRow(ctx,`SELECT id,customer_id,amount_minor,currency,status,price_version_id,scheduled_at,country_code,region_code,city_code,area_code FROM orders WHERE id=$1 AND customer_id=$2`,orderID,identityID).
  Scan(&result.ID,&result.CustomerID,&result.AmountMinor,&result.Currency,&result.Status,&result.PriceVersionID,&result.ScheduledAt,&result.CountryCode,&result.RegionCode,&result.CityCode,&result.AreaCode)
 if errors.Is(err,pgx.ErrNoRows){return Order{},ErrOrderNotFound}
 return result,err
}

func (s *Store) GetOrderAddressSnapshot(ctx context.Context, actor Actor, orderID string) (json.RawMessage, error) {
 if strings.TrimSpace(orderID)=="" || strings.TrimSpace(actor.SubjectID)=="" || strings.TrimSpace(actor.TenantID)=="" {
  return nil, ErrOrderNotFound
 }
 if actor.Role!=RoleCustomer && actor.Role!=RoleProfessional {
  return nil, ErrForbidden
 }
 var snapshot []byte
 err:=s.DB.QueryRow(ctx,`
  SELECT o.order_address_snapshot
  FROM orders o
  WHERE o.id=$1 AND o.tenant_id=$2 AND o.saved_address_id IS NOT NULL
    AND (
      ($3='customer' AND o.customer_id=$4)
      OR
      ($3='professional' AND EXISTS (
        SELECT 1
        FROM provider_profiles p
        JOIN identity_memberships membership
          ON membership.identity_id=p.identity_id
         AND membership.tenant_id=p.tenant_id
         AND membership.role='professional'
         AND membership.status='active'
        WHERE p.id=o.assigned_provider_id
          AND p.identity_id=$4
          AND p.tenant_id=$2
      ))
    )
 `,orderID,actor.TenantID,string(actor.Role),actor.SubjectID).Scan(&snapshot)
 if errors.Is(err,pgx.ErrNoRows) { return nil,ErrOrderNotFound }
 if err!=nil { return nil,err }
 if !json.Valid(snapshot) { return nil,errors.New("stored order address snapshot is invalid") }
 return json.RawMessage(snapshot),nil
}
