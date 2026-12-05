package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLocalOutputWindowsDirectionsAndExpiry(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	m := localMeters{}
	add := func(name, kind string, age int, n int64) {
		m.add(Event{Observer: name, Kind: kind, At: now.Add(-time.Duration(age) * time.Second).Format(time.RFC3339), Amount: &n}, now)
	}
	add("Pilot A", "damage_out", 0, 600)
	add("Pilot A", "damage_out", 59, 1200)
	add("Pilot A", "damage_out", 60, 400)
	add("Pilot A", "damage_out", 299, 800)
	add("Pilot A", "damage_out", 300, 9000)
	add("Pilot A", "damage_out", -1, 9000)
	add("Pilot A", "shield_out", 1, 120)
	add("Pilot A", "armor_out", 2, 240)
	add("Pilot A", "hull_out", 3, 60)
	add("Pilot A", "shield_out", 60, 180)
	add("Pilot A", "damage_in", 0, 9999)
	add("Pilot A", "shield_in", 0, 9999)
	add("Pilot A", "capacitor_out", 0, 9999)
	add("Pilot A", "damage_out", 0, -5)
	add("Pilot B", "damage_out", 0, 60)
	got := m.snapshot(now)
	a, b := got["Pilot A"], got["Pilot B"]
	if a.Damage60 != 1800 || a.Healing60 != 420 || a.Damage300 != 3000 || a.Healing300 != 600 || a.DPS() != 30 || a.HPS() != 7 {
		t.Fatal(a)
	}
	if b.DPS() != 1 || b.Healing300 != 0 {
		t.Fatal("characters mixed", b)
	}
	expired := m.snapshot(now.Add(300 * time.Second))["Pilot A"]
	if expired != (CombatMeter{}) {
		t.Fatal("idle output did not expire", expired)
	}
	add("Pilot A", "damage_out", 600, 90000)
	if m.snapshot(now)["Pilot A"] != a {
		t.Fatal("historical import changed live output")
	}
	// Reusing a second slot after five minutes replaces its old contents.
	later := now.Add(300 * time.Second)
	n := int64(10)
	m.add(Event{Observer: "Pilot A", Kind: "damage_out", At: later.Format(time.RFC3339), Amount: &n}, later)
	if m.snapshot(later)["Pilot A"].Damage300 != 10 {
		t.Fatal("ring retained an old cycle")
	}
}

func TestMetersIndependentOfTimelineCapAndUploadAcknowledgements(t *testing.T) {
	r := newReader(t.TempDir())
	state := Checkpoint{Windows: map[string][]Event{}, Characters: map[string]int64{}}
	r.syncStatus(state, nil, false)
	now := time.Now().UTC()
	n := int64(30)
	events := []RawEvent{}
	for i := 0; i < 250; i++ {
		events = append(events, RawEvent{Event: Event{ID: fmt.Sprint(i), Observer: "Pilot", Kind: "damage_out", At: now.Format(time.RFC3339), Amount: &n}})
	}
	state.Windows["Pilot"] = []Event{}
	for _, e := range events {
		state.Windows["Pilot"] = append(state.Windows["Pilot"], e.Event)
	}
	r.syncStatus(state, events, true)
	r.syncStatus(state, nil, false)
	s := r.snapshot()
	if len(s.Recent) != 100 || s.Meters["Pilot"].Damage60 != 7500 {
		t.Fatal("meters cropped with timeline or double-counted ACK", len(s.Recent), s.Meters)
	}
	restored := newReader(t.TempDir())
	restored.syncStatus(state, nil, true)
	if restored.snapshot().Meters["Pilot"] != s.Meters["Pilot"] {
		t.Fatal("live counters lost on restore")
	}
}

func TestPerCharacterMeterControlsAndLabels(t *testing.T) {
	m := sampleScreen()
	m.Status.Meters = map[string]CombatMeter{"Aster Vale": {Damage60: 600, Healing60: 120, Damage300: 6000, Healing300: 1200}}
	if activeMeterCharacter(m) != "Aster Vale" {
		t.Fatal("no initial character")
	}
	m.MeterCharacter = nextMeterCharacter(m, -1)
	if m.MeterCharacter != "Yuna Kael" {
		t.Fatal("previous did not wrap", m.MeterCharacter)
	}
	m.MeterCharacter = nextMeterCharacter(m, 1)
	if m.MeterCharacter != "Aster Vale" {
		t.Fatal("next did not wrap")
	}
	text := []string{}
	controls := map[string]bool{}
	for _, p := range buildScreen(m).Draw {
		text = append(text, p.Text)
	}
	for _, h := range buildScreen(m).Hits {
		controls[h.ID] = h.Enabled
	}
	for _, label := range []string{"DPS", "HEALING / SEC", "DAMAGE · 5 MIN", "HEALING · 5 MIN", "10.0", "2.0", "6,000", "1,200"} {
		if !strings.Contains(strings.Join(text, "\n"), label) {
			t.Fatal("missing meter", label)
		}
	}
	if !controls["meter_previous"] || !controls["meter_next"] {
		t.Fatal("cannot switch character")
	}
	if meterRate(12345.67) != "12,345.7" {
		t.Fatal("rate formatting")
	}
}
