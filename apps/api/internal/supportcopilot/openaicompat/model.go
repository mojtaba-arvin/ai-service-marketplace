// Package openaicompat implements a bounded OpenAI-compatible provider adapter
// for the advisory Support Copilot boundary.
package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
)

var (
	ErrInvalidConfiguration = errors.New("invalid support copilot model configuration")
	ErrInvalidInput = errors.New("invalid support copilot model input")
	ErrProviderUnavailable = errors.New("support copilot model provider unavailable")
	ErrBudgetExhausted = errors.New("support copilot model provider budget exhausted")
	ErrProviderRejected = errors.New("support copilot model provider rejected request")
	ErrInvalidProviderReply = errors.New("support copilot model provider returned invalid reply")
	ErrRequestTooLarge = errors.New("support copilot model request too large")
	ErrResponseTooLarge = errors.New("support copilot model response too large")
)

type AuthMode string
const (
	AuthBearer AuthMode = "bearer"
	AuthNone AuthMode = "none"
)

const (
	defaultRequestLimit int64 = 32*1024
	defaultResponseLimit int64 = 64*1024
	maxRequestLimit int64 = 128*1024
	maxResponseLimit int64 = 256*1024
	defaultOutputTokens = 1200
	maxOutputTokens = 2048
)

type Config struct {
	Endpoint string
	Provider string
	Model string
	Version string
	APIKey string
	AuthMode AuthMode
	Timeout time.Duration
	MaxRequestBytes int64
	MaxResponseBytes int64
	MaxOutputTokens int
	AllowInsecureLoopback bool
}

type Model struct {
	endpoint string
	provider string
	model string
	version string
	apiKey string
	authMode AuthMode
	maxRequestBytes int64
	maxResponseBytes int64
	maxOutputTokens int
	client *http.Client
}

