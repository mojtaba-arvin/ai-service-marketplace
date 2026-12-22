package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrSupportTeamNotFound = errors.New("support team not found")
	ErrSupportTeamNameExists = errors.New("active support team name already exists")
	ErrSupportTeamMemberExists = errors.New("support team member already exists")
	ErrSupportTeamMemberNotFound = errors.New("active support team member not found")
)

func authorizeSupportTeamManageTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if actor.Role != RoleSupport || actor.SubjectID == "" || actor.TenantID == "" {
		return ErrForbidden
	}
	var identityID string
	err := tx.QueryRow(ctx, `
		SELECT agent.identity_id
		FROM support_agents agent
		JOIN identity_memberships role_membership
		  ON role_membership.tenant_id=agent.tenant_id AND role_membership.identity_id=agent.identity_id AND role_membership.role='support' AND role_membership.status='active'
		JOIN support_agent_action_grants grant_row
		  ON grant_row.tenant_id=agent.tenant_id AND grant_row.identity_id=agent.identity_id
		WHERE agent.tenant_id=$1 AND agent.identity_id=$2 AND agent.active=true
		  AND grant_row.action=$3 AND grant_row.revoked_at IS NULL
		FOR SHARE OF agent,role_membership,grant_row
	`, actor.TenantID, actor.SubjectID, string(ActionSupportTeamManage)).Scan(&identityID)
	if errors.Is(err, pgx.ErrNoRows) { return ErrForbidden }
	return err
}

func validateSupportTeamName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return "", ErrSupportTeamInvalid
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrSupportTeamInvalid
		}
	}
	return name, nil
}

func validateSupportTeamReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return "", ErrSupportTeamInvalid
	}
	return reason, nil
}

func scanSupportTeam(row pgx.Row) (SupportTeam, error) {
	var team SupportTeam
	err := row.Scan(&team.ID,&team.TenantID,&team.Name,&team.Status,&team.Version,
		&team.CreatedByIdentityID,&team.UpdatedByIdentityID,&team.ArchivedByIdentityID,
		&team.ArchiveReason,&team.CreatedAt,&team.UpdatedAt,&team.ArchivedAt)
	return team,err
}

const supportTeamColumns = `id,tenant_id,name,status,version,created_by_identity_id,
	updated_by_identity_id,archived_by_identity_id,archive_reason,created_at,updated_at,archived_at`

func appendSupportTeamEvent(ctx context.Context, tx pgx.Tx, tenantID, teamID, actorID, targetID, membershipID, eventType, reason string, before, after any) error {
	beforeJSON, err := json.Marshal(before)
	if err != nil { return err }
	afterJSON, err := json.Marshal(after)
	if err != nil { return err }
	_, err = tx.Exec(ctx, `
		INSERT INTO support_team_events
			(tenant_id,team_id,membership_id,actor_identity_id,target_identity_id,event_type,reason,before_state,after_state)
		VALUES($1,$2,NULLIF($3,''),$4,NULLIF($5,''),$6,$7,$8::jsonb,$9::jsonb)
	`, tenantID,teamID,membershipID,actorID,targetID,eventType,reason,beforeJSON,afterJSON)
	return err
}

func (s *Store) CreateSupportTeam(ctx context.Context, actor Actor, name, reason string) (SupportTeam, error) {
	name, err := validateSupportTeamName(name)
	if err != nil { return SupportTeam{}, err }
	reason, err = validateSupportTeamReason(reason)
	if err != nil { return SupportTeam{}, err }
	tx, err := s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err != nil { return SupportTeam{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeSupportTeamManageTx(ctx,tx,actor); err != nil { return SupportTeam{}, err }
	id, err := newID()
	if err != nil { return SupportTeam{}, err }
	team, err := scanSupportTeam(tx.QueryRow(ctx,`
		INSERT INTO support_teams(id,tenant_id,name,created_by_identity_id,updated_by_identity_id)
		VALUES($1,$2,$3,$4,$4)
		RETURNING `+supportTeamColumns,id,actor.TenantID,name,actor.SubjectID))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err,&pgErr) && pgErr.Code=="23505" { return SupportTeam{},ErrSupportTeamNameExists }
		return SupportTeam{},err
	}
	if err=appendSupportTeamEvent(ctx,tx,team.TenantID,team.ID,actor.SubjectID,"","","created",reason,map[string]any{},map[string]any{"name":team.Name,"status":team.Status,"version":team.Version});err!=nil{return SupportTeam{},err}
	if err=tx.Commit(ctx);err!=nil{return SupportTeam{},err}
	return team,nil
}

