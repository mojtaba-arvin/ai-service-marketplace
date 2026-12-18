package marketplace

import (
    "errors"
    "testing"
)

func TestNormalizeProviderServiceAreaInput(t *testing.T) {
    market,region,city,area,err := normalizeProviderServiceAreaInput(" om "," region-1 "," city-1 "," area-1 ")
    if err != nil { t.Fatal(err) }
    if market!="OM" || region!="region-1" || city!="city-1" || area!="area-1" {
        t.Fatalf("normalized service-area input = %q/%q/%q/%q",market,region,city,area)
    }
    if _,_,_,_,err = normalizeProviderServiceAreaInput("bad code","region-1","city-1","area-1"); !errors.Is(err,ErrInvalidProviderMarketCode) {
        t.Fatalf("invalid market code error = %v",err)
    }
    if market,_,_,_,err = normalizeProviderServiceAreaInput("mena","region-1","city-1","area-1"); err != nil || market!="MENA" {
        t.Fatalf("valid extended market code normalization = %q, %v",market,err)
    }
    if _,_,_,_,err = normalizeProviderServiceAreaInput("OM","region with spaces","city-1","area-1"); !errors.Is(err,ErrInvalidGeographyRequest) {
        t.Fatalf("invalid geography code error = %v",err)
    }
}

func TestParseProfessionalServiceAreaPath(t *testing.T) {
    id,ok := parseProfessionalServiceAreaPath("/v1/professional/service-areas/area-id_123")
    if !ok || id!="area-id_123" { t.Fatalf("parsed path = %q, %v",id,ok) }
    for _,path := range []string{
        "/v1/professional/service-areas/",
        "/v1/professional/service-areas/a/b",
        "/v1/professional/service-areas/../private",
        "/v1/professional/markets/OM",
    } {
        if _,ok := parseProfessionalServiceAreaPath(path); ok {
            t.Fatalf("invalid service-area path accepted: %q",path)
        }
    }
}
