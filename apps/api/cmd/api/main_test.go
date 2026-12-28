package main

import (
	"context"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilotproviders/openaicompat"
)

func clearSupportCopilotEnv(t *testing.T) {
	t.Helper()
	for _,name:=range []string{
		"SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON","SUPPORT_COPILOT_REDACTOR",
		"SUPPORT_COPILOT_MODEL_ENDPOINT","SUPPORT_COPILOT_MODEL_PROVIDER","SUPPORT_COPILOT_MODEL_NAME",
		"SUPPORT_COPILOT_MODEL_VERSION","SUPPORT_COPILOT_MODEL_AUTH_MODE","SUPPORT_COPILOT_MODEL_API_KEY",
		"SUPPORT_COPILOT_TIMEOUT","SUPPORT_COPILOT_MIN_CONFIDENCE","SUPPORT_COPILOT_ALLOW_INSECURE_LOOPBACK",
	} { t.Setenv(name,"") }
}

func TestConfigureSupportCopilotDefaultsToDisabled(t *testing.T) {
	clearSupportCopilotEnv(t)
	service,err:=configureSupportCopilot(&marketplace.Store{},"production")
	if err!=nil { t.Fatal(err) }
	if service.Model!=nil || service.Redactor!=nil { t.Fatal("model or redactor must not be implicitly enabled") }
	allowed,decision,err:=service.Policy.AllowsExternalInference(context.Background(),"tenant-a","OM","en")
	if err!=nil || allowed || decision!="no_matching_data_processing_policy" {
		t.Fatalf("default policy did not fail closed: allowed=%v decision=%q err=%v",allowed,decision,err)
	}
}

func TestConfigureSupportCopilotRequiresExplicitRedactorAndProvider(t *testing.T) {
	clearSupportCopilotEnv(t)
	t.Setenv("SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON",`[{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"dp-v1","external_inference_allowed":true}]`)
	service,err:=configureSupportCopilot(&marketplace.Store{},"production")
	if err!=nil { t.Fatal(err) }
	allowed,_,err:=service.Policy.AllowsExternalInference(context.Background(),"tenant-a","OM","en")
	if err!=nil || !allowed { t.Fatalf("explicit exact policy not loaded: allowed=%v err=%v",allowed,err) }
	if service.Redactor!=nil || service.Model!=nil { t.Fatal("policy alone must not enable inference without explicit redactor and model") }
}

func TestConfigureSupportCopilotRejectsInvalidPolicyAndPartialProvider(t *testing.T) {
	clearSupportCopilotEnv(t)
	t.Setenv("SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON",`[{"tenant_id":"*","market_code":"OM","locale":"en","version":"v1","external_inference_allowed":true}]`)
	if _,err:=configureSupportCopilot(&marketplace.Store{},"production");err==nil { t.Fatal("wildcard tenant policy accepted") }
	clearSupportCopilotEnv(t)
	t.Setenv("SUPPORT_COPILOT_MODEL_NAME","model-only")
	if _,err:=configureSupportCopilot(&marketplace.Store{},"production");err==nil { t.Fatal("partial model configuration accepted") }
	clearSupportCopilotEnv(t)
	t.Setenv("SUPPORT_COPILOT_MIN_CONFIDENCE","1.1")
	if _,err:=configureSupportCopilot(&marketplace.Store{},"production");err==nil { t.Fatal("invalid confidence threshold accepted") }
	clearSupportCopilotEnv(t)
	t.Setenv("SUPPORT_COPILOT_MIN_CONFIDENCE","NaN")
	if _,err:=configureSupportCopilot(&marketplace.Store{},"production");err==nil { t.Fatal("NaN confidence threshold accepted") }
	clearSupportCopilotEnv(t)
	if _,err:=configureSupportCopilot(&marketplace.Store{},"production");err==nil { t.Fatal("partial model configuration accepted") }
}

func TestConfigureSupportCopilotEnablesOnlyExplicitLocalDevelopmentConfiguration(t *testing.T) {
	clearSupportCopilotEnv(t)
	t.Setenv("SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON",`[{"tenant_id":"tenant-a","market_code":"OM","locale":"en","version":"dp-v1","external_inference_allowed":true}]`)
	t.Setenv("SUPPORT_COPILOT_REDACTOR","regex-v1")
	t.Setenv("SUPPORT_COPILOT_MODEL_ENDPOINT","http://127.0.0.1:12345/v1/chat/completions")
	t.Setenv("SUPPORT_COPILOT_MODEL_PROVIDER","local")
	t.Setenv("SUPPORT_COPILOT_MODEL_NAME","local-model")
	t.Setenv("SUPPORT_COPILOT_MODEL_VERSION","local-v1")
	t.Setenv("SUPPORT_COPILOT_MODEL_AUTH_MODE","none")
	t.Setenv("SUPPORT_COPILOT_ALLOW_INSECURE_LOOPBACK","true")
	service,err:=configureSupportCopilot(&marketplace.Store{},"development")
	if err!=nil { t.Fatal(err) }
	if _,ok:=service.Redactor.(supportcopilot.RegexRedactor);!ok { t.Fatalf("explicit redactor not selected: %T",service.Redactor) }
	if _,ok:=service.Model.(*openaicompat.Model);!ok { t.Fatalf("explicit model not selected: %T",service.Model) }
	if _,ok:=service.Policy.(*supportcopilot.ConfiguredInferencePolicy);!ok { t.Fatalf("configured policy not selected: %T",service.Policy) }
	if _,err=configureSupportCopilot(&marketplace.Store{},"production");err==nil { t.Fatal("production must reject insecure loopback endpoint") }
	if _,err=configureSupportCopilot(&marketplace.Store{},"staging");err==nil { t.Fatal("staging must reject insecure loopback endpoint") }
}
