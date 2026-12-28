package supportcopilot

import (
	"context"
	"testing"
)

func TestConfiguredInferencePolicyRequiresExactTenantMarketLocaleAndVersion(t *testing.T) {
	policy,err:=ParseInferencePolicies(`[{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"dp-v3","external_inference_allowed":true}]`)
	if err!=nil { t.Fatal(err) }
	for _,tc:=range []struct{tenant,market,locale string;want bool;decision string}{
		{"tenant-a","OM","en",true,"policy_allowed:dp-v3"},
		{"tenant-b","OM","en",false,"no_matching_data_processing_policy"},
		{"tenant-a","OM","ar",false,"no_matching_data_processing_policy"},
		{"tenant-a","AE","en",false,"no_matching_data_processing_policy"},
	} {
		got,decision,err:=policy.AllowsExternalInference(context.Background(),tc.tenant,tc.market,tc.locale)
		if err!=nil || got!=tc.want || decision!=tc.decision { t.Fatalf("policy for %s/%s/%s = %v,%q,%v",tc.tenant,tc.market,tc.locale,got,decision,err) }
	}
}
func TestConfiguredInferencePolicyDenialAndInvalidConfigurationFailClosed(t *testing.T) {
	denied,err:=ParseInferencePolicies(`[{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"dp-v4","external_inference_allowed":false}]`)
	if err!=nil { t.Fatal(err) }
	allowed,decision,err:=denied.AllowsExternalInference(context.Background(),"tenant-a","OM","en")
	if err!=nil || allowed || decision!="policy_denied:dp-v4" { t.Fatalf("explicit denial was not honored: %v %q %v",allowed,decision,err) }
	for _,raw:=range []string{
		`[{"tenant_id":"tenant-a","market_code":"om","locale":"en","version":"v1","external_inference_allowed":true}]`,
		`[{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"v1","external_inference_allowed":true},{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"v2","external_inference_allowed":true}]`,
		`[{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"v1","external_inference_allowed":true,"wildcard":true}]`,
		`{"tenant_id":"tenant-a"}`,
	} {
		if _,err:=ParseInferencePolicies(raw);err==nil { t.Fatalf("invalid policy configuration accepted: %s",raw) }
	}
	empty,err:=ParseInferencePolicies("")
	if err!=nil { t.Fatal(err) }
	allowed,decision,err=empty.AllowsExternalInference(context.Background(),"tenant-a","OM","en")
	if err!=nil || allowed || decision!="no_matching_data_processing_policy" { t.Fatalf("empty configuration must deny: %v %q %v",allowed,decision,err) }
}
