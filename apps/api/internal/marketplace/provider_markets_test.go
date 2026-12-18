package marketplace

import "testing"

func TestNormalizeProviderMarketCode(t *testing.T) {
    got,err := normalizeProviderMarketCode(" om ")
    if err != nil || got != "OM" {
        t.Fatalf("normalizeProviderMarketCode() = %q, %v; want OM, nil",got,err)
    }
    for _,input := range []string{"","A","A1","OM/AE","TOOLONGGG"} {
        if _,err = normalizeProviderMarketCode(input); err == nil {
            t.Errorf("normalizeProviderMarketCode(%q) unexpectedly succeeded",input)
        }
    }
}

func TestParseProviderMarketVersion(t *testing.T) {
    if version,err := parseProviderMarketVersion(""); err != nil || version != 0 {
        t.Fatalf("empty If-Match = %d, %v; want 0, nil",version,err)
    }
    if version,err := parseProviderMarketVersion("\"12\""); err != nil || version != 12 {
        t.Fatalf("quoted version = %d, %v; want 12, nil",version,err)
    }
    for _,input := range []string{"*","W/\"1\"","1","\"0\"","\"1\",\"2\""} {
        if _,err := parseProviderMarketVersion(input); err == nil {
            t.Errorf("parseProviderMarketVersion(%q) unexpectedly succeeded",input)
        }
    }
}
