package marketplace

import "errors"

type Role string
type Action string

const (
	RoleCustomer     Role = "customer"
	RoleProfessional Role = "professional"
	RoleOperator     Role = "operator"
	RoleSupport      Role = "support"
)

const (
	ActionOrderCreate       Action = "order:create"
	ActionOrderRead         Action = "order:read"
	ActionOrderCancel       Action = "order:cancel"
	ActionOrderAccept       Action = "order:accept"
	ActionOrderStart        Action = "order:start"
	ActionOrderComplete     Action = "order:complete"
	ActionOrderApproveCompletion Action = "order:completion:approve"
	ActionOrderAssign       Action = "order:assign"
	ActionQuoteApprove      Action = "quote:approve"
	ActionQuoteAccept       Action = "quote:accept"
	ActionDispatchOfferRespond Action = "dispatch:offer:respond"
	ActionDispatchChoiceSelect Action = "dispatch:choice:select"
	ActionProfileUpdate     Action = "profile:update"
	ActionProviderVerify    Action = "provider:verify"
	ActionTrustCredentialReview Action = "trust:credentials:review"
	ActionTrustEvidenceManage Action = "trust:evidence:manage"
	ActionTrustReviewModerate Action = "trust:reviews:moderate"
	ActionTrustReviewAppeal Action = "trust:reviews:appeal"
	ActionAcademyPublish Action = "academy:publish"
	ActionCaseRead          Action = "case:read"
	ActionIncidentReview    Action = "incident:review"
	ActionIncidentEvidenceManage Action = "incident:evidence:manage"
	ActionOperatorAuditRead Action = "operator:audit:read"
	ActionSupportCaseRead   Action = "support:case:read"
	ActionSupportTeamManage Action = "support:team:manage"
	ActionProfessionalTrackingSupportGrant Action = "professional_tracking:support:grant"
	ActionOrderChatSupportGrant Action = "order_chat:support:grant"
	ActionSupportOrderChatRead Action = "support:order_chat:read"
	ActionSupportOrderChatSend Action = "support:order_chat:send"
	ActionSupportCaseComment Action = "support:case:comment"
	ActionLedgerPost        Action = "ledger:post"
	ActionIdentityRead      Action = "identity:read_sensitive"
	ActionMarketConfigure Action = "market:configure"
	ActionCatalogManage Action = "catalog:manage"
	ActionPolicyManage Action = "policy:manage"
	ActionAnalyticsRead Action = "analytics:read"
	ActionOperatorPermissionsManage Action = "operator:permissions:manage"
	ActionIdentityMembershipManage Action = "identity:membership:manage"
	ActionFinanceRulesRead Action = "finance:rules:read"
	ActionFinanceRulesAuthor Action = "finance:rules:author"
	ActionFinanceRulesApprove Action = "finance:rules:approve"
	ActionFinanceRulesPublish Action = "finance:rules:publish"
	ActionFinanceRulesRetire Action = "finance:rules:retire"
	ActionFinanceAccountsManage Action = "finance:accounts:manage"
	ActionFinanceRulesApply Action = "finance:rules:apply"
	ActionFinanceRulesReverse Action = "finance:rules:reverse"
	ActionFinanceEntitlementsRedeem Action = "finance:entitlements:redeem"
	ActionFinanceEntitlementsExpire Action = "finance:entitlements:expire"
	ActionFinanceEntitlementsRevoke Action = "finance:entitlements:revoke"
	ActionFinanceCaseManage Action = "finance:case:manage"
	ActionFinanceCaseSettlementMappingsManage Action = "finance:case:settlement-mappings:manage"
	ActionB2BIntegrationCredentialsManage Action = "b2b:integrations:credentials:manage"
	ActionGrowthContentAuthor Action = "growth:content:author"
	ActionGrowthContentReview Action = "growth:content:review"
	ActionGrowthContentPublish Action = "growth:content:publish"
	ActionFinanceInvoiceIssue Action = "finance:invoice:issue"
	ActionFinanceInvoiceRead Action = "finance:invoice:read"
	ActionFinanceInvoiceCorrect Action = "finance:invoice:correct"
	ActionFinanceInvoiceExport Action = "finance:invoice:export"
	ActionFinanceTaxConfigManage Action = "finance:tax-config:manage"
	ActionFinanceTaxConfigApprove Action = "finance:tax-config:approve"
	ActionDispatchCapacityManage Action = "dispatch:capacity:manage"
	ActionSupportKnowledgeRead Action = "support:knowledge:read"
	ActionSupportKnowledgeWrite Action = "support:knowledge:write"
	ActionSupportKnowledgeReview Action = "support:knowledge:review"
	ActionSupportKnowledgePublish Action = "support:knowledge:publish"
	ActionSupportKnowledgePlatformManage Action = "support:knowledge:platform:manage"
)

var ErrForbidden = errors.New("access denied")

type Actor struct {
	SubjectID string
	TenantID  string
	Role      Role
}

type Resource struct {
	TenantID                string
	OwnerID                 string
	AssignedProfessionalID  string
}

func validRole(role Role) bool {
	switch role {
	case RoleCustomer, RoleProfessional, RoleOperator, RoleSupport:
		return true
	default:
		return false
	}
}

// Authorize is deliberately deny-by-default. Tenant isolation is checked before
// role policy, so even operator/support roles never cross tenant boundaries.
func Authorize(actor Actor, resource Resource, action Action) error {
	if actor.SubjectID == "" || actor.TenantID == "" || resource.TenantID == "" || !validRole(actor.Role) {
		return ErrForbidden
	}
	if actor.TenantID != resource.TenantID {
		return ErrForbidden
	}

	allowed := false
	switch actor.Role {
	case RoleCustomer:
		switch action {
		case ActionOrderCreate:
			allowed = true
		case ActionOrderRead, ActionOrderCancel, ActionQuoteApprove, ActionOrderApproveCompletion, ActionDispatchChoiceSelect:
			allowed = resource.OwnerID != "" && resource.OwnerID == actor.SubjectID
		}
	case RoleProfessional:
		switch action {
		case ActionOrderRead, ActionOrderAccept, ActionOrderStart, ActionOrderComplete:
			allowed = resource.AssignedProfessionalID != "" && resource.AssignedProfessionalID == actor.SubjectID
		case ActionProfileUpdate, ActionQuoteAccept, ActionDispatchOfferRespond:
			allowed = resource.OwnerID != "" && resource.OwnerID == actor.SubjectID
		}
	case RoleOperator:
		// Operator membership is eligibility only. Pure policy evaluation has no
		// database grant context, so every operator action fails closed here.
		// Sensitive operator paths must call authorizeOperatorTx in their Store tx.
	case RoleSupport:
		switch action {
		case ActionSupportCaseRead, ActionSupportCaseComment:
			allowed = true
		}
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}
