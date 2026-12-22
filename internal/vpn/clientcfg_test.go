package vpn

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSingBoxClientJSON_RUDirect(t *testing.T) {
	e := ClientEndpoints{
		Name: "t", UUID: "00000000-0000-0000-0000-000000000001",
		CoreHost: "1.2.3.4", CorePort: 443, CoreSNI: "api.vk.me",
		CorePBK: "testpbk", CoreSID: "abcd",
		SecondaryHost: "5.6.7.8", SecondaryPort: 443, SecondarySNI: "api.vk.me",
		SecondaryPBK: "secpbk", SecondarySID: "ef01",
	}
	// Client-side RU direct is profile via-s-local-ru, not the default via-s-full.
	b, err := SingBoxClientJSONProfile(e, ClientProfileViaSLocalRU)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, need := range []string{"gosuslugi.ru", "geoip-ru", "77.88.8.8", `"outbound": "direct"`} {
		if !strings.Contains(s, need) {
			t.Fatalf("missing %q in config", need)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	// 1.13: no legacy inbound "sniff": true / block outbound
	if strings.Contains(s, `"independent_cache"`) {
		t.Fatal("deprecated independent_cache still present")
	}
	if strings.Contains(s, `"sniff": true`) || strings.Contains(s, `"sniff":true`) {
		t.Fatal("legacy inbound sniff field still present")
	}
	if strings.Contains(s, `"type": "block"`) || strings.Contains(s, `"type":"block"`) {
		t.Fatal("legacy block outbound still present")
	}
	if !strings.Contains(s, `"action": "reject"`) {
		t.Fatal("expected reject action for blocked traffic")
	}
	if !strings.Contains(s, `"action": "sniff"`) {
		t.Fatal("expected route sniff action")
	}
	if strings.Contains(s, `"download_detour"`) {
		t.Fatal("deprecated download_detour still present")
	}
	if !strings.Contains(s, `"http_client"`) {
		t.Fatal("expected rule-set http_client (1.14+)")
	}
	if !strings.Contains(s, `"http_clients"`) {
		t.Fatal("expected top-level http_clients")
	}
	inbounds, _ := m["inbounds"].([]any)
	if len(inbounds) == 0 {
		t.Fatal("no inbounds")
	}
	in0, _ := inbounds[0].(map[string]any)
	if _, ok := in0["sniff"]; ok {
		t.Fatal("inbound still has sniff key")
	}
	exp, _ := m["experimental"].(map[string]any)
	if exp == nil {
		t.Fatal("expected experimental.clash_api for selector control")
	}
	ca, _ := exp["clash_api"].(map[string]any)
	if ca == nil || ca["external_controller"] == nil {
		t.Fatal("missing clash_api.external_controller")
	}
	cf, _ := exp["cache_file"].(map[string]any)
	if cf == nil || cf["enabled"] != true {
		t.Fatal("expected experimental.cache_file.enabled for remote rule-sets")
	}
}


func TestShadowrocketRoutingHasGEOIP(t *testing.T) {
	rules := ShadowrocketRuDirectRules()
	joined := strings.Join(rules, "\n")
	if !strings.Contains(joined, "GEOIP,RU,DIRECT") {
		t.Fatal(joined)
	}
	if !strings.Contains(joined, "DOMAIN-KEYWORD,gosuslugi,DIRECT") {
		t.Fatal("keyword")
	}
}


func TestSingBoxClientJSON_Selector(t *testing.T) {
	e := ClientEndpoints{
		Name: "t", UUID: "00000000-0000-0000-0000-000000000001",
		CoreHost: "1.2.3.4", CorePort: 443, CoreSNI: "api.vk.me",
		CorePBK: "testpbk", CoreSID: "abcd",
		SecondaryHost: "5.6.7.8", SecondaryPort: 443, SecondarySNI: "api.vk.me",
		SecondaryPBK: "secpbk", SecondarySID: "ef01",
	}
	b, err := SingBoxClientJSON(e)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, need := range []string{
		`"type": "selector"`, `"tag": "proxy"`,
		`"default": "secondary"`, `"final": "proxy"`,
	} {
		if !strings.Contains(s, need) {
			t.Fatalf("missing %q", need)
		}
	}
	if strings.Contains(s, `"tag": "auto"`) || strings.Contains(s, `"type": "urltest"`) {
		t.Fatal("urltest auto must not be injected; default is stable secondary RU-split")
	}
	if strings.Contains(s, "core-via-secondary") {
		t.Fatal("via-s-full must not include core-via-secondary")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	route, _ := m["route"].(map[string]any)
	if route["final"] != "proxy" {
		t.Fatalf("final=%v", route["final"])
	}
	// AB off by default in empty state dir — must not inject ab-* tags
	if strings.Contains(s, `"tag": "ab-`) || strings.Contains(s, `"tag":"ab-`) {
		t.Fatal("unexpected ab-* outbound without uplink-ab enabled")
	}
}


func TestSingBoxClientJSON_DefaultViaSFull(t *testing.T) {
	e := ClientEndpoints{
		Name: "t", UUID: "00000000-0000-0000-0000-000000000001",
		SecondaryHost: "5.6.7.8", SecondaryPort: 443, SecondarySNI: "api.vk.me",
		SecondaryPBK: "secpbk", SecondarySID: "ef01",
	}
	b, err := SingBoxClientJSON(e)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "geoip-ru") {
		t.Fatal("default via-s-full must not put RU direct on the client")
	}
	if !strings.Contains(s, `"default": "secondary"`) && !strings.Contains(s, `"default":"secondary"`) {
		t.Fatal("expected secondary as selector default")
	}
}
