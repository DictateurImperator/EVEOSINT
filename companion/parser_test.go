package main

import (
	"fmt"
	"testing"
)

func TestCustomSupportLabelsKeepPilotSeparateFromTagsAndShipName(t *testing.T) {
	for _, action := range []struct{ text, kind string }{
		{"shield boosted", "shield"}, {"armor repaired", "armor"},
		{"hull repaired", "hull"}, {"capacitor transmitted", "capacitor"},
	} {
		for _, direction := range []string{"to", "by"} {
			t.Run(action.kind+direction, func(t *testing.T) {
				label := `<font><u><b>Basilisk</b></u></font> <font><b>Test &amp; Pilot</b> </font><font>[ALLY/</font><font>CORP]</font> <font>♘ Arbitrary [ship/name]</font>`
				raw := fmt.Sprintf("[ 2026.12.05 18:00:00 ] (combat) 72 remote %s %s <b>%s -</b> - Module", action.text, direction, label)
				event, ok := parseEvent(raw, "20261205_180000_300.txt", 0, "Observer", 300)
				suffix := "_out"
				peer, self := event.Target, event.Source
				if direction == "by" {
					suffix = "_in"
					peer, self = event.Source, event.Target
				}
				if !ok || event.Kind != action.kind+suffix || event.Amount == nil || *event.Amount != 72 {
					t.Fatalf("unexpected event: %+v", event)
				}
				if peer == nil || peer.Name != "Test & Pilot" || peer.Ship != "Basilisk" || peer.Alliance != "ALLY" || peer.Corporation != "CORP" {
					t.Fatalf("wrong support peer: %+v", peer)
				}
				if self == nil || self.Name != "Observer" || self.CharacterID != 300 {
					t.Fatalf("observer identity changed: %+v", self)
				}
			})
		}
	}
}

func TestLegacySupportLabelStillReadsPilot(t *testing.T) {
	event, ok := parseEvent("[ 2026.12.05 18:00:00 ] (combat) 72 remote capacitor transmitted to Basilisk [ALLY] [CORP] [Test Pilot] - - Module", "session.txt", 0, "Observer", 300)
	if !ok || event.Target.Name != "Test Pilot" || event.Target.Ship != "Basilisk" {
		t.Fatalf("legacy label changed: %+v", event)
	}
}
