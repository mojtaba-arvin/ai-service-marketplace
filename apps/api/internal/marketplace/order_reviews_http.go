package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	reviewdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/reviews"
)

func (h *Handler) serveOrderReviews(w http.ResponseWriter,r *http.Request) bool {
	path:=strings.TrimSuffix(strings.TrimSpace(r.URL.Path),"/")
	parts:=strings.Split(strings.Trim(path,"/"),"/")
	if len(parts)<3||parts[0]!="v1"{return false}
	private:=true
	isPublic:=len(parts)==4&&parts[1]=="providers"&&parts[2]!=""&&parts[3]=="reviews"
	isParticipantOrders:=len(parts)==5&&(parts[1]=="customer"||parts[1]=="professional")&&parts[2]=="orders"&&parts[3]!=""&&parts[4]=="reviews"
	isParticipantReviewAction:=len(parts)==5&&(parts[1]=="customer"||parts[1]=="professional")&&parts[2]=="reviews"&&parts[3]!=""&&(parts[4]=="withdraw"||parts[4]=="appeal")
	isOperatorQueue:=len(parts)==3&&parts[1]=="operator"&&parts[2]=="order-reviews"
	isOperatorModeration:=len(parts)==5&&parts[1]=="operator"&&parts[2]=="order-reviews"&&parts[3]!=""&&parts[4]=="moderation"
	isOperatorAppealQueue:=len(parts)==3&&parts[1]=="operator"&&parts[2]=="order-review-appeals"
	isOperatorAppealDecision:=len(parts)==5&&parts[1]=="operator"&&parts[2]=="order-review-appeals"&&parts[3]!=""&&parts[4]=="decision"
	if !isPublic&&!isParticipantOrders&&!isParticipantReviewAction&&!isOperatorQueue&&!isOperatorModeration&&!isOperatorAppealQueue&&!isOperatorAppealDecision {
		return false
	}
	if isPublic { private=false }
	if private { w.Header().Set("Cache-Control","private, no-store");w.Header().Set("Pragma","no-cache") } else { w.Header().Set("Cache-Control","no-store");w.Header().Set("Pragma","no-cache") }
	if h.Store==nil||h.Store.DB==nil {
		writeError(w,http.StatusServiceUnavailable,"order review service is unavailable")
		return true
	}

	if isPublic {
		if r.Method!=http.MethodGet { w.Header().Set("Allow","GET");writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true }
		page,err:=h.Store.ListPublicProviderReviews(r.Context(),parts[2])
		if err!=nil { writeOrderReviewError(w,err);return true }
		writeJSON(w,http.StatusOK,page)
		return true
	}

	if isParticipantOrders {
		role:=RoleCustomer
		if parts[1]=="professional" { role=RoleProfessional }
		actor,err:=h.actorForRole(r,role)
		if err!=nil { writeError(w,http.StatusForbidden,"active order participant membership is required");return true }
		switch r.Method {
		case http.MethodGet:
			items,getErr:=h.Store.GetOrderReviewPair(r.Context(),actor,parts[3])
			if getErr!=nil { writeOrderReviewError(w,getErr);return true }
			writeJSON(w,http.StatusOK,map[string]any{"items":items})
			return true
		case http.MethodPost:
			idempotencyKey:=strings.TrimSpace(r.Header.Get("Idempotency-Key"))
			if !orderReviewIdempotencyPattern.MatchString(idempotencyKey) {
				writeError(w,http.StatusBadRequest,"a valid Idempotency-Key is required")
				return true
			}
			var input reviewdomain.Submission
			if err=decodeOrderReviewJSON(w,r,&input);err!=nil { writeOrderReviewDecodeError(w,err);return true }
			item,created,submitErr:=h.Store.SubmitOrderReview(r.Context(),actor,parts[3],idempotencyKey,input)
			if submitErr!=nil { writeOrderReviewError(w,submitErr);return true }
			status:=http.StatusOK
			if created { status=http.StatusCreated }
			writeJSON(w,status,item)
			return true
		default:
			w.Header().Set("Allow","GET, POST")
			writeError(w,http.StatusMethodNotAllowed,"method not allowed")
			return true
		}
	}

	if isParticipantReviewAction {
		role:=RoleCustomer
		if parts[1]=="professional" { role=RoleProfessional }
		actor,err:=h.actorForRole(r,role)
		if err!=nil { writeError(w,http.StatusForbidden,"active review participant membership is required");return true }
		if r.Method!=http.MethodPost { w.Header().Set("Allow","POST");writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true }
		var input struct { Reason string `json:"reason"` }
		if err=decodeOrderReviewJSON(w,r,&input);err!=nil { writeOrderReviewDecodeError(w,err);return true }
		if parts[4]=="withdraw" {
			item,withdrawErr:=h.Store.WithdrawOrderReview(r.Context(),actor,parts[3],input.Reason)
			if withdrawErr!=nil { writeOrderReviewError(w,withdrawErr);return true }
			writeJSON(w,http.StatusOK,item)
			return true
		}
		appeal,appealErr:=h.Store.SubmitOrderReviewAppeal(r.Context(),actor,parts[3],input.Reason)
		if appealErr!=nil { writeOrderReviewError(w,appealErr);return true }
		writeJSON(w,http.StatusCreated,appeal)
		return true
	}

	operatorActor,err:=h.actorForRole(r,RoleOperator)
	if err!=nil { writeError(w,http.StatusForbidden,"active operator membership is required");return true }
	if isOperatorQueue {
		if r.Method!=http.MethodGet { w.Header().Set("Allow","GET");writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true }
		items,listErr:=h.Store.ListOrderReviewModerationQueue(r.Context(),operatorActor)
		if listErr!=nil { writeOrderReviewError(w,listErr);return true }
		writeJSON(w,http.StatusOK,map[string]any{"items":items})
		return true
	}
	if isOperatorModeration {
		if r.Method!=http.MethodPost { w.Header().Set("Allow","POST");writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true }
		var input struct { Decision string `json:"decision"`; Reason string `json:"reason"` }
		if err=decodeOrderReviewJSON(w,r,&input);err!=nil { writeOrderReviewDecodeError(w,err);return true }
		item,moderateErr:=h.Store.ModerateOrderReview(r.Context(),operatorActor,parts[3],input.Decision,input.Reason)
		if moderateErr!=nil { writeOrderReviewError(w,moderateErr);return true }
		writeJSON(w,http.StatusOK,item)
		return true
	}
	if isOperatorAppealQueue {
		if r.Method!=http.MethodGet { w.Header().Set("Allow","GET");writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true }
		items,listErr:=h.Store.ListOrderReviewAppeals(r.Context(),operatorActor)
		if listErr!=nil { writeOrderReviewError(w,listErr);return true }
		writeJSON(w,http.StatusOK,map[string]any{"items":items})
		return true
	}
	if isOperatorAppealDecision {
		if r.Method!=http.MethodPost { w.Header().Set("Allow","POST");writeError(w,http.StatusMethodNotAllowed,"method not allowed");return true }
		var input struct { Decision string `json:"decision"`; Reason string `json:"reason"` }
		if err=decodeOrderReviewJSON(w,r,&input);err!=nil { writeOrderReviewDecodeError(w,err);return true }
		appeal,decideErr:=h.Store.DecideOrderReviewAppeal(r.Context(),operatorActor,parts[3],input.Decision,input.Reason)
		if decideErr!=nil { writeOrderReviewError(w,decideErr);return true }
		writeJSON(w,http.StatusOK,appeal)
		return true
	}
	return false
}

