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
		t.Fatal("expected experimental.cache_file for remote rule-sets")
	}
	if exp["clash_api"] != nil {
		t.Fatal("single-egress local-ru must not attach clash_api")
	}
	cf, _ := exp["cache_file"].(map[string]any)
	if cf == nil || cf["enabled"] != true {
		t.Fatal("expected experimental.cache_file.enabled for remote rule-sets")
	}
	if !strings.Contains(s, `"detour": "direct"`) && !strings.Contains(s, `"detour":"direct"`) {
		// http_clients.rule-download must dial direct (not via final tunnel)
		hc, _ := m["http_clients"].([]any)
		ok := false
		for _, x := range hc {
			xm, _ := x.(map[string]any)
			if xm != nil && xm["tag"] == "rule-download" && xm["detour"] == "direct" {
				ok = true
			}
		}
		if !ok {
			t.Fatal("http_clients rule-download needs detour direct")
		}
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

func TestSingBoxClientJSON_NoSelectorDaily(t *testing.T) {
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
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("daily profiles must not expose selector groups")
	}
	if strings.Contains(s, `"tag": "auto"`) || strings.Contains(s, `"type": "urltest"`) {
		t.Fatal("urltest auto must not be injected")
	}
	if strings.Contains(s, "core-via-secondary") || strings.Contains(s, `"tag": "core"`) {
		t.Fatal("via-s-full must not include core outbounds")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	route, _ := m["route"].(map[string]any)
	if route["final"] != "secondary" {
		t.Fatalf("final=%v want secondary", route["final"])
	}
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
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("no selector on via-s-full")
	}
	if !strings.Contains(s, `"final": "secondary"`) && !strings.Contains(s, `"final":"secondary"`) {
		t.Fatal("expected route.final secondary")
	}
}
