package vpn

import (
	"encoding/json"
	"strings"
	"testing"
)

func sampleEndpoints() ClientEndpoints {
	return ClientEndpoints{
		Name: "t", UUID: "00000000-0000-0000-0000-000000000001",
		CoreHost: "1.2.3.4", CorePort: 443, CoreSNI: "api.vk.me",
		CorePBK: "testpbk", CoreSID: "abcd",
		SecondaryHost: "5.6.7.8", SecondaryPort: 443, SecondarySNI: "api.vk.me",
		SecondaryPBK: "secpbk", SecondarySID: "ef01",
	}
}

func TestNormalizeClientProfile(t *testing.T) {
	if NormalizeClientProfile("") != ClientProfileViaSFull {
		t.Fatal("empty → via-s-full")
	}
	if NormalizeClientProfile("2") != ClientProfileViaSLocalRU {
		t.Fatal("2")
	}
	if NormalizeClientProfile("via-p-full") != ClientProfileViaPSplitSrv {
		t.Fatal("via-p-full -> via-p-split-server")
	}
}

func TestClientProfileAllowed(t *testing.T) {
	if !ClientProfileAllowed(ClientProfileViaSFull, false) {
		t.Fatal("everyone gets via-s-full")
	}
	if ClientProfileAllowed(ClientProfileViaPFull, false) {
		t.Fatal("non-operator must not get via-p-full")
	}
	if !ClientProfileAllowed(ClientProfileViaPFull, true) {
		t.Fatal("operator gets via-p-full")
	}
}

func TestClientProfileAllowedForUser_ABOnly(t *testing.T) {
	// Without registry SubBoth, a random name is not full operator.
	name := "ab-lab-user-xyz"
	if ClientProfileAllowedForUser(name, ClientProfileViaPFull) {
		t.Fatal("non-operator must not get via-p-full")
	}
	if !ClientProfileAllowedForUser(name, ClientProfileViaSFull) {
		t.Fatal("everyone via-s-full")
	}
	// Uplink AB without allowlist → denied
	if ClientProfileAllowedForUser(name, ClientProfileUplinkAB) {
		t.Fatal("AB without allowlist must fail")
	}
}

func TestSingBoxClientJSONProfile_ViaSFull(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaSFull)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"tag": "secondary"`) {
		t.Fatal("want secondary outbound")
	}
	if strings.Contains(s, `"domain_suffix"`) && strings.Contains(s, `"outbound": "direct"`) {
		// RU direct rules should not be present for via-s-full
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		route, _ := m["route"].(map[string]any)
		rules, _ := route["rules"].([]any)
		for _, r := range rules {
			rm, _ := r.(map[string]any)
			if rm == nil {
				continue
			}
			if _, ok := rm["domain_suffix"]; ok && rm["outbound"] == "direct" {
				t.Fatal("via-s-full must not RU-direct on client")
			}
		}
	}
	if strings.Contains(s, `"tag": "core"`) {
		t.Fatal("via-s-full should not include core path")
	}
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("via-s-full must not use selector groups")
	}
	if !strings.Contains(s, `"final": "secondary"`) && !strings.Contains(s, `"final":"secondary"`) {
		t.Fatal("final secondary")
	}
}

func TestSingBoxClientJSONProfile_ViaPFull(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaPFull)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"tag": "core"`) {
		t.Fatal("want core")
	}
	if strings.Contains(s, `"tag": "secondary"`) {
		t.Fatal("via-p-full must not use secondary")
	}
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("via-p-full must not use selector groups")
	}
	if !strings.Contains(s, `"final": "core"`) && !strings.Contains(s, `"final":"core"`) {
		t.Fatal("final core")
	}
}

func TestSingBoxClientJSON_DefaultIsViaSFull(t *testing.T) {
	b, err := SingBoxClientJSON(sampleEndpoints())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("no selector")
	}
	if !strings.Contains(s, `"final": "secondary"`) && !strings.Contains(s, `"final":"secondary"`) {
		t.Fatal("final secondary")
	}
	if strings.Contains(s, "core-via-secondary") {
		t.Fatal("default via-s-full must not include core-via-secondary")
	}
	if strings.Contains(s, "geoip-ru") {
		t.Fatal("default via-s-full has no client RU direct")
	}
}

func TestSingBoxClientJSONProfile_LocalRUOnlySecondary(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaSLocalRU)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "core-via-secondary") || strings.Contains(s, `"tag": "core"`) {
		t.Fatal("via-s-local-ru must only use secondary + direct")
	}
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("no selector on local-ru")
	}
	if !strings.Contains(s, "geoip-ru") {
		t.Fatal("local-ru needs geoip-ru")
	}
}

func TestNormalizeClientProfile_UplinkAB(t *testing.T) {
	if NormalizeClientProfile("ab") != ClientProfileUplinkAB {
		t.Fatal("ab alias")
	}
	if NormalizeClientProfile("uplink-ab") != ClientProfileUplinkAB {
		t.Fatal("uplink-ab")
	}
}

