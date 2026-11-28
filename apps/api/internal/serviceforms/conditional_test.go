package serviceforms

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "testing"
)

func conditionalDefinition() Definition {
 d:=validDefinition()
 d.Schema.Properties["symptoms"]=Schema{Type:"array",MinItems:ptr(1),Items:&Schema{Type:"string"},
  VisibleWhen:&Condition{Version:1,All:[]Condition{
   {Field:"urgent",Op:"eq",Value:true},
   {Any:[]Condition{{Field:"rooms",Op:"in",Value:[]any{float64(1),float64(2)}},{Not:&Condition{Field:"unit_model",Op:"eq",Value:"Unknown"}}}},
  }},
 }
 d.Schema.Properties["notes"]=Schema{Type:"string",RequiredWhen:&Condition{Version:1,Field:"urgent",Op:"eq",Value:true}}
 return d
}

func TestConditionalAnswersVisibilityAndRequiredness(t *testing.T) {
 d:=conditionalDefinition()
 if err:=ValidateAnswers(d,[]byte(`{"unit_model":"Split AC","rooms":2,"urgent":true,"symptoms":["noise"],"notes":"urgent"}`));err!=nil {t.Fatalf("active fields rejected: %v",err)}
 if err:=ValidateAnswers(d,[]byte(`{"unit_model":"Split AC","rooms":3,"urgent":false}`));err!=nil {t.Fatalf("inactive optional fields should be omitted: %v",err)}
 if err:=ValidateAnswers(d,[]byte(`{"unit_model":"Split AC","rooms":3,"urgent":false,"symptoms":["stale"]}`));err==nil {t.Fatal("hidden stale field accepted")}
 if err:=ValidateAnswers(d,[]byte(`{"unit_model":"Split AC","rooms":2,"urgent":true,"symptoms":["noise"]}`));err==nil {t.Fatal("conditionally required notes accepted as missing")}
}

func TestConditionalAnswersNestedGroupsAndBoundaryValues(t *testing.T) {
 d:=conditionalDefinition()
 cases:=[]struct{name string;rooms int;model string;wantValid bool}{
  {"all true",2,"Split AC",true},
  {"any branch",1,"Unknown",true},
  {"any false",3,"Unknown",false},
  {"integer lower boundary",1,"Split AC",true},
  {"integer upper boundary",20,"Split AC",true},
  {"integer above maximum",21,"Split AC",false},
 }
 for _,tc:=range cases { t.Run(tc.name,func(t *testing.T){
  raw:=fmt.Sprintf(`{"unit_model":%q,"rooms":%d,"urgent":true,"symptoms":["x"],"notes":"n"}`,tc.model,tc.rooms)
  err:=ValidateAnswers(d,[]byte(raw));if (err==nil)!=tc.wantValid {t.Fatalf("want valid=%v, got %v",tc.wantValid,err)}
 })}
}