func (s *Store) ListSupportTeams(ctx context.Context, actor Actor) ([]SupportTeam,error) {
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	if err=authorizeSupportTeamManageTx(ctx,tx,actor);err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,`SELECT `+supportTeamColumns+` FROM support_teams WHERE tenant_id=$1 ORDER BY status,lower(name),id LIMIT 500`,actor.TenantID)
	if err!=nil{return nil,err}
	defer rows.Close()
	teams:=make([]SupportTeam,0)
	for rows.Next(){
		team,scanErr:=scanSupportTeam(rows)
		if scanErr!=nil{return nil,scanErr}
		teams=append(teams,team)
	}
	if err=rows.Err();err!=nil{return nil,err}
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return teams,nil
}

func (s *Store) RenameSupportTeam(ctx context.Context, actor Actor, teamID,name,reason string) (SupportTeam,error) {
	teamID=strings.TrimSpace(teamID)
	name,err:=validateSupportTeamName(name);if err!=nil{return SupportTeam{},err}
	reason,err=validateSupportTeamReason(reason);if err!=nil{return SupportTeam{},err}
	if teamID==""||len(teamID)>200{return SupportTeam{},ErrSupportTeamInvalid}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return SupportTeam{},err};defer tx.Rollback(ctx)
	if err=authorizeSupportTeamManageTx(ctx,tx,actor);err!=nil{return SupportTeam{},err}
	before,err:=scanSupportTeam(tx.QueryRow(ctx,`SELECT `+supportTeamColumns+` FROM support_teams WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,actor.TenantID,teamID))
	if errors.Is(err,pgx.ErrNoRows){return SupportTeam{},ErrSupportTeamNotFound};if err!=nil{return SupportTeam{},err}
	if before.Status!=SupportTeamActive{return SupportTeam{},ErrSupportTeamUnavailable}
	after,err:=scanSupportTeam(tx.QueryRow(ctx,`
		UPDATE support_teams SET name=$3,updated_by_identity_id=$4,updated_at=now(),version=version+1
		WHERE tenant_id=$1 AND id=$2 RETURNING `+supportTeamColumns,actor.TenantID,teamID,name,actor.SubjectID))
	if err!=nil{
		var pgErr *pgconn.PgError
		if errors.As(err,&pgErr)&&pgErr.Code=="23505"{return SupportTeam{},ErrSupportTeamNameExists}
		return SupportTeam{},err
	}
	if err=appendSupportTeamEvent(ctx,tx,actor.TenantID,teamID,actor.SubjectID,"","","renamed",reason,map[string]any{"name":before.Name,"version":before.Version},map[string]any{"name":after.Name,"version":after.Version});err!=nil{return SupportTeam{},err}
	if err=tx.Commit(ctx);err!=nil{return SupportTeam{},err}
	return after,nil
}

func (s *Store) ArchiveSupportTeam(ctx context.Context, actor Actor, teamID,reason string) (SupportTeam,error) {
	teamID=strings.TrimSpace(teamID);reason,err:=validateSupportTeamReason(reason)
	if err!=nil||teamID==""||len(teamID)>200{return SupportTeam{},ErrSupportTeamInvalid}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return SupportTeam{},err};defer tx.Rollback(ctx)
	if err=authorizeSupportTeamManageTx(ctx,tx,actor);err!=nil{return SupportTeam{},err}
	before,err:=scanSupportTeam(tx.QueryRow(ctx,`SELECT `+supportTeamColumns+` FROM support_teams WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,actor.TenantID,teamID))
	if errors.Is(err,pgx.ErrNoRows){return SupportTeam{},ErrSupportTeamNotFound};if err!=nil{return SupportTeam{},err}
	if before.Status!=SupportTeamActive{return SupportTeam{},ErrSupportTeamUnavailable}
	after,err:=scanSupportTeam(tx.QueryRow(ctx,`
		UPDATE support_teams SET status='archived',archived_at=now(),archived_by_identity_id=$3,
			archive_reason=$4,updated_by_identity_id=$3,updated_at=now(),version=version+1
		WHERE tenant_id=$1 AND id=$2 RETURNING `+supportTeamColumns,actor.TenantID,teamID,actor.SubjectID,reason))
	if err!=nil{return SupportTeam{},err}
	if err=appendSupportTeamEvent(ctx,tx,actor.TenantID,teamID,actor.SubjectID,"","","archived",reason,map[string]any{"status":before.Status,"version":before.Version},map[string]any{"status":after.Status,"version":after.Version});err!=nil{return SupportTeam{},err}
	if err=tx.Commit(ctx);err!=nil{return SupportTeam{},err}
	return after,nil
}