func TestSingBoxClientJSONProfile_SplitClientRUViaCore(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaPSplitCli)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, `"type": "selector"`) {
		t.Fatal("4b must not use selector groups")
	}
	if strings.Contains(s, `"tag": "secondary"`) {
		t.Fatal("4b is core-only for RU path")
	}
	if !strings.Contains(s, `"outbound": "core"`) {
		t.Fatal("4b routes RU to core")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	route, _ := m["route"].(map[string]any)
	if route["final"] != "direct" {
		t.Fatalf("4b final want direct got %v", route["final"])
	}
}

func TestSingBoxClientJSONProfile_ViaSFullNoAB(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaSFull)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, `"tag": "ab-`) || strings.Contains(s, `"tag":"ab-`) {
		t.Fatal("daily profile must not embed AB outbounds")
	}
}

func TestParseAdsListLine(t *testing.T) {
	if d := parseAdsListLine("DOMAIN-SUFFIX,ads.example.com,REJECT"); d != "ads.example.com" {
		t.Fatalf("got %q", d)
	}
	if d := parseAdsListLine("# comment"); d != "" {
		t.Fatal("comment")
	}
	if d := parseAdsListLine("plain.example"); d != "plain.example" {
		t.Fatalf("plain %q", d)
	}
}

func TestIsFullClientProfileOperator_Pavel(t *testing.T) {
	if !IsFleetOperatorAccount("Pavel") {
		t.Fatal("Pavel is fleet operator account")
	}
	if !IsFullClientProfileOperator("Pavel") {
		t.Fatal("Pavel must get full multi-profile")
	}
	if !ClientProfileAllowedForUser("Pavel", ClientProfileViaPFull) {
		t.Fatal("Pavel via-p-full")
	}
	// uplink-ab requires AB enabled on control plane (no dead TG button when AB off).
	if ClientProfileAllowedForUser("Pavel", ClientProfileUplinkAB) && !LoadUplinkABConfig().Enabled {
		t.Fatal("uplink-ab must be denied when AB disabled")
	}
}

func TestClientAdsRejectNeverEmpty(t *testing.T) {
	rules := clientAdsRejectRouteRules()
	if len(rules) == 0 {
		t.Fatal("expected builtin or local ads reject rules")
	}
}

func TestSingBoxClientJSONProfile_MissingSecondary(t *testing.T) {
	e := sampleEndpoints()
	e.SecondaryHost, e.SecondaryPBK, e.SecondarySID = "", "", ""
	if _, err := SingBoxClientJSONProfile(e, ClientProfileViaSFull); err == nil {
		t.Fatal("expected error without secondary")
	}
}

func TestSingBoxClientJSONProfile_MissingCore(t *testing.T) {
	e := sampleEndpoints()
	e.CoreHost, e.CorePBK = "", ""
	if _, err := SingBoxClientJSONProfile(e, ClientProfileViaPFull); err == nil {
		t.Fatal("expected error without core")
	}
}

func TestClientProfilesCatalogSingleViaP(t *testing.T) {
	for _, m := range ClientProfiles() {
		if m.ID == ClientProfileViaPFull {
			t.Fatal("via-p-full must not appear in catalog")
		}
	}
	n := 0
	for _, m := range ClientProfiles() {
		if m.ID == ClientProfileViaPSplitSrv {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want 1 Via Primary, got %d", n)
	}
}

func TestSingBoxClientJSONProfile_ViaSFullNoHTTPClient(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaSFull)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "http_clients") || strings.Contains(s, "default_http_client") {
		t.Fatal("via-s-full must not declare rule-set HTTP client without remote sets")
	}
	if strings.Contains(s, "core-via-secondary") {
		t.Fatal("core-via-secondary removed")
	}
	if strings.Contains(s, "clash_api") {
		t.Fatal("via-s-full must not attach clash_api")
	}
	if strings.Contains(s, "77.88.8.8") {
		t.Fatal("via-s-full must not include ya DNS (only client RU-split profiles)")
	}
	if !strings.Contains(s, `"tag": "boot"`) {
		t.Fatal("want boot DNS for default_domain_resolver")
	}
	if strings.Contains(s, "8.8.8.8") {
		t.Fatal("google DNS removed as redundant")
	}
}

func TestSingBoxClientJSONProfile_LocalRUHasHTTPClient(t *testing.T) {
	b, err := SingBoxClientJSONProfile(sampleEndpoints(), ClientProfileViaSLocalRU)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "http_clients") {
		t.Fatal("via-s-local-ru needs http_clients for remote geoip")
	}
	if !strings.Contains(s, "77.88.8.8") {
		t.Fatal("local-ru needs ya DNS")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range m["http_clients"].([]any) {
		xm, _ := x.(map[string]any)
		if xm != nil && xm["tag"] == "rule-download" {
			found = true
			if xm["detour"] != nil {
				t.Fatal("rule-download must omit detour; got", xm["detour"])
			}
		}
	}
	if !found {
		t.Fatal("expected rule-download without detour")
	}
	// final=secondary → remote DNS may detour secondary; never detour empty direct
	if strings.Contains(s, `"detour": "direct"`) || strings.Contains(s, `"detour":"direct"`) {
		t.Fatal("must not set detour to empty direct outbound")
	}
}
