package marketplace

import (
	"errors"
	"sort"
	"strings"
	"time"
)

var (
	ErrSupportTeamInvalid = errors.New("invalid support team")
	ErrSupportTeamUnavailable = errors.New("support team is unavailable")
	ErrSupportTeamEmpty = errors.New("support team has no active members")
	ErrSupportTeamAmbiguous = errors.New("support team membership is ambiguous")
)

type SupportTeamStatus string

const (
	SupportTeamActive SupportTeamStatus = "active"
	SupportTeamArchived SupportTeamStatus = "archived"
)

type SupportTeam struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	Name string `json:"name"`
	Status SupportTeamStatus `json:"status"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	UpdatedByIdentityID string `json:"updated_by_identity_id"`
	ArchivedByIdentityID *string `json:"archived_by_identity_id,omitempty"`
	ArchiveReason string `json:"archive_reason,omitempty"`
	Version int64 `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
}

type SupportTeamMembership struct {
	ID string `json:"id"`
	TeamID string `json:"team_id"`
	TenantID string `json:"tenant_id"`
	IdentityID string `json:"identity_id"`
	AddedAt time.Time `json:"added_at"`
	AddedByIdentityID string `json:"added_by_identity_id"`
	RemovedAt *time.Time `json:"removed_at,omitempty"`
	RemovedByIdentityID *string `json:"removed_by_identity_id,omitempty"`
	RemoveReason string `json:"remove_reason,omitempty"`
}

type SupportTeamAgent struct {
	IdentityID string
	TenantID string
	Active bool
}

type ResolvedSupportTeamMember struct {
	MembershipID string `json:"membership_id"`
	IdentityID string `json:"identity_id"`
	TenantID string `json:"tenant_id"`
}

type SupportTeamResolution struct {
	TeamID string
	TenantID string
	TeamVersion int64
	Members []ResolvedSupportTeamMember
}

// ResolveSupportTeamMembers is a pure, fail-closed resolver for the state
// loaded by an approval transaction. Callers must lock and reload the team,
// memberships and support_agents in the same transaction that applies the
// escalation; this function is not an authorization or persistence boundary.
func ResolveSupportTeamMembers(team SupportTeam, expectedTenantID string, memberships []SupportTeamMembership, agents map[string]SupportTeamAgent) (SupportTeamResolution, error) {
	if strings.TrimSpace(team.ID) == "" || len(team.ID) > 200 ||
		strings.TrimSpace(team.TenantID) == "" || len(team.TenantID) > 120 ||
		strings.TrimSpace(expectedTenantID) == "" || team.Version < 1 ||
		strings.TrimSpace(team.Name) == "" || len(strings.TrimSpace(team.Name)) > 120 ||
		team.Status != SupportTeamActive && team.Status != SupportTeamArchived {
		return SupportTeamResolution{}, ErrSupportTeamInvalid
	}
	if team.TenantID != expectedTenantID || team.Status != SupportTeamActive || team.ArchivedAt != nil {
		return SupportTeamResolution{}, ErrSupportTeamUnavailable
	}

	seenMemberships := make(map[string]struct{})
	seenIdentities := make(map[string]struct{})
	resolved := make([]ResolvedSupportTeamMember, 0, len(memberships))
	for _, membership := range memberships {
		if membership.TeamID != team.ID {
			continue
		}
		if membership.TenantID != team.TenantID {
			return SupportTeamResolution{}, ErrSupportTeamAmbiguous
		}
		if membership.ID == "" || membership.IdentityID == "" {
			return SupportTeamResolution{}, ErrSupportTeamAmbiguous
		}
		if membership.RemovedAt != nil {
			continue
		}
		if _, exists := seenMemberships[membership.ID]; exists {
			return SupportTeamResolution{}, ErrSupportTeamAmbiguous
		}
		seenMemberships[membership.ID] = struct{}{}
		agent, exists := agents[membership.IdentityID]
		if !exists || !agent.Active {
			return SupportTeamResolution{}, ErrSupportTeamUnavailable
		}
		if agent.IdentityID != membership.IdentityID || agent.TenantID != team.TenantID {
			return SupportTeamResolution{}, ErrSupportTeamAmbiguous
		}
		if _, exists = seenIdentities[membership.IdentityID]; exists {
			return SupportTeamResolution{}, ErrSupportTeamAmbiguous
		}
		seenIdentities[membership.IdentityID] = struct{}{}
		resolved = append(resolved, ResolvedSupportTeamMember{
			MembershipID:membership.ID,IdentityID:membership.IdentityID,TenantID:membership.TenantID,
		})
	}
	if len(resolved) == 0 {
		return SupportTeamResolution{}, ErrSupportTeamEmpty
	}
	sort.Slice(resolved,func(i,j int) bool {
		if resolved[i].IdentityID == resolved[j].IdentityID {
			return resolved[i].MembershipID < resolved[j].MembershipID
		}
		return resolved[i].IdentityID < resolved[j].IdentityID
	})
	return SupportTeamResolution{TeamID:team.ID,TenantID:team.TenantID,TeamVersion:team.Version,Members:resolved},nil
}
