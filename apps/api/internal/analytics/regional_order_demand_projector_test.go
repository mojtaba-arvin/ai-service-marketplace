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
		{name:"legacy event without regional fields",data:`{"order_id":"o1","status":"requested","scheduled_at":"2026-12-10T09:00:00Z"}`},
		{name:"catalog unavailable",data:`{"regional_dimensions_status":"catalog_unavailable","scheduled_at":"2026-12-10T09:00:00Z"}`},
		{name:"node unavailable",data:`{"regional_dimensions_status":"node_unavailable","scheduled_at":"2026-12-10T09:00:00Z"}`},
		{name:"validated regional fields",data:`{"regional_dimensions_status":"validated","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair","scheduled_at":"2026-12-10T09:00:00Z"}`,wantRegional:true},
		{name:"missing status",data:`{"region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair","scheduled_at":"2026-12-10T09:00:00Z"}`,wantReason:"missing_regional_dimensions_status"},
		{name:"partial dimensions",data:`{"regional_dimensions_status":"validated","region_code":"region-north","city_code":"city-muscat","scheduled_at":"2026-12-10T09:00:00Z"}`,wantReason:"incomplete_regional_dimensions"},
		{name:"unvalidated dimensions leaked",data:`{"regional_dimensions_status":"catalog_unavailable","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair","scheduled_at":"2026-12-10T09:00:00Z"}`,wantReason:"unvalidated_regional_dimensions_present"},
		{name:"invalid status",data:`{"regional_dimensions_status":"guessed","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair","scheduled_at":"2026-12-10T09:00:00Z"}`,wantReason:"invalid_regional_dimensions_status"},
		{name:"whitespace padded code",data:`{"regional_dimensions_status":"validated","region_code":" region-north","city_code":"city-muscat","area_code":"area-khuwair","scheduled_at":"2026-12-10T09:00:00Z"}`,wantReason:"invalid_region_code"},
		{name:"invalid code characters",data:`{"regional_dimensions_status":"validated","region_code":"north region","city_code":"city-muscat","area_code":"area-khuwair","scheduled_at":"2026-12-10T09:00:00Z"}`,wantReason:"invalid_region_code"},
		{name:"invalid scheduled timestamp",data:`{"regional_dimensions_status":"catalog_unavailable","scheduled_at":"not-a-time"}`,wantReason:"invalid_order_scheduled_at"},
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