type chatRequest struct {
	Model string `json:"model"`
	Temperature float64 `json:"temperature"`
	TopP float64 `json:"top_p"`
	MaxTokens int `json:"max_tokens"`
	N int `json:"n"`
	Stream bool `json:"stream"`
	ResponseFormat responseFormat `json:"response_format"`
	Messages []chatMessage `json:"messages"`
}
type responseFormat struct {
	Type string `json:"type"`
	JSONSchema jsonSchema `json:"json_schema"`
}
type jsonSchema struct {
	Name string `json:"name"`
	Strict bool `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}
type chatMessage struct { Role string `json:"role"`; Content string `json:"content"` }
type chatResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message struct {
			Role string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

var suggestionSchema=json.RawMessage(`{
	"type":"object","additionalProperties":false,
	"required":["response_draft","suggested_next_step","uncertainty","confidence","abstain","citations"],
	"properties":{
		"response_draft":{"type":"string","maxLength":1200},
		"suggested_next_step":{"type":"string","maxLength":500},
		"uncertainty":{"type":"string","minLength":4,"maxLength":500},
		"confidence":{"type":"number","minimum":0,"maximum":1},
		"abstain":{"type":"boolean"},
		"citations":{"type":"array","maxItems":8,"items":{
			"type":"object","additionalProperties":false,
			"required":["article_id","revision_no","policy_version"],
			"properties":{
				"article_id":{"type":"string","minLength":1,"maxLength":200},
				"revision_no":{"type":"integer","minimum":1},
				"policy_version":{"type":"string","minLength":1,"maxLength":128}
			}
		}}
	}
}`)

func New(config Config)(*Model,error) {
	endpoint,err:=validateEndpoint(config.Endpoint,config.AllowInsecureLoopback)
	if err!=nil { return nil,err }
	if !validLine(config.Provider,128) || !validLine(config.Model,128) || !validLine(config.Version,128) ||
		config.Timeout<=0 || config.Timeout>2*time.Minute { return nil,ErrInvalidConfiguration }
	switch config.AuthMode {
	case AuthBearer:
		if !validLine(config.APIKey,4096) { return nil,ErrInvalidConfiguration }
	case AuthNone:
		if config.APIKey!="" { return nil,ErrInvalidConfiguration }
	default:
		return nil,ErrInvalidConfiguration
	}
	requestLimit:=config.MaxRequestBytes
	if requestLimit==0 { requestLimit=defaultRequestLimit }
	responseLimit:=config.MaxResponseBytes
	if responseLimit==0 { responseLimit=defaultResponseLimit }
	outputLimit:=config.MaxOutputTokens
	if outputLimit==0 { outputLimit=defaultOutputTokens }
	if requestLimit<1 || requestLimit>maxRequestLimit || responseLimit<1 || responseLimit>maxResponseLimit ||
		outputLimit<1 || outputLimit>maxOutputTokens { return nil,ErrInvalidConfiguration }
	client:=&http.Client{Timeout:config.Timeout}
	client.CheckRedirect=func(_ *http.Request,_ []*http.Request)error{return http.ErrUseLastResponse}
	return &Model{endpoint:endpoint,provider:config.Provider,model:config.Model,version:config.Version,
		apiKey:config.APIKey,authMode:config.AuthMode,maxRequestBytes:requestLimit,maxResponseBytes:responseLimit,
		maxOutputTokens:outputLimit,client:client},nil
}

func validateEndpoint(raw string,allowInsecureLoopback bool)(string,error) {
	if raw=="" || strings.TrimSpace(raw)!=raw || !utf8.ValidString(raw) || hasControl(raw) { return "",ErrInvalidConfiguration }
	parsed,err:=url.Parse(raw)
	if err!=nil || !parsed.IsAbs() || parsed.Hostname()=="" || parsed.User!=nil || parsed.Fragment!="" ||
		parsed.RawQuery!="" || parsed.ForceQuery || parsed.Opaque!="" || !strings.HasSuffix(parsed.Path,"/chat/completions") {
		return "",ErrInvalidConfiguration
	}
	if parsed.Scheme=="https" { return parsed.String(),nil }
	if parsed.Scheme=="http" && allowInsecureLoopback && isLoopbackHost(parsed.Hostname()) { return parsed.String(),nil }
	return "",ErrInvalidConfiguration
}
func isLoopbackHost(host string)bool {
	if strings.EqualFold(host,"localhost") { return true }
	ip:=net.ParseIP(host);return ip!=nil && ip.IsLoopback()
}
func validLine(value string,max int)bool {
	if value=="" || strings.TrimSpace(value)!=value || len(value)>max || !utf8.ValidString(value) || hasControl(value) { return false }
	return true
}

func validText(value string,max int)bool {
	if value=="" || len(value)>max || !utf8.ValidString(value) { return false }
	for _,r:=range value {
		if r==0 || r==0x7f || (r<0x20 && r!='\\n' && r!='\\r' && r!='\\t') { return false }
	}
	return true
}

func hasControl(value string)bool { for _,r:=range value { if r<0x20 || r==0x7f { return true } };return false }

func (m *Model) Generate(ctx context.Context,input supportcopilot.ModelInput)(supportcopilot.ModelOutput,error) {
	if m==nil || m.client==nil || ctx==nil { return supportcopilot.ModelOutput{},ErrInvalidConfiguration }
	if input.PromptID!=supportcopilot.PromptID || input.PromptVersion!=supportcopilot.PromptVersion ||
		input.SchemaVersion!=supportcopilot.SchemaVersion || !validText(input.SystemPrompt,8000) ||
		input.Case.MarketCode=="" || input.Case.Locale=="" || input.Case.Title=="" || input.Case.Description=="" ||
		len(input.Evidence)==0 || len(input.Evidence)>12 { return supportcopilot.ModelOutput{},ErrInvalidInput }
	userInput:=struct {
		PromptID string `json:"prompt_id"`
		PromptVersion string `json:"prompt_version"`
		SchemaVersion string `json:"schema_version"`
		Case supportcopilot.PromptCase `json:"case"`
		Evidence []supportcopilot.PromptEvidence `json:"evidence"`
	}{input.PromptID,input.PromptVersion,input.SchemaVersion,input.Case,input.Evidence}
	userJSON,err:=json.Marshal(userInput)
	if err!=nil { return supportcopilot.ModelOutput{},ErrInvalidInput }
	request:=chatRequest{Model:m.model,Temperature:0,TopP:1,MaxTokens:m.maxOutputTokens,N:1,Stream:false,
		ResponseFormat:responseFormat{Type:"json_schema",JSONSchema:jsonSchema{Name:"support_copilot_suggestion",Strict:true,Schema:suggestionSchema}},
		Messages:[]chatMessage{{Role:"system",Content:input.SystemPrompt},{Role:"user",Content:string(userJSON)}}}
	encoded,err:=json.Marshal(request)
	if err!=nil { return supportcopilot.ModelOutput{},ErrInvalidInput }
	if int64(len(encoded))>m.maxRequestBytes { return supportcopilot.ModelOutput{},ErrRequestTooLarge }
	httpReq,err:=http.NewRequestWithContext(ctx,http.MethodPost,m.endpoint,bytes.NewReader(encoded))
	if err!=nil { return supportcopilot.ModelOutput{},ErrInvalidInput }
	httpReq.Header.Set("Content-Type","application/json")
	httpReq.Header.Set("Accept","application/json")
	if m.authMode==AuthBearer { httpReq.Header.Set("Authorization","Bearer "+m.apiKey) }
	response,err:=m.client.Do(httpReq)
	if err!=nil { return supportcopilot.ModelOutput{},ErrProviderUnavailable }
	defer response.Body.Close()
	if response.StatusCode<200 || response.StatusCode>=300 {
		if response.StatusCode==http.StatusTooManyRequests { return supportcopilot.ModelOutput{},ErrBudgetExhausted }; if response.StatusCode>=500 { return supportcopilot.ModelOutput{},ErrProviderUnavailable }
		return supportcopilot.ModelOutput{},ErrProviderRejected
	}
	body,err:=io.ReadAll(io.LimitReader(response.Body,m.maxResponseBytes+1))
	if err!=nil { return supportcopilot.ModelOutput{},ErrProviderUnavailable }
	if int64(len(body))>m.maxResponseBytes { return supportcopilot.ModelOutput{},ErrResponseTooLarge }
	var decoded chatResponse
	if err=json.Unmarshal(body,&decoded);err!=nil || len(decoded.Choices)!=1 { return supportcopilot.ModelOutput{},ErrInvalidProviderReply }
	choice:=decoded.Choices[0]
	if choice.FinishReason!="stop" || choice.Message.Role!="assistant" || choice.Message.Content=="" || len(choice.Message.Content)>16*1024 {
		return supportcopilot.ModelOutput{},ErrInvalidProviderReply
	}
	return supportcopilot.ModelOutput{JSON:[]byte(choice.Message.Content),Provider:m.provider,Name:m.model,Version:m.version},nil
}

func (c Config) String() string {
	return fmt.Sprintf("provider=%s model=%s version=%s",c.Provider,c.Model,c.Version)
}
