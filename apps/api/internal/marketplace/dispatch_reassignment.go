package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const maxDispatchReassignments = 3

var (
	ErrDispatchReassignmentLimit = errors.New("dispatch reassignment limit reached")
	ErrDispatchAssignmentNotReleasable = errors.New("order has no active releasable dispatch assignment")
)

type DispatchAssignmentRelease struct {
	ID string `json:"id"`
	AssignmentID string `json:"assignment_id"`
	BookingID string `json:"booking_id"`
	OrderID string `json:"order_id"`
	ProviderID string `json:"provider_id"`
	Reason string `json:"reason"`
	ReasonDetail string `json:"reason_detail"`
	ReleasedAt time.Time `json:"released_at"`
}

// ReleaseDispatchAssignment is idempotent per assignment. The immutable release
// record, booking release, assignment release and order unassignment share one
// transaction; no refund or financial mutation is performed here.
func (s *Store) ReleaseDispatchAssignment(ctx context.Context, actor Actor, orderID, reason, reasonDetail string) (DispatchAssignmentRelease, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return DispatchAssignmentRelease{}, ErrForbidden
	}
	reason = strings.TrimSpace(reason)
	reasonDetail = strings.TrimSpace(reasonDetail)
	if reason != "timeout" && reason != "cancellation" && reason != "delay" ||
		len(reasonDetail) < 1 || len(reasonDetail) > 500 || strings.TrimSpace(orderID) == "" {
		return DispatchAssignmentRelease{}, ErrDispatchStrategyConfig
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return DispatchAssignmentRelease{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOrderAssign); err != nil {
		return DispatchAssignmentRelease{}, err
	}
	var status string
	var providerID *string
	err = tx.QueryRow(ctx, `
		SELECT status,assigned_provider_id FROM orders
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, orderID, actor.TenantID).Scan(&status,&providerID)
	if errors.Is(err, pgx.ErrNoRows) { return DispatchAssignmentRelease{}, ErrOrderNotFound }
	if err != nil { return DispatchAssignmentRelease{}, err }

	if providerID == nil {
		var existing DispatchAssignmentRelease
		err = tx.QueryRow(ctx, `
			SELECT id,assignment_id,booking_id,order_id,provider_id,reason,reason_detail,released_at
			FROM dispatch_assignment_releases
			WHERE order_id=$1 AND tenant_id=$2
			ORDER BY released_at DESC LIMIT 1
		`, orderID,actor.TenantID).Scan(&existing.ID,&existing.AssignmentID,&existing.BookingID,&existing.OrderID,
			&existing.ProviderID,&existing.Reason,&existing.ReasonDetail,&existing.ReleasedAt)
		if err == nil {
			if err = tx.Commit(ctx); err != nil { return DispatchAssignmentRelease{},err }
			return existing,nil
		}
		if !errors.Is(err,pgx.ErrNoRows) { return DispatchAssignmentRelease{},err }
		return DispatchAssignmentRelease{},ErrDispatchAssignmentNotReleasable
	}
	if status != "accepted" {
		return DispatchAssignmentRelease{},ErrDispatchAssignmentNotReleasable
	}
	var releaseCount int
	if err = tx.QueryRow(ctx,`SELECT count(*) FROM dispatch_assignment_releases WHERE order_id=$1 AND tenant_id=$2`,orderID,actor.TenantID).Scan(&releaseCount);err!=nil {
		return DispatchAssignmentRelease{},err
	}
	if releaseCount >= maxDispatchReassignments { return DispatchAssignmentRelease{},ErrDispatchReassignmentLimit }

	var result DispatchAssignmentRelease
	err = tx.QueryRow(ctx, `
		SELECT a.id,b.id,a.order_id,a.provider_id
		FROM dispatch_assignments a
		JOIN provider_bookings b ON b.order_id=a.order_id AND b.provider_id=a.provider_id AND b.status='booked'
		WHERE a.order_id=$1 AND a.provider_id=$2 AND a.released_at IS NULL
		FOR UPDATE OF a,b
	`, orderID,*providerID).Scan(&result.AssignmentID,&result.BookingID,&result.OrderID,&result.ProviderID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchAssignmentRelease{},ErrDispatchAssignmentNotReleasable }
	if err != nil { return DispatchAssignmentRelease{},err }
	result.ID,err=newID()
	if err!=nil { return DispatchAssignmentRelease{},err }
	result.Reason=reason
	result.ReasonDetail=reasonDetail
	err=tx.QueryRow(ctx, `
		INSERT INTO dispatch_assignment_releases
			(id,assignment_id,booking_id,order_id,tenant_id,provider_id,reason,reason_detail,released_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING released_at
	`,result.ID,result.AssignmentID,result.BookingID,orderID,actor.TenantID,result.ProviderID,
		reason,reasonDetail,actor.SubjectID).Scan(&result.ReleasedAt)
	if err!=nil { return DispatchAssignmentRelease{},err }

	if _,err=tx.Exec(ctx,`UPDATE provider_bookings SET status='cancelled',updated_at=now() WHERE id=$1 AND status='booked'`,result.BookingID);err!=nil {
		return DispatchAssignmentRelease{},err
	}
	if _,err=tx.Exec(ctx,`UPDATE dispatch_assignments SET released_at=$2 WHERE id=$1 AND released_at IS NULL`,result.AssignmentID,result.ReleasedAt);err!=nil {
		return DispatchAssignmentRelease{},err
	}
	if _,err=tx.Exec(ctx,`UPDATE orders SET assigned_provider_id=NULL,updated_at=now() WHERE id=$1 AND tenant_id=$2 AND assigned_provider_id=$3`,orderID,actor.TenantID,result.ProviderID);err!=nil {
		return DispatchAssignmentRelease{},err
	}
	if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,orderID,OrderLifecycleAccepted,OrderLifecycleMatching,"dispatch_assignment_released");err!=nil { return DispatchAssignmentRelease{},err }
	if _,err=tx.Exec(ctx,`
		UPDATE dispatch_offers SET status='superseded',decided_at=now()
		WHERE order_id=$1 AND status IN ('offered','pending')
	`,orderID);err!=nil { return DispatchAssignmentRelease{},err }

	payload,err:=json.Marshal(map[string]any{
		"release_id":result.ID,"assignment_id":result.AssignmentID,"booking_id":result.BookingID,
		"order_id":orderID,"previous_provider_id":result.ProviderID,"reason":reason,
		"reassignment_limit":maxDispatchReassignments,
	})
	if err!=nil { return DispatchAssignmentRelease{},err }
	eventID,err:=newID()
	if err!=nil { return DispatchAssignmentRelease{},err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
		ID:eventID,Type:"dispatch.assignment_released",Version:1,OccurredAt:result.ReleasedAt,
		TenantID:actor.TenantID,Aggregate:outbox.EventAggregate{Type:"dispatch_assignment_release",ID:result.ID},Data:payload,
	});err!=nil { return DispatchAssignmentRelease{},err }
	startedID,err:=newID()
	if err!=nil { return DispatchAssignmentRelease{},err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
		ID:startedID,Type:"order.provider_reassignment_started",Version:1,OccurredAt:result.ReleasedAt,
		TenantID:actor.TenantID,Aggregate:outbox.EventAggregate{Type:"order",ID:orderID},Data:payload,
	});err!=nil { return DispatchAssignmentRelease{},err }
	if err=tx.Commit(ctx);err!=nil { return DispatchAssignmentRelease{},err }
	return result,nil
}
