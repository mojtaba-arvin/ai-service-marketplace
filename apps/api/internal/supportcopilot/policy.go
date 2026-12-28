package supportcopilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

var ErrInvalidInferencePolicy = errors.New("invalid support copilot inference policy")

type DataProcessingPolicy struct {
	TenantID string `json:"tenant_id"`
	MarketCode string `json:"market_code"`
	Locale string `json:"locale"`
	Version string `json:"version"`
	ExternalInferenceAllowed bool `json:"external_inference_allowed"`
}

type ConfiguredInferencePolicy struct {
	policies map[string]DataProcessingPolicy
}

func ParseInferencePolicies(raw string) (*ConfiguredInferencePolicy,error) {
	if strings.TrimSpace(raw)=="" { return NewConfiguredInferencePolicy(nil) }
	if len(raw)>256*1024 || !utf8.ValidString(raw) { return nil,ErrInvalidInferencePolicy }
	decoder:=json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	var entries []DataProcessingPolicy
	if err:=decoder.Decode(&entries);err!=nil { return nil,ErrInvalidInferencePolicy }
	if err:=decoder.Decode(new(any));!errors.Is(err,io.EOF) { return nil,ErrInvalidInferencePolicy }
	return NewConfiguredInferencePolicy(entries)
}

func NewConfiguredInferencePolicy(entries []DataProcessingPolicy) (*ConfiguredInferencePolicy,error) {
	if len(entries)>1000 { return nil,ErrInvalidInferencePolicy }
	result:=&ConfiguredInferencePolicy{policies:make(map[string]DataProcessingPolicy,len(entries))}
	for _,entry:=range entries {
		entry.TenantID=strings.TrimSpace(entry.TenantID)
		entry.MarketCode=strings.TrimSpace(entry.MarketCode)
		entry.Locale=strings.TrimSpace(entry.Locale)
		entry.Version=strings.TrimSpace(entry.Version)
		if !validPolicyField(entry.TenantID,120) || strings.ContainsAny(entry.TenantID,"*?") ||
			!validPolicyField(entry.MarketCode,8) || strings.ContainsAny(entry.MarketCode,"*?") ||
			entry.MarketCode!=strings.ToUpper(entry.MarketCode) || !validPolicyField(entry.Locale,35) ||
			strings.ContainsAny(entry.Locale,"*?") || !validPolicyField(entry.Version,128) {
			return nil,ErrInvalidInferencePolicy
		}
		key:=policyKey(entry.TenantID,entry.MarketCode,entry.Locale)
		if _,exists:=result.policies[key];exists { return nil,ErrInvalidInferencePolicy }
		result.policies[key]=entry
	}
	return result,nil
}

func (p *ConfiguredInferencePolicy) AllowsExternalInference(_ context.Context,tenantID,marketCode,locale string)(bool,string,error) {
	if p==nil { return false,"no_matching_data_processing_policy",nil }
	entry,ok:=p.policies[policyKey(strings.TrimSpace(tenantID),strings.TrimSpace(marketCode),strings.TrimSpace(locale))]
	if !ok { return false,"no_matching_data_processing_policy",nil }
	if !entry.ExternalInferenceAllowed { return false,"policy_denied:"+entry.Version,nil }
	return true,"policy_allowed:"+entry.Version,nil
}

func policyKey(tenantID,marketCode,locale string) string {
	return tenantID+"\x00"+marketCode+"\x00"+locale
}

func validPolicyField(value string,max int) bool {
	if value=="" || len(value)>max || strings.TrimSpace(value)!=value || !utf8.ValidString(value) { return false }
	for _,r:=range value { if r<0x20 || r==0x7f { return false } }
	return true
}
