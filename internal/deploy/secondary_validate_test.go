package deploy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PavelNeyman/netductor/internal/svcpaths"
)

func TestDeploySecondaryRequiresIPv4Host(t *testing.T) {
	err := DeploySecondary(SecondaryOpts{
		PrimaryHost:   "1.2.3.4",
		PrimaryKey:    "/nonexistent",
		SecondaryHost: "router.local",
		SecondaryPass: "x",
	})
	if err == nil || err.Error() == "" {
		t.Fatal("expected error for hostname")
	}
	if want := "public IP"; !contains(err.Error(), want) && !contains(err.Error(), "must be a public") {
		// soft check — message should mention IP requirement
		t.Log(err)
	}

	err = DeploySecondary(SecondaryOpts{
		PrimaryHost:   "1.2.3.4",
		PrimaryKey:    "/nonexistent",
		SecondaryHost: "2001:db8::1",
		SecondaryPass: "x",
	})
	if err == nil {
		t.Fatal("expected error for IPv6")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		(len(s) > 0 && (func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		})()))
}

func TestSecondaryPackNameIsScopedToHost(t *testing.T) {
	first := secondaryPackName("195.140.147.20")
	second := secondaryPackName("92.255.77.253")
	if first != "secondary-195-140-147-20" {
		t.Fatalf("unexpected first pack name %q", first)
	}
	if second != "secondary-92-255-77-253" {
		t.Fatalf("unexpected second pack name %q", second)
	}
	if first == second {
		t.Fatal("different Secondary hosts must not share a pending pack name")
	}
}

func peerRegistryJSON(t *testing.T, peers ...svcpaths.ServicePeer) string {
	t.Helper()
	b, err := json.Marshal(svcpaths.PeersIndex{Version: 1, Peers: peers})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSecondaryPeerPreflight(t *testing.T) {
	slots := svcpaths.SlotTable()
	peerID, host := "peer-195-140-147-20", "195.140.147.20"
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t), peerID, host); err != nil {
		t.Fatalf("empty registry should have capacity: %v", err)
	}
	existing := svcpaths.ServicePeer{ID: peerID, PublicIP: host, State: "prepared", Slot: slots[1]}
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, existing), peerID, host); err != nil {
		t.Fatalf("matching existing peer should be idempotent: %v", err)
	}
	existing.PublicIP = "195.140.147.21"
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, existing), peerID, host); err == nil {
		t.Fatal("peer ID bound to another IP must fail")
	}
	existing.ID, existing.PublicIP = "other-peer", host
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, existing), peerID, host); err == nil {
		t.Fatal("public IP bound to another peer must fail")
	}
	existing.ID, existing.PublicIP, existing.Slot = peerID, host, svcpaths.PeerSlot{Index: 1}
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, existing), peerID, host); err == nil {
		t.Fatal("matching peer with inconsistent slot tuple must fail")
	}
	existing.State, existing.Slot = "removed", slots[1]
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, existing), peerID, host); err == nil {
		t.Fatal("removed peer ID must fail before provision")
	}
	full := make([]svcpaths.ServicePeer, 0, len(slots))
	for i, slot := range slots {
		full = append(full, svcpaths.ServicePeer{ID: "occupied-" + string(rune('a'+i)), PublicIP: "198.51.100." + string(rune('1'+i)), State: "prepared", Slot: slot})
	}
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, full...), peerID, host); err == nil {
		t.Fatal("full registry must fail before provision")
	}
	dup := []svcpaths.ServicePeer{
		{ID: "duplicate", PublicIP: "198.51.100.10", State: "prepared", Slot: slots[0]},
		{ID: "duplicate", PublicIP: "198.51.100.11", State: "prepared", Slot: slots[1]},
	}
	if err := validateSecondaryPeerPreflight(peerRegistryJSON(t, dup...), peerID, host); err == nil {
		t.Fatal("duplicate active peer IDs must fail closed")
	}
}

func TestSecondaryPeerPreflightMigrationBaseline(t *testing.T) {
	slots := svcpaths.SlotTable()
	active := svcpaths.ServicePeer{ID: "peer-old", PublicIP: "203.0.113.10", State: "active", Slot: slots[0]}
	b, err := json.Marshal(svcpaths.PeersIndex{Version: 1, ActiveID: "peer-old", Peers: []svcpaths.ServicePeer{active}})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b)
	if err := validateSecondaryPeerPreflight(raw, "peer-new", "203.0.113.20"); err != nil {
		t.Fatalf("new peer should be allowed: %v", err)
	}
	if err := validateSecondaryPeerPreflight(raw, "peer-new", "203.0.113.10"); err == nil {
		t.Fatal("must refuse deploying new peer id onto ACTIVE public IP")
	}
	if err := validateSecondaryPeerPreflight(raw, "peer-old", "203.0.113.20"); err == nil {
		t.Fatal("must refuse rebinding ACTIVE peer id to a new VPS IP")
	}
	if err := validateSecondaryPeerPreflight(raw, "peer-old", "203.0.113.10"); err != nil {
		t.Fatalf("resume active same IP should be allowed: %v", err)
	}
}

func TestValidateDeployPeerID(t *testing.T) {
	valid := []string{"peer-195-140-147-20", "A", "a_1-B", "9peer"}
	for _, id := range valid {
		if err := validateDeployPeerID(id); err != nil {
			t.Errorf("validateDeployPeerID(%q): %v", id, err)
		}
	}
	invalid := []string{"", "-peer", "_peer", "peer;id", "peer$(id)", "peer`id`", "peer id", "peer\\nid", "peer'quoted", "peer\"quoted", strings.Repeat("a", 65)}
	for _, id := range invalid {
		if err := validateDeployPeerID(id); err == nil {
			t.Errorf("validateDeployPeerID(%q) unexpectedly succeeded", id)
		}
	}
}
