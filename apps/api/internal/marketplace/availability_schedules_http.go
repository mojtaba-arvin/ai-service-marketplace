package marketplace

import (
    "encoding/json"
    "errors"
    "io"
    "net/http"
    "strconv"
    "strings"
)

func parseAvailabilityIfMatch(r *http.Request)(int,error) {
    value:=strings.TrimSpace(r.Header.Get("If-Match"))
    if value=="" { return 0,ErrAvailabilityPreconditionRequired }
    if len(value)<2 || value[0]!='"' || value[len(value)-1]!='"' {
        return 0,ErrInvalidAvailabilityPrecondition
    }
    version,err:=strconv.Atoi(value[1:len(value)-1])
    if err!=nil || version<0 { return 0,ErrInvalidAvailabilityPrecondition }
    return version,nil
}

func writeAvailabilityScheduleError(w http.ResponseWriter,err error) {
    status:=http.StatusInternalServerError
    switch {
    case errors.Is(err,ErrForbidden):
        status=http.StatusForbidden
    case errors.Is(err,ErrProviderNotEligible):
        status=http.StatusNotFound
    case errors.Is(err,ErrAvailabilityVersionConflict):
        status=http.StatusConflict
    case errors.Is(err,ErrAvailabilityPreconditionRequired):
        status=428
    case errors.Is(err,ErrInvalidAvailabilityPrecondition):
        status=http.StatusBadRequest
    case errors.Is(err,ErrAvailabilityOverlap):
        status=http.StatusConflict
    case errors.Is(err,ErrInvalidAvailability),errors.Is(err,ErrAvailabilityServiceAreaNotFound):
        status=http.StatusUnprocessableEntity
    }
    writeError(w,status,err.Error())
}

func (h *Handler) professionalAvailability(w http.ResponseWriter,r *http.Request) {
    w.Header().Set("Cache-Control","no-store")
    actor,err:=h.actorForRole(r,RoleProfessional)
    if err!=nil {
        writeProfessionalMarketAuthError(w,err)
        return
    }
    switch r.Method {
    case http.MethodGet:
        schedule,exists,err:=h.Store.GetProviderAvailabilitySchedule(r.Context(),actor)
        if err!=nil { writeAvailabilityScheduleError(w,err);return }
        if !exists {
            w.Header().Set("ETag",strconv.Quote("0"))
            writeJSON(w,http.StatusOK,map[string]any{"schedule":nil,"version":0})
            return
        }
        w.Header().Set("ETag",strconv.Quote(strconv.Itoa(schedule.Version)))
        writeJSON(w,http.StatusOK,map[string]any{"schedule":schedule,"version":schedule.Version})
    case http.MethodPut:
        expectedVersion,err:=parseAvailabilityIfMatch(r)
        if err!=nil { writeAvailabilityScheduleError(w,err);return }
        decoder:=json.NewDecoder(http.MaxBytesReader(w,r.Body,64*1024))
        decoder.DisallowUnknownFields()
        var input ProviderAvailabilityScheduleInput
        if err=decoder.Decode(&input);err!=nil {
            writeError(w,http.StatusBadRequest,"invalid availability schedule payload")
            return
        }
        if decoder.Decode(new(any))!=io.EOF {
            writeError(w,http.StatusBadRequest,"availability schedule payload must contain one JSON object")
            return
        }
        schedule,err:=h.Store.ReplaceProviderAvailabilitySchedule(r.Context(),actor,input,expectedVersion)
        if err!=nil { writeAvailabilityScheduleError(w,err);return }
        w.Header().Set("ETag",strconv.Quote(strconv.Itoa(schedule.Version)))
        writeJSON(w,http.StatusOK,map[string]any{"schedule":schedule,"version":schedule.Version})
    case http.MethodDelete:
        expectedVersion,err:=parseAvailabilityIfMatch(r)
        if err!=nil { writeAvailabilityScheduleError(w,err);return }
        schedule,exists,err:=h.Store.PauseProviderAvailabilitySchedule(r.Context(),actor,expectedVersion)
        if err!=nil { writeAvailabilityScheduleError(w,err);return }
        if !exists {
            w.Header().Set("ETag",strconv.Quote("0"))
            w.WriteHeader(http.StatusNoContent)
            return
        }
        w.Header().Set("ETag",strconv.Quote(strconv.Itoa(schedule.Version)))
        writeJSON(w,http.StatusOK,map[string]any{"schedule":schedule,"version":schedule.Version})
    default:
        w.Header().Set("Allow","GET, PUT, DELETE")
        writeError(w,http.StatusMethodNotAllowed,"method not allowed")
    }
}