// AddSupportTeamMember creates a new history row; eligibility is rechecked again at escalation approval.
func (s *Store) AddSupportTeamMember(ctx context.Context, actor Actor, teamID,identityID,reason string) (SupportTeamMembership,error) {
	teamID=strings.TrimSpace(teamID);identityID=strings.TrimSpace(identityID);reason,err:=validateSupportTeamReason(reason)
	if err!=nil||teamID==""||identityID==""||len(teamID)>200||len(identityID)>200{return SupportTeamMembership{},ErrSupportTeamInvalid}
	if identityID==actor.SubjectID{return SupportTeamMembership{},ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return SupportTeamMembership{},err};defer tx.Rollback(ctx)
	if err=authorizeSupportTeamManageTx(ctx,tx,actor);err!=nil{return SupportTeamMembership{},err}
	team,err:=scanSupportTeam(tx.QueryRow(ctx,`SELECT `+supportTeamColumns+` FROM support_teams WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,actor.TenantID,teamID))
	if errors.Is(err,pgx.ErrNoRows){return SupportTeamMembership{},ErrSupportTeamNotFound};if err!=nil{return SupportTeamMembership{},err}
	if team.Status!=SupportTeamActive{return SupportTeamMembership{},ErrSupportTeamUnavailable}
	var activeAgent string
	err=tx.QueryRow(ctx,`
		SELECT agent.identity_id FROM support_agents agent
		JOIN identity_memberships role_membership
		  ON role_membership.tenant_id=agent.tenant_id AND role_membership.identity_id=agent.identity_id AND role_membership.role='support' AND role_membership.status='active'
		WHERE agent.tenant_id=$1 AND agent.identity_id=$2 AND agent.active=true
		FOR SHARE OF agent,role_membership
	`,actor.TenantID,identityID).Scan(&activeAgent)
	if errors.Is(err,pgx.ErrNoRows){return SupportTeamMembership{},ErrSupportTeamUnavailable};if err!=nil{return SupportTeamMembership{},err}
	id,err:=newID();if err!=nil{return SupportTeamMembership{},err}
	var member SupportTeamMembership
	err=tx.QueryRow(ctx,`
		INSERT INTO support_team_memberships(id,tenant_id,team_id,identity_id,added_by_identity_id)
		VALUES($1,$2,$3,$4,$5)
		RETURNING id,tenant_id,team_id,identity_id,added_by_identity_id,added_at,removed_at,removed_by_identity_id,remove_reason
	`,id,actor.TenantID,teamID,identityID,actor.SubjectID).Scan(
		&member.ID,&member.TenantID,&member.TeamID,&member.IdentityID,&member.AddedByIdentityID,
		&member.AddedAt,&member.RemovedAt,&member.RemovedByIdentityID,&member.RemoveReason)
	if err!=nil{
		var pgErr *pgconn.PgError
		if errors.As(err,&pgErr)&&pgErr.Code=="23505"{return SupportTeamMembership{},ErrSupportTeamMemberExists}
		return SupportTeamMembership{},err
	}
	var version int64
	if err=tx.QueryRow(ctx,`UPDATE support_teams SET version=version+1,updated_at=now(),updated_by_identity_id=$3 WHERE tenant_id=$1 AND id=$2 RETURNING version`,actor.TenantID,teamID,actor.SubjectID).Scan(&version);err!=nil{return SupportTeamMembership{},err}
	if err=appendSupportTeamEvent(ctx,tx,actor.TenantID,teamID,actor.SubjectID,identityID,member.ID,"member_added",reason,map[string]any{},map[string]any{"membership_id":member.ID,"identity_id":identityID,"team_version":version});err!=nil{return SupportTeamMembership{},err}
	if err=tx.Commit(ctx);err!=nil{return SupportTeamMembership{},err}
	return member,nil
}

func (s *Store) RemoveSupportTeamMember(ctx context.Context, actor Actor, teamID,identityID,reason string) (SupportTeamMembership,error) {
	teamID=strings.TrimSpace(teamID);identityID=strings.TrimSpace(identityID);reason,err:=validateSupportTeamReason(reason)
	if err!=nil||teamID==""||identityID==""||len(teamID)>200||len(identityID)>200{return SupportTeamMembership{},ErrSupportTeamInvalid}
	if identityID==actor.SubjectID{return SupportTeamMembership{},ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return SupportTeamMembership{},err};defer tx.Rollback(ctx)
	if err=authorizeSupportTeamManageTx(ctx,tx,actor);err!=nil{return SupportTeamMembership{},err}
	team,err:=scanSupportTeam(tx.QueryRow(ctx,`SELECT `+supportTeamColumns+` FROM support_teams WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,actor.TenantID,teamID))
	if errors.Is(err,pgx.ErrNoRows){return SupportTeamMembership{},ErrSupportTeamNotFound};if err!=nil{return SupportTeamMembership{},err}
	if team.Status!=SupportTeamActive{return SupportTeamMembership{},ErrSupportTeamUnavailable}
	var member SupportTeamMembership
	err=tx.QueryRow(ctx,`
		SELECT id,tenant_id,team_id,identity_id,added_by_identity_id,added_at,removed_at,removed_by_identity_id,remove_reason
		FROM support_team_memberships WHERE tenant_id=$1 AND team_id=$2 AND identity_id=$3 AND removed_at IS NULL
		FOR UPDATE
	`,actor.TenantID,teamID,identityID).Scan(
		&member.ID,&member.TenantID,&member.TeamID,&member.IdentityID,&member.AddedByIdentityID,
		&member.AddedAt,&member.RemovedAt,&member.RemovedByIdentityID,&member.RemoveReason)
	if errors.Is(err,pgx.ErrNoRows){return SupportTeamMembership{},ErrSupportTeamMemberNotFound};if err!=nil{return SupportTeamMembership{},err}
	if err=tx.QueryRow(ctx,`
		UPDATE support_team_memberships SET removed_at=now(),removed_by_identity_id=$2,remove_reason=$3
		WHERE id=$1 RETURNING removed_at,removed_by_identity_id,remove_reason
	`,member.ID,actor.SubjectID,reason).Scan(&member.RemovedAt,&member.RemovedByIdentityID,&member.RemoveReason);err!=nil{return SupportTeamMembership{},err}
	var version int64
	if err=tx.QueryRow(ctx,`UPDATE support_teams SET version=version+1,updated_at=now(),updated_by_identity_id=$3 WHERE tenant_id=$1 AND id=$2 RETURNING version`,actor.TenantID,teamID,actor.SubjectID).Scan(&version);err!=nil{return SupportTeamMembership{},err}
	if err=appendSupportTeamEvent(ctx,tx,actor.TenantID,teamID,actor.SubjectID,identityID,member.ID,"member_removed",reason,map[string]any{"membership_id":member.ID,"identity_id":identityID},map[string]any{"membership_id":member.ID,"identity_id":identityID,"team_version":version});err!=nil{return SupportTeamMembership{},err}
	if err=tx.Commit(ctx);err!=nil{return SupportTeamMembership{},err}
	return member,nil
}

