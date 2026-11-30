// Package serviceforms validates versioned, admin-defined service questionnaires.
package serviceforms

import (
 "bytes"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "math"
 "regexp"
 "strconv"
 "strings"
 "unicode/utf8"
)

var (
 ErrInvalidDefinition=errors.New("invalid service form definition")
 ErrInvalidAnswers=errors.New("service form answers do not match schema")
 serviceCodePattern=regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,79}$`)
 localePattern=regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)
)
type Definition struct {
 ServiceCode string `json:"service_code"`
 Version int `json:"version"`
 Locale string `json:"locale"`
 Schema Schema `json:"schema"`
}
// Condition is a versioned, bounded predicate tree. Only version 1 is supported.
type Condition struct {
 Version int `json:"version,omitempty"`
 Field string `json:"field,omitempty"`
 Op string `json:"op,omitempty"`
 Value any `json:"value,omitempty"`
 All []Condition `json:"all,omitempty"`
 Any []Condition `json:"any,omitempty"`
 Not *Condition `json:"not,omitempty"`
}
type Schema struct {
 Type string `json:"type"`
 VisibleWhen *Condition `json:"visibleWhen,omitempty"`
 RequiredWhen *Condition `json:"requiredWhen,omitempty"`
 Title string `json:"title,omitempty"`
 Description string `json:"description,omitempty"`
 Required []string `json:"required,omitempty"`
 Properties map[string]Schema `json:"properties,omitempty"`
 AdditionalProperties *bool `json:"additionalProperties,omitempty"`
 Enum []any `json:"enum,omitempty"`
 MinLength *int `json:"minLength,omitempty"`
 MaxLength *int `json:"maxLength,omitempty"`
 Minimum *float64 `json:"minimum,omitempty"`
 Maximum *float64 `json:"maximum,omitempty"`
 Items *Schema `json:"items,omitempty"`
 MinItems *int `json:"minItems,omitempty"`
 MaxItems *int `json:"maxItems,omitempty"`
}
type FieldError struct{Path string;Code string}
func(e FieldError)Error()string{return fmt.Sprintf("%s: %s",e.Path,e.Code)}
func DefinitionFromJSON(raw []byte)(Definition,error){
 if len(raw)==0||len(raw)>32*1024{return Definition{},ErrInvalidDefinition}
 dec:=json.NewDecoder(bytes.NewReader(raw));dec.DisallowUnknownFields()
 var d Definition
 if err:=dec.Decode(&d);err!=nil{return Definition{},fmt.Errorf("%w: %v",ErrInvalidDefinition,err)}
 if err:=dec.Decode(new(any));!errors.Is(err,io.EOF){return Definition{},fmt.Errorf("%w: trailing content",ErrInvalidDefinition)}
 if err:=ValidateDefinition(d);err!=nil{return Definition{},err};return d,nil
}
func ValidateDefinition(d Definition)error{
 if !serviceCodePattern.MatchString(d.ServiceCode)||d.Version<1||!localePattern.MatchString(d.Locale){return ErrInvalidDefinition}
 fields:=0
 if err:=validateSchema(d.Schema,"$",0,&fields);err!=nil{return err}
 if d.Schema.Type!="object" { return FieldError{"$","root schema must be an object"} }
 if err:=validateConditions(d.Schema,d.Schema,"$",false);err!=nil{return err}
 return nil
}
func validateSchema(s Schema,path string,depth int,fields *int)error{
 if depth>8{return FieldError{path,"schema nesting exceeds 8"}}
 switch s.Type{case "object","string","integer","number","boolean","array":default:return FieldError{path,"unsupported or missing type"}}
 if len(s.Title)>120||len(s.Description)>500{return FieldError{path,"title or description exceeds limit"}}
 if s.Type!="object"&&(len(s.Properties)>0||len(s.Required)>0||s.AdditionalProperties!=nil){return FieldError{path,"object keywords require object type"}}
 if s.VisibleWhen!=nil||s.RequiredWhen!=nil { if path=="$"||strings.Contains(path,"[]"){return FieldError{path,"conditions are supported only on object properties"}} }
 if s.Type!="array"&&(s.Items!=nil||s.MinItems!=nil||s.MaxItems!=nil){return FieldError{path,"array keywords require array type"}}
 if s.Type!="string"&&(s.MinLength!=nil||s.MaxLength!=nil){return FieldError{path,"string keywords require string type"}}
 if s.Type!="integer"&&s.Type!="number"&&(s.Minimum!=nil||s.Maximum!=nil){return FieldError{path,"numeric keywords require numeric type"}}
 if s.MinLength!=nil&&(*s.MinLength<0||*s.MinLength>4000){return FieldError{path,"invalid minLength"}}
 if s.MaxLength!=nil&&(*s.MaxLength<0||*s.MaxLength>4000){return FieldError{path,"invalid maxLength"}}
 if s.MinLength!=nil&&s.MaxLength!=nil&&*s.MinLength>*s.MaxLength{return FieldError{path,"minLength exceeds maxLength"}}
 if s.Minimum!=nil&&(math.IsNaN(*s.Minimum)||math.IsInf(*s.Minimum,0)){return FieldError{path,"invalid minimum"}}
 if s.Maximum!=nil&&(math.IsNaN(*s.Maximum)||math.IsInf(*s.Maximum,0)){return FieldError{path,"invalid maximum"}}
 if s.Minimum!=nil&&s.Maximum!=nil&&*s.Minimum>*s.Maximum{return FieldError{path,"minimum exceeds maximum"}}
 if s.MinItems!=nil&&(*s.MinItems<0||*s.MinItems>100){return FieldError{path,"invalid minItems"}}
 if s.MaxItems!=nil&&(*s.MaxItems<0||*s.MaxItems>100){return FieldError{path,"invalid maxItems"}}
 if s.MinItems!=nil&&s.MaxItems!=nil&&*s.MinItems>*s.MaxItems{return FieldError{path,"minItems exceeds maxItems"}}
 if len(s.Enum)>0&&len(s.Enum)>32{return FieldError{path,"enum exceeds 32 values"}}
 if s.Type=="object"{
  if len(s.Properties)==0||len(s.Properties)>64{return FieldError{path,"object must define 1 to 64 properties"}}
  if s.AdditionalProperties!=nil&&*s.AdditionalProperties{return FieldError{path,"additionalProperties=true is not supported; forms are closed by default"}}
  seen:=map[string]struct{}{}
  for _,name:=range s.Required{if _,ok:=s.Properties[name];!ok{return FieldError{path,"required field is not defined"}};if _,ok:=seen[name];ok{return FieldError{path,"duplicate required field"}};seen[name]=struct{}{}}
  for name,child:=range s.Properties{if name==""||len(name)>64||strings.TrimSpace(name)!=name{return FieldError{path,"invalid property name"}};*fields++;if *fields>128{return FieldError{path,"form exceeds 128 fields"}};if err:=validateSchema(child,path+"."+name,depth+1,fields);err!=nil{return err}}
 }
 if s.Type=="array"{if s.Items==nil{return FieldError{path,"array items schema is required"}};if err:=validateSchema(*s.Items,path+"[]",depth+1,fields);err!=nil{return err}}
 return nil
}
func validateConditions(s,root Schema,path string,inArray bool)error{
 if inArray&&(s.VisibleWhen!=nil||s.RequiredWhen!=nil){return FieldError{path,"conditions are not supported on array items"}}
 for _,entry:=range []struct{name string;c *Condition}{{"visibleWhen",s.VisibleWhen},{"requiredWhen",s.RequiredWhen}}{
  if entry.c!=nil { nodes:=0; if err:=validateCondition(*entry.c,root,path+"."+entry.name,0,true,&nodes);err!=nil{return err} }
 }
 for name,child:=range s.Properties { if err:=validateConditions(child,root,path+"."+name,inArray);err!=nil{return err} }
 if s.Items!=nil { return validateConditions(*s.Items,root,path+"[]",true) }
 return nil
}
func validateCondition(c Condition,root Schema,path string,depth int,isRoot bool,nodes *int)error{
 *nodes++;if *nodes>32{return FieldError{path,"condition exceeds 32 nodes"}}
 if depth>4{return FieldError{path,"condition nesting exceeds 4"}}
 if isRoot { if c.Version!=1{return FieldError{path,"unsupported condition version"}} } else if c.Version!=0 { return FieldError{path,"nested condition must not declare a version"} }
 forms:=0; if c.Field!=""||c.Op!=""||c.Value!=nil { forms++ }; if c.All!=nil {forms++}; if c.Any!=nil {forms++}; if c.Not!=nil {forms++}
 if forms!=1{return FieldError{path,"condition must contain exactly one predicate or group"}}
 if c.Field!=""||c.Op!=""||c.Value!=nil {
  source,ok:=root.Properties[c.Field];if !ok{return FieldError{path,"condition field must reference a top-level property"}}
  if source.VisibleWhen!=nil||source.RequiredWhen!=nil{return FieldError{path,"condition references must be unconditional fields"}}
  if source.Type!="string"&&source.Type!="integer"&&source.Type!="number"&&source.Type!="boolean"{return FieldError{path,"condition field must be scalar"}}
  if c.Op!="eq"&&c.Op!="ne"&&c.Op!="in"&&c.Op!="not_in"{return FieldError{path,"unsupported condition operator"}}
  values:=[]any{c.Value};if c.Op=="in"||c.Op=="not_in"{list,ok:=c.Value.([]any);if !ok||len(list)==0||len(list)>16{return FieldError{path,"in/not_in requires 1 to 16 scalar values"}};values=list}
  for _,v:=range values { if !conditionScalarMatches(source.Type,v){return FieldError{path,"condition value type does not match referenced field"}};if len(source.Enum)>0&&!enumContains(source.Enum,v){return FieldError{path,"condition value is outside referenced enum"}} }
  return nil
 }
 if c.All!=nil {if len(c.All)==0||len(c.All)>8{return FieldError{path,"all requires 1 to 8 conditions"}};for i,child:=range c.All{if err:=validateCondition(child,root,fmt.Sprintf("%s.all[%d]",path,i),depth+1,false,nodes);err!=nil{return err}};return nil}
 if c.Any!=nil {if len(c.Any)==0||len(c.Any)>8{return FieldError{path,"any requires 1 to 8 conditions"}};for i,child:=range c.Any{if err:=validateCondition(child,root,fmt.Sprintf("%s.any[%d]",path,i),depth+1,false,nodes);err!=nil{return err}};return nil}
 return validateCondition(*c.Not,root,path+".not",depth+1,false,nodes)
}
func conditionScalarMatches(kind string,v any)bool{switch kind{case "string":_,ok:=v.(string);return ok;case "boolean":_,ok:=v.(bool);return ok;case "integer","number":switch n:=v.(type){case float64:return !math.IsNaN(n)&&!math.IsInf(n,0)&&(kind!="integer"||math.Trunc(n)==n);case json.Number:f,e:=n.Float64();return e==nil&&!math.IsInf(f,0)&&(kind!="integer"||math.Trunc(f)==f)} };return false}
func enumContains(values []any,target any)bool{a,_:=json.Marshal(target);for _,v:=range values{b,_:=json.Marshal(v);if bytes.Equal(a,b){return true}};return false}
func conditionMatches(c Condition,answers map[string]any)bool{if !conditionShapeValid(c,true,0,new(int)){return false};return evaluateCondition(c,answers,true)}
func conditionShapeValid(c Condition,root bool,depth int,nodes *int)bool{
 *nodes++;if *nodes>32||depth>4{return false};if root {if c.Version!=1{return false}} else if c.Version!=0{return false}
 forms:=0;if c.Field!=""||c.Op!=""||c.Value!=nil{forms++};if c.All!=nil{forms++};if c.Any!=nil{forms++};if c.Not!=nil{forms++};if forms!=1{return false}
 if c.Field!=""||c.Op!=""||c.Value!=nil {if c.Field==""||c.Op!="eq"&&c.Op!="ne"&&c.Op!="in"&&c.Op!="not_in"{return false};if c.Op=="in"||c.Op=="not_in"{list,ok:=c.Value.([]any);if !ok||len(list)==0||len(list)>16{return false};for _,v:=range list{if !isConditionScalar(v){return false}};return true};return isConditionScalar(c.Value)}
 if c.All!=nil{if len(c.All)==0||len(c.All)>8{return false};for _,child:=range c.All{if !conditionShapeValid(child,false,depth+1,nodes){return false}};return true}
 if c.Any!=nil{if len(c.Any)==0||len(c.Any)>8{return false};for _,child:=range c.Any{if !conditionShapeValid(child,false,depth+1,nodes){return false}};return true}
 return conditionShapeValid(*c.Not,false,depth+1,nodes)
}
func isConditionScalar(v any)bool{switch x:=v.(type){case string,bool:return true;case float64:return !math.IsNaN(x)&&!math.IsInf(x,0);case json.Number:n,e:=x.Float64();return e==nil&&!math.IsNaN(n)&&!math.IsInf(n,0)};return false}
func evaluateCondition(c Condition,answers map[string]any,root bool)bool{
 if root {if c.Version!=1{return false}} else if c.Version!=0{return false}
 if c.Field!="" { actual,ok:=answers[c.Field];if !ok{return false};matches:=func(expected any)bool{a,_:=json.Marshal(actual);b,_:=json.Marshal(expected);if string(a)==string(b){return true};an,aok:=actual.(json.Number);bn,bok:=expected.(float64);if aok&&bok{af,e1:=an.Float64();return e1==nil&&af==bn};return false };if c.Op=="eq"{return matches(c.Value)};if c.Op=="ne"{return !matches(c.Value)};list,_:=c.Value.([]any);found:=false;for _,v:=range list{if matches(v){found=true;break}};if c.Op=="in"{return found};return !found }
 if c.All!=nil{for _,child:=range c.All{if !evaluateCondition(child,answers,false){return false}};return true};if c.Any!=nil{for _,child:=range c.Any{if !evaluateCondition(child,answers,false){continue};return true};return false};if c.Not!=nil{return !evaluateCondition(*c.Not,answers,false)};return false
}
func ValidateAnswers(d Definition,raw []byte)error{
 if err:=ValidateDefinition(d);err!=nil{return err}
 if len(raw)==0||len(raw)>16*1024{return ErrInvalidAnswers}
 dec:=json.NewDecoder(bytes.NewReader(raw));dec.UseNumber()
 var value any
 if err:=dec.Decode(&value);err!=nil{return fmt.Errorf("%w: invalid JSON",ErrInvalidAnswers)}
 if err:=dec.Decode(new(any));!errors.Is(err,io.EOF){return fmt.Errorf("%w: trailing JSON",ErrInvalidAnswers)}
 root,ok:=value.(map[string]any);if !ok{return FieldError{"$","expected object"}};if err:=validateValue(d.Schema,value,"$",0,root);err!=nil{return err};return nil
}
func validateValue(s Schema,v any,path string,depth int,root map[string]any)error{
 if depth>8{return FieldError{path,"value nesting exceeds 8"}}
 if len(s.Enum)>0{matched:=false;for _,candidate:=range s.Enum{a,_:=json.Marshal(candidate);b,_:=json.Marshal(v);if bytes.Equal(a,b){matched=true;break}};if !matched{return FieldError{path,"value is not in enum"}}}
 switch s.Type{
 case "object":
  obj,ok:=v.(map[string]any);if !ok{return FieldError{path,"expected object"}}
  for name:=range obj { if _,exists:=s.Properties[name];!exists{return FieldError{path+"."+name,"unknown field"}} }
  for name,child:=range s.Properties {
   value,exists:=obj[name]
   visible:=child.VisibleWhen==nil||conditionMatches(*child.VisibleWhen,root)
   if !visible { if exists{return FieldError{path+"."+name,"hidden field must not be submitted"}};continue }
   required:=false;for _,requiredName:=range s.Required{if requiredName==name{required=true;break}}
   if child.RequiredWhen!=nil&&conditionMatches(*child.RequiredWhen,root){required=true}
   if required&&!exists{return FieldError{path+"."+name,"required field is missing"}}
   if exists{if err:=validateValue(child,value,path+"."+name,depth+1,root);err!=nil{return err}}
  }
 case "string":
  value,ok:=v.(string);if !ok{return FieldError{path,"expected string"}}
  length:=utf8.RuneCountInString(value);if s.MinLength!=nil&&length<*s.MinLength{return FieldError{path,"string is shorter than minLength"}};if s.MaxLength!=nil&&length>*s.MaxLength{return FieldError{path,"string exceeds maxLength"}}
 case "integer","number":
  n,ok:=v.(json.Number);if !ok{return FieldError{path,"expected number"}}
  var value float64;var err error
  if s.Type=="integer"{_,err=strconv.ParseInt(string(n),10,64);value,_=n.Float64()}else{value,err=n.Float64()}
  if err!=nil||math.IsNaN(value)||math.IsInf(value,0){return FieldError{path,"invalid numeric value"}}
  if s.Minimum!=nil&&value<*s.Minimum{return FieldError{path,"number is below minimum"}};if s.Maximum!=nil&&value>*s.Maximum{return FieldError{path,"number exceeds maximum"}}
 case "boolean":if _,ok:=v.(bool);!ok{return FieldError{path,"expected boolean"}}
 case "array":
  values,ok:=v.([]any);if !ok{return FieldError{path,"expected array"}}
  if s.MinItems!=nil&&len(values)<*s.MinItems{return FieldError{path,"array has fewer than minItems"}};if s.MaxItems!=nil&&len(values)>*s.MaxItems{return FieldError{path,"array exceeds maxItems"}}
  for i,item:=range values{if err:=validateValue(*s.Items,item,fmt.Sprintf("%s[%d]",path,i),depth+1,root);err!=nil{return err}}
 }
 return nil
}