func decodeOrderReviewJSON(w http.ResponseWriter,r *http.Request,target any) error {
	if r.Body==nil{return io.EOF}
	decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,1<<20))
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(target);err!=nil{return err}
	if err:=decoder.Decode(new(any));!errors.Is(err,io.EOF){return errors.New("request must contain exactly one JSON value")}
	return nil
}

func writeOrderReviewDecodeError(w http.ResponseWriter,err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err,&tooLarge){writeError(w,http.StatusRequestEntityTooLarge,"order review request body exceeds 1 MiB");return}
	writeError(w,http.StatusBadRequest,"invalid order review request")
}

func writeOrderReviewError(w http.ResponseWriter,err error) {
	switch {
	case errors.Is(err,ErrForbidden):
		writeError(w,http.StatusForbidden,"order review operation is not authorized")
	case errors.Is(err,ErrOrderNotFound),errors.Is(err,ErrOrderReviewNotFound):
		writeError(w,http.StatusNotFound,"order or review not found")
	case errors.Is(err,ErrOrderReviewNotEligible):
		writeError(w,http.StatusConflict,"order is not eligible for review")
	case errors.Is(err,ErrOrderReviewConflict),errors.Is(err,ErrOrderReviewAppealUnavailable):
		writeError(w,http.StatusConflict,"order review lifecycle conflict")
	case errors.Is(err,reviewdomain.ErrInvalidPolicy),errors.Is(err,reviewdomain.ErrInvalidRating),
		errors.Is(err,reviewdomain.ErrReviewTextTooLong),errors.Is(err,reviewdomain.ErrInvalidEvidenceRef),
		errors.Is(err,reviewdomain.ErrTooManyEvidenceRefs),errors.Is(err,reviewdomain.ErrUnsupportedDimension),
		errors.Is(err,reviewdomain.ErrReviewWindowClosed),errors.Is(err,reviewdomain.ErrInvalidReviewText),
		errors.Is(err,reviewdomain.ErrDuplicateReviewDimension):
		writeError(w,http.StatusBadRequest,"order review submission does not satisfy the configured policy")
	default:
		writeError(w,http.StatusInternalServerError,"order review operation failed")
	}
}