func TestMalformedConditionsAreRejected(t *testing.T) {
 cases:=map[string]func(*Definition){
  "unsupported version":func(d *Definition){c:=Condition{Version:2,Field:"urgent",Op:"eq",Value:true};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "unknown field":func(d *Definition){c:=Condition{Version:1,Field:"missing",Op:"eq",Value:true};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "unknown operator":func(d *Definition){c:=Condition{Version:1,Field:"urgent",Op:"exec",Value:true};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "wrong scalar type":func(d *Definition){c:=Condition{Version:1,Field:"urgent",Op:"eq",Value:"yes"};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "empty group":func(d *Definition){c:=Condition{Version:1,All:[]Condition{}};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "mixed forms":func(d *Definition){c:=Condition{Version:1,Field:"urgent",Op:"eq",Value:true,All:[]Condition{{Field:"rooms",Op:"eq",Value:float64(1)}}};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "conditional source":func(d *Definition){source:=Condition{Version:1,Field:"rooms",Op:"eq",Value:float64(1)};d.Schema.Properties["urgent"]=Schema{Type:"boolean",VisibleWhen:&source};target:=Condition{Version:1,Field:"urgent",Op:"eq",Value:true};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&target}},
  "array items condition":func(d *Definition){c:=Condition{Version:1,Field:"urgent",Op:"eq",Value:true};d.Schema.Properties["symptoms"]=Schema{Type:"array",Items:&Schema{Type:"string",VisibleWhen:&c}}},
  "membership exceeds limit":func(d *Definition){values:=make([]any,17);for i:=range values{values[i]=true};c:=Condition{Version:1,Field:"urgent",Op:"in",Value:values};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
  "empty membership":func(d *Definition){c:=Condition{Version:1,Field:"urgent",Op:"in",Value:[]any{}};d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&c}},
 }
 for name,mutate:=range cases {t.Run(name,func(t *testing.T){d:=conditionalDefinition();mutate(&d);if err:=ValidateDefinition(d);err==nil{t.Fatal("malformed condition accepted")}})}
}

func TestConditionDepthAndNodeLimits(t *testing.T) {
 d:=conditionalDefinition()
 nested:=Condition{Field:"urgent",Op:"eq",Value:true}
 for i:=0;i<5;i++ {child:=nested;nested=Condition{Not:&child}}
 d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&Condition{Version:1,Not:&nested}}
 if err:=ValidateDefinition(d);err==nil {t.Fatal("condition depth above four accepted")}
 d=conditionalDefinition()
 children:=make([]Condition,8)
 for i:=range children {leaves:=make([]Condition,4);for j:=range leaves{leaves[j]=Condition{Field:"urgent",Op:"eq",Value:true}};children[i]=Condition{All:leaves}}
 d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&Condition{Version:1,All:children}}
 if err:=ValidateDefinition(d);err==nil {t.Fatal("condition tree above 32 nodes accepted")}
}

func TestConditionEvaluationTruthTable(t *testing.T) {
 answers:=map[string]any{"urgent":true,"rooms":float64(2)}
 cases:=[]struct{name string;condition Condition;want bool}{
  {"eq",Condition{Version:1,Field:"urgent",Op:"eq",Value:true},true},
  {"ne",Condition{Version:1,Field:"urgent",Op:"ne",Value:false},true},
  {"in",Condition{Version:1,Field:"rooms",Op:"in",Value:[]any{float64(1),float64(2)}},true},
  {"not_in",Condition{Version:1,Field:"rooms",Op:"not_in",Value:[]any{float64(1),float64(3)}},true},
  {"all",Condition{Version:1,All:[]Condition{{Field:"urgent",Op:"eq",Value:true},{Field:"rooms",Op:"eq",Value:float64(2)}}},true},
  {"any",Condition{Version:1,Any:[]Condition{{Field:"urgent",Op:"eq",Value:false},{Field:"rooms",Op:"eq",Value:float64(2)}}},true},
  {"not",Condition{Version:1,Not:&Condition{Version:1,Field:"urgent",Op:"eq",Value:false}},true},
  {"missing is false",Condition{Version:1,Field:"missing",Op:"ne",Value:true},false},
 }
 for _,tc:=range cases {t.Run(tc.name,func(t *testing.T){if got:=conditionMatches(tc.condition,answers);got!=tc.want{t.Fatalf("got %v want %v",got,tc.want)}})}
}

func TestConditionEvaluationUsesSharedParityFixtures(t *testing.T) {
 raw,err:=os.ReadFile("testdata/condition-cases.json");if err!=nil{t.Fatal(err)}
 var fixture struct{Cases []struct{Name string `json:"name"`;Condition Condition `json:"condition"`;Answers map[string]any `json:"answers"`;Expected bool `json:"expected"`} `json:"cases"`}
 if err=json.Unmarshal(raw,&fixture);err!=nil{t.Fatal(err)}
 for _,item:=range fixture.Cases {t.Run(item.Name,func(t *testing.T){if got:=conditionMatches(item.Condition,item.Answers);got!=item.Expected{t.Fatalf("got %v want %v",got,item.Expected)}})}
}
func TestDefinitionFromJSONRejectsUnknownConditionKeywords(t *testing.T) {
 raw:=[]byte(`{"service_code":"ac-repair","version":1,"locale":"en","schema":{"type":"object","properties":{"urgent":{"type":"boolean"},"notes":{"type":"string","visibleWhen":{"version":1,"field":"urgent","op":"eq","value":true,"expression":"true"}}}}}`)
 if _,err:=DefinitionFromJSON(raw);!errors.Is(err,ErrInvalidDefinition){t.Fatalf("unknown condition keyword accepted: %v",err)}
}

func TestConditionLimitsAcceptExactSupportedBoundaries(t *testing.T) {
 d:=conditionalDefinition()
 leaves:=make([]Condition,8)
 for i:=range leaves {leaves[i]=Condition{Field:"urgent",Op:"eq",Value:true}}
 d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&Condition{Version:1,All:leaves}}
 if err:=ValidateDefinition(d);err!=nil {t.Fatalf("maximum group size should be accepted: %v",err)}
 nested:=Condition{Field:"urgent",Op:"eq",Value:true}
 for i:=0;i<3;i++ {child:=nested;nested=Condition{Not:&child}}
 d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&Condition{Version:1,Not:&nested}}
 if err:=ValidateDefinition(d);err!=nil {t.Fatalf("maximum condition depth should be accepted: %v",err)}
 values:=make([]any,16);for i:=range values{values[i]=i%2==0}
 d.Schema.Properties["notes"]=Schema{Type:"string",VisibleWhen:&Condition{Version:1,Field:"urgent",Op:"in",Value:values}}
 if err:=ValidateDefinition(d);err!=nil {t.Fatalf("maximum membership values should be accepted: %v",err)}
}
