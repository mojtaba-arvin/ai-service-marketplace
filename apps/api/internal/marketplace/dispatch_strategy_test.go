package marketplace

import "testing"

func TestValidateDispatchStrategyConfig(t *testing.T) {
	valid := DispatchStrategyConfigInput{
		MarketCode: "OM", CategoryID: "category",
		StrategyType: DispatchStrategyBroadcast, FanoutLimit: 3,
		OfferTTLSeconds: 300, CustomerChoiceTTLSeconds: 600,
	}
	if err := validateDispatchStrategyConfig(valid); err != nil {
		t.Fatalf("valid strategy config rejected: %v", err)
	}
	cases := []struct {
		name string
		mutate func(*DispatchStrategyConfigInput)
	}{
		{"unknown strategy",func(in *DispatchStrategyConfigInput){in.StrategyType="random"}},
		{"fanout below minimum",func(in *DispatchStrategyConfigInput){in.FanoutLimit=0}},
		{"fanout above maximum",func(in *DispatchStrategyConfigInput){in.FanoutLimit=11}},
		{"offer ttl below minimum",func(in *DispatchStrategyConfigInput){in.OfferTTLSeconds=59}},
		{"offer ttl above maximum",func(in *DispatchStrategyConfigInput){in.OfferTTLSeconds=1801}},
		{"choice ttl below minimum",func(in *DispatchStrategyConfigInput){in.CustomerChoiceTTLSeconds=59}},
		{"empty category",func(in *DispatchStrategyConfigInput){in.CategoryID="  "}},
		{"invalid market",func(in *DispatchStrategyConfigInput){in.MarketCode="O"}},
	}
	for _,tc:=range cases {
		t.Run(tc.name,func(t *testing.T){
			input:=valid
			tc.mutate(&input)
			if err:=validateDispatchStrategyConfig(input); err==nil {
				t.Fatal("invalid strategy configuration was accepted")
			}
		})
	}
}