func (s *Store) ListSupportTeamMembers(ctx context.Context, actor Actor, teamID string) ([]SupportTeamMembership,error) {
	teamID=strings.TrimSpace(teamID)
	if teamID==""||len(teamID)>200{return nil,ErrSupportTeamInvalid}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return nil,err};defer tx.Rollback(ctx)
	if err=authorizeSupportTeamManageTx(ctx,tx,actor);err!=nil{return nil,err}
	var exists bool
	if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM support_teams WHERE tenant_id=$1 AND id=$2)`,actor.TenantID,teamID).Scan(&exists);err!=nil{return nil,err}
	if !exists{return nil,ErrSupportTeamNotFound}
	rows,err:=tx.Query(ctx,`
		SELECT id,tenant_id,team_id,identity_id,added_by_identity_id,added_at,removed_at,removed_by_identity_id,remove_reason
		FROM support_team_memberships WHERE tenant_id=$1 AND team_id=$2 ORDER BY added_at DESC,id DESC LIMIT 500
	`,actor.TenantID,teamID)
	if err!=nil{return nil,err};defer rows.Close()
	members:=make([]SupportTeamMembership,0)
	for rows.Next(){var member SupportTeamMembership;if err=rows.Scan(&member.ID,&member.TenantID,&member.TeamID,&member.IdentityID,&member.AddedByIdentityID,&member.AddedAt,&member.RemovedAt,&member.RemovedByIdentityID,&member.RemoveReason);err!=nil{return nil,err};members=append(members,member)}
	if err=rows.Err();err!=nil{return nil,err}
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return members,nil
}
