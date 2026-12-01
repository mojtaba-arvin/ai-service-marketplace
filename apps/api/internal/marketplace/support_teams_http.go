package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const supportTeamsPath = "/v1/support/teams"

func decodeSupportTeamBody(w http.ResponseWriter,r *http.Request,target any) error {
	decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,8*1024))
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(target);err!=nil{return err}
	if err:=decoder.Decode(new(any));err!=io.EOF{return errors.New("request must contain one JSON object")}
	return nil
}

func writeSupportTeamError(w http.ResponseWriter,err error) {
	switch {
	case errors.Is(err,ErrForbidden):
		writeError(w,http.StatusForbidden,"explicit support team manager authority is required")
	case errors.Is(err,ErrSupportTeamInvalid):
		writeError(w,http.StatusBadRequest,"invalid support team fields or reason")
	case errors.Is(err,ErrSupportTeamNotFound),errors.Is(err,ErrSupportTeamMemberNotFound):
		writeError(w,http.StatusNotFound,"support team or active membership not found")
	case errors.Is(err,ErrSupportTeamNameExists),errors.Is(err,ErrSupportTeamMemberExists):
		writeError(w,http.StatusConflict,"support team name or active membership already exists")
	case errors.Is(err,ErrSupportTeamUnavailable):
		writeError(w,http.StatusConflict,"support team or target agent is not currently available")
	default:
		writeError(w,http.StatusInternalServerError,"support team operation failed")
	}
}

func (h *Handler) serveSupportTeams(w http.ResponseWriter,r *http.Request) bool {
	path:=strings.TrimRight(r.URL.Path,"/")
	if path!=supportTeamsPath&&!strings.HasPrefix(path,supportTeamsPath+"/"){return false}
	if h.TestMode{writeError(w,http.StatusNotFound,"not found");return true}
	w.Header().Set("Cache-Control","private, no-store")
	if h.Store==nil||h.Store.DB==nil{writeError(w,http.StatusServiceUnavailable,"support teams are unavailable");return true}
	actor,err:=h.actorForRole(r,RoleSupport)
	if err!=nil{writeError(w,http.StatusForbidden,"active support membership is required");return true}
	parts:=strings.Split(strings.Trim(path,"/"),"/")
	if len(parts)==3&&parts[0]=="v1"&&parts[1]=="support"&&parts[2]=="teams"{
		if r.Method==http.MethodGet{
			teams,listErr:=h.Store.ListSupportTeams(r.Context(),actor)
			if listErr!=nil{writeSupportTeamError(w,listErr);return true}
			writeJSON(w,http.StatusOK,map[string]any{"teams":teams});return true
		}
		if r.Method==http.MethodPost{
			var input struct{Name string `json:"name"`;Reason string `json:"reason"`}
			if err=decodeSupportTeamBody(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid support team request");return true}
			team,createErr:=h.Store.CreateSupportTeam(r.Context(),actor,input.Name,input.Reason)
			if createErr!=nil{writeSupportTeamError(w,createErr);return true}
			writeJSON(w,http.StatusCreated,map[string]any{"team":team});return true
		}
	}
	if len(parts)==4&&parts[0]=="v1"&&parts[1]=="support"&&parts[2]=="teams"&&parts[3]!=""&&r.Method==http.MethodPatch{
		var input struct{Name string `json:"name"`;Reason string `json:"reason"`}
		if err=decodeSupportTeamBody(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid support team rename request");return true}
		team,renameErr:=h.Store.RenameSupportTeam(r.Context(),actor,parts[3],input.Name,input.Reason)
		if renameErr!=nil{writeSupportTeamError(w,renameErr);return true}
		writeJSON(w,http.StatusOK,map[string]any{"team":team});return true
	}
	if len(parts)==5&&parts[0]=="v1"&&parts[1]=="support"&&parts[2]=="teams"&&parts[3]!=""&&parts[4]=="archive"&&r.Method==http.MethodPost{
		var input struct{Reason string `json:"reason"`}
		if err=decodeSupportTeamBody(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid support team archive request");return true}
		team,archiveErr:=h.Store.ArchiveSupportTeam(r.Context(),actor,parts[3],input.Reason)
		if archiveErr!=nil{writeSupportTeamError(w,archiveErr);return true}
		writeJSON(w,http.StatusOK,map[string]any{"team":team});return true
	}
	if len(parts)==5&&parts[0]=="v1"&&parts[1]=="support"&&parts[2]=="teams"&&parts[3]!=""&&parts[4]=="members"{
		if r.Method==http.MethodGet{
			members,listErr:=h.Store.ListSupportTeamMembers(r.Context(),actor,parts[3])
			if listErr!=nil{writeSupportTeamError(w,listErr);return true}
			writeJSON(w,http.StatusOK,map[string]any{"members":members});return true
		}
		if r.Method==http.MethodPost{
			var input struct{IdentityID string `json:"identity_id"`;Reason string `json:"reason"`}
			if err=decodeSupportTeamBody(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid support team membership request");return true}
			member,addErr:=h.Store.AddSupportTeamMember(r.Context(),actor,parts[3],input.IdentityID,input.Reason)
			if addErr!=nil{writeSupportTeamError(w,addErr);return true}
			writeJSON(w,http.StatusCreated,map[string]any{"membership":member});return true
		}
	}
	if len(parts)==7&&parts[0]=="v1"&&parts[1]=="support"&&parts[2]=="teams"&&parts[3]!=""&&parts[4]=="members"&&parts[5]!=""&&parts[6]=="remove"&&r.Method==http.MethodPost{
		var input struct{Reason string `json:"reason"`}
		if err=decodeSupportTeamBody(w,r,&input);err!=nil{writeError(w,http.StatusBadRequest,"invalid support team removal request");return true}
		member,removeErr:=h.Store.RemoveSupportTeamMember(r.Context(),actor,parts[3],parts[5],input.Reason)
		if removeErr!=nil{writeSupportTeamError(w,removeErr);return true}
		writeJSON(w,http.StatusOK,map[string]any{"membership":member});return true
	}
	writeError(w,http.StatusNotFound,"not found")
	return true
}
