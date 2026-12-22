package vpn

import (
	"testing"
)

func TestPrimaryRUExitRouteRules(t *testing.T) {
	rules := primaryRUExitRouteRules(false)
	if len(rules) != 2 {
		t.Fatalf("want 2 rules (suffix + keyword), got %d", len(rules))
	}
	suffix, ok := rules[0].(map[string]any)
	if !ok {
		t.Fatalf("rule[0] type %T", rules[0])
	}
	if suffix["outbound"] != "ru-exit" {
		t.Fatalf("suffix outbound=%v want ru-exit", suffix["outbound"])
	}
	if suffix["action"] != "route" {
		t.Fatalf("suffix action=%v want route", suffix["action"])
	}
	ds, ok := suffix["domain_suffix"].([]string)
	if !ok || len(ds) == 0 {
		t.Fatalf("domain_suffix missing or empty: %#v", suffix["domain_suffix"])
	}
	foundRU := false
	for _, s := range ds {
		if s == "ru" {
			foundRU = true
			break
		}
	}
	if !foundRU {
		t.Fatalf("domain_suffix should include tld ru, got %v", ds)
	}

	kw, ok := rules[1].(map[string]any)
	if !ok {
		t.Fatalf("rule[1] type %T", rules[1])
	}
	if kw["outbound"] != "ru-exit" {
		t.Fatalf("keyword outbound=%v want ru-exit", kw["outbound"])
	}
	kws, ok := kw["domain_keyword"].([]string)
	if !ok || len(kws) == 0 {
		t.Fatalf("domain_keyword missing or empty: %#v", kw["domain_keyword"])
	}
}

func TestPrimaryRUExitRouteRulesWithGeo(t *testing.T) {
	rules := primaryRUExitRouteRules(true)
	if len(rules) != 3 {
		t.Fatalf("want 3 rules with geo, got %d", len(rules))
	}
	geo, ok := rules[2].(map[string]any)
	if !ok || geo["outbound"] != "ru-exit" {
		t.Fatalf("geo rule %#v", rules[2])
	}
	rs, _ := geo["rule_set"].([]string)
	if len(rs) != 1 || rs[0] != "geoip-ru" {
		t.Fatalf("rule_set=%v", rs)
	}
}

func TestBuildOutboundsAndRouteExitOffFinalDirect(t *testing.T) {
	// No exit target files in test env → exit off → final direct, no ru-exit outbound.
	outbounds, rules, finalOut, ruleSets := buildOutboundsAndRoute()
	if len(ruleSets) != 0 {
		t.Fatalf("ruleSets=%v want empty when exit off", ruleSets)
	}
	if finalOut != "direct" {
		t.Fatalf("finalOut=%q want direct", finalOut)
	}
	for _, o := range outbounds {
		m, _ := o.(map[string]any)
		if m != nil && m["tag"] == "ru-exit" {
			t.Fatal("ru-exit outbound must not exist when exit is off")
		}
	}
	for _, r := range rules {
		m, _ := r.(map[string]any)
		if m == nil {
			continue
		}
		if m["outbound"] == "ru-exit" {
			t.Fatal("ru-exit route rule must not exist when exit is off")
		}
	}
	_ = rules
}
