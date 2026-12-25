package analytics

import (
	"encoding/json"
	"testing"
)

func TestOrderCreatedRegionalDataValidation(t *testing.T) {
	cases:=[]struct{
		name string
		data string
		wantRegional bool
		wantReason string
	}{
		{name:"legacy event without regional fields",data:`{"order_id":"o1","status":"requested"}`},
		{name:"catalog unavailable",data:`{"regional_dimensions_status":"catalog_unavailable"}`},
		{name:"node unavailable",data:`{"regional_dimensions_status":"node_unavailable"}`},
		{name:"validated regional fields",data:`{"regional_dimensions_status":"validated","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair"}`,wantRegional:true},
		{name:"missing status",data:`{"region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair"}`,wantReason:"missing_regional_dimensions_status"},
		{name:"partial dimensions",data:`{"regional_dimensions_status":"validated","region_code":"region-north","city_code":"city-muscat"}`,wantReason:"incomplete_regional_dimensions"},
		{name:"unvalidated dimensions leaked",data:`{"regional_dimensions_status":"catalog_unavailable","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair"}`,wantReason:"unvalidated_regional_dimensions_present"},
		{name:"invalid status",data:`{"regional_dimensions_status":"guessed","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair"}`,wantReason:"invalid_regional_dimensions_status"},
		{name:"whitespace padded code",data:`{"regional_dimensions_status":"validated","region_code":" region-north","city_code":"city-muscat","area_code":"area-khuwair"}`,wantReason:"invalid_region_code"},
		{name:"invalid code characters",data:`{"regional_dimensions_status":"validated","region_code":"north region","city_code":"city-muscat","area_code":"area-khuwair"}`,wantReason:"invalid_region_code"},
	}
	for _,tc:=range cases {
		t.Run(tc.name,func(t *testing.T){
			regional,reason:=orderCreatedRegionalDataErrorCode(json.RawMessage(tc.data))
			if regional!=tc.wantRegional || reason!=tc.wantReason {
				t.Fatalf("validation=(regional=%v, reason=%q), want (regional=%v, reason=%q)",regional,reason,tc.wantRegional,tc.wantReason)
			}
		})
	}
}
