package marketplace

import (
    "encoding/json"
    "errors"
    "io"
    "net/http"
    "strconv"
    "strings"
)

func writeProviderServiceAreaError(w http.ResponseWriter, err error) {
    switch {
    case errors.Is(err,ErrSessionInvalid):
        writeError(w,http.StatusUnauthorized,"authentication is required")
    case errors.Is(err,ErrForbidden):
        writeError(w,http.StatusForbidden,"professional membership is required")
    case errors.Is(err,ErrProviderServiceAreaNotFound), errors.Is(err,ErrProviderNotFound):
        writeError(w,http.StatusNotFound,"provider service area not found")
    case errors.Is(err,ErrProviderServiceAreaVersionConflict), errors.Is(err,ErrProviderServiceAreaAlreadyExists):
        writeError(w,http.StatusConflict,"provider service area version conflict")
    case errors.Is(err,ErrProviderServiceAreaPreconditionRequired):
        writeError(w,http.StatusPreconditionRequired,"If-Match with the current service-area version is required")
    case errors.Is(err,ErrInvalidProviderServiceAreaVersion):
        writeError(w,http.StatusBadRequest,"invalid service-area version")
    case errors.Is(err,ErrProviderServiceAreaMarketUnavailable), errors.Is(err,ErrMarketUnavailable):
        writeError(w,http.StatusUnprocessableEntity,"active membership in an enabled market is required")
    case errors.Is(err,ErrGeographyCatalogUnavailable):
        writeError(w,http.StatusServiceUnavailable,"geography catalog is unavailable")
    case errors.Is(err,ErrGeographyNodeUnavailable), errors.Is(err,ErrInvalidGeographyRequest):
        writeError(w,http.StatusUnprocessableEntity,"service area is not selectable in the market geography catalog")
    case errors.Is(err,ErrInvalidProviderMarketCode):
        writeError(w,http.StatusBadRequest,"invalid market code")
    default:
        writeError(w,http.StatusInternalServerError,"provider service-area operation failed")
    }
}

func decodeProviderServiceAreaBody(w http.ResponseWriter,r *http.Request,target any) bool {
    decoder := json.NewDecoder(http.MaxBytesReader(w,r.Body,16*1024))
    decoder.DisallowUnknownFields()
    if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
        writeError(w,http.StatusBadRequest,"invalid provider service-area payload")
        return false
    }
    return true
}

func (h *Handler) professionalServiceAreas(w http.ResponseWriter,r *http.Request) {
    w.Header().Set("Cache-Control","private, no-store")
    actor,err := h.actorForRole(r,RoleProfessional)
    if err != nil { writeProfessionalMarketAuthError(w,err); return }
    items,err := h.Store.ListProviderServiceAreas(r.Context(),actor)
    if err != nil { writeProviderServiceAreaError(w,err); return }
    writeJSON(w,http.StatusOK,map[string]any{"service_areas":items})
}

func (h *Handler) createProfessionalServiceArea(w http.ResponseWriter,r *http.Request) {
    w.Header().Set("Cache-Control","private, no-store")
    actor,err := h.actorForRole(r,RoleProfessional)
    if err != nil { writeProfessionalMarketAuthError(w,err); return }
    var input struct {
        MarketCode string `json:"market_code"`
        RegionCode string `json:"region_code"`
        CityCode string `json:"city_code"`
        AreaCode string `json:"area_code"`
    }
    if !decodeProviderServiceAreaBody(w,r,&input) { return }
    item,created,err := h.Store.CreateProviderServiceArea(r.Context(),actor,input.MarketCode,input.RegionCode,input.CityCode,input.AreaCode)
    if err != nil { writeProviderServiceAreaError(w,err); return }
    w.Header().Set("ETag","\""+strconv.Itoa(item.Version)+"\"")
    status := http.StatusOK
    if created { status=http.StatusCreated }
    writeJSON(w,status,map[string]any{"service_area":item,"created":created})
}

func (h *Handler) updateProfessionalServiceArea(w http.ResponseWriter,r *http.Request,id string) {
    w.Header().Set("Cache-Control","private, no-store")
    expectedVersion,err := parseProviderMarketVersion(r.Header.Get("If-Match"))
    if err != nil {
        if errors.Is(err,ErrInvalidProviderMarketVersion) { writeError(w,http.StatusBadRequest,"invalid service-area version") } else { writeProviderServiceAreaError(w,err) }
        return
    }
    if expectedVersion == 0 { writeProviderServiceAreaError(w,ErrProviderServiceAreaPreconditionRequired); return }
    actor,err := h.actorForRole(r,RoleProfessional)
    if err != nil { writeProfessionalMarketAuthError(w,err); return }
    var input struct {
        MarketCode string `json:"market_code"`
        RegionCode string `json:"region_code"`
        CityCode string `json:"city_code"`
        AreaCode string `json:"area_code"`
    }
    if !decodeProviderServiceAreaBody(w,r,&input) { return }
    item,err := h.Store.UpdateProviderServiceArea(r.Context(),actor,id,input.MarketCode,input.RegionCode,input.CityCode,input.AreaCode,expectedVersion)
    if err != nil { writeProviderServiceAreaError(w,err); return }
    w.Header().Set("ETag","\""+strconv.Itoa(item.Version)+"\"")
    writeJSON(w,http.StatusOK,map[string]any{"service_area":item})
}

func (h *Handler) deleteProfessionalServiceArea(w http.ResponseWriter,r *http.Request,id string) {
    w.Header().Set("Cache-Control","private, no-store")
    expectedVersion,err := parseProviderMarketVersion(r.Header.Get("If-Match"))
    if err != nil {
        if errors.Is(err,ErrInvalidProviderMarketVersion) { writeError(w,http.StatusBadRequest,"invalid service-area version") } else { writeProviderServiceAreaError(w,err) }
        return
    }
    actor,err := h.actorForRole(r,RoleProfessional)
    if err != nil { writeProfessionalMarketAuthError(w,err); return }
    item,err := h.Store.DeactivateProviderServiceArea(r.Context(),actor,id,expectedVersion)
    if err != nil { writeProviderServiceAreaError(w,err); return }
    w.Header().Set("ETag","\""+strconv.Itoa(item.Version)+"\"")
    writeJSON(w,http.StatusOK,map[string]any{"service_area":item})
}

func parseProfessionalServiceAreaPath(path string) (string,bool) {
    const prefix = "/v1/professional/service-areas/"
    if !strings.HasPrefix(path,prefix) { return "",false }
    id := strings.TrimPrefix(path,prefix)
    if id == "" || strings.Contains(id,"/") || len(id)>200 { return "",false }
    return id,true
}
