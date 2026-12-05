package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func policyEvent(at time.Time, kind string) RawEvent {
	n := int64(100)
	return RawEvent{Event: Event{ID: "stable", At: at.Format(time.RFC3339), Observer: "Pilot", CharacterID: 1, Kind: kind, Amount: &n}, Version: 2}
}
func TestSevenDayPolicyAndRequestedPeriod(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		age  time.Duration
		kind string
		keep bool
	}{
		{7 * 24 * time.Hour, "damage_out", true}, {7*24*time.Hour + time.Second, "damage_out", true},
		{100 * 24 * time.Hour, "damage_in", true}, {100 * 24 * time.Hour, "damage_out", true},
		{8 * 24 * time.Hour, "shield_in", true}, {8 * 24 * time.Hour, "armor_out", true}, {8 * 24 * time.Hour, "hull_out", true},
		{8 * 24 * time.Hour, "capacitor_in", true}, {8 * 24 * time.Hour, "capacitor_out", true}, {8 * 24 * time.Hour, "hull_in", false},
		{8 * 24 * time.Hour, "jump", false},
	} {
		e := policyEvent(now.Add(-tc.age), tc.kind)
		if keepRaw(e, now, nil) != tc.keep {
			t.Fatal(tc)
		}
	}
	e := policyEvent(now.Add(-100*24*time.Hour), "jump")
	req := ReplayRequest{ID: 1, CharacterID: 1, From: e.At, To: e.At}
	if !keepRaw(e, now, []ReplayRequest{req}) {
		t.Fatal("exact requested boundary excluded")
	}
	req.CharacterID = 2
	if keepRaw(e, now, []ReplayRequest{req}) {
		t.Fatal("other character's request applied")
	}
	u := Upload{Path: "/collector/combat-events", Body: encodeRaw([]RawEvent{e, policyEvent(now, "damage_out")}), Count: 2}
	if err := filterQueued(&u, now, nil); err != nil || u.Count != 1 {
		t.Fatal(u.Count, err)
	}
}
func TestNewDamagePolicyRevisitsChosenHistoryOnceWithoutDiscardingUploads(t *testing.T) {
	state := Checkpoint{Positions: map[string]Position{"old.txt": {Offset: 100}},
		RawQueue: []RawBatch{{File: "pending.ndjson", Count: 1}}}
	if upgradeHistoryPolicy(&state, false) || len(state.Positions) != 1 {
		t.Fatal("history must stay opt-in")
	}
	if !upgradeHistoryPolicy(&state, true) || len(state.Positions) != 0 || len(state.RawQueue) != 1 {
		t.Fatal("new damage history skipped or queued upload discarded")
	}
	state.Positions["old.txt"] = Position{Offset: 200}
	if upgradeHistoryPolicy(&state, true) || state.Positions["old.txt"].Offset != 200 {
		t.Fatal("completed history repeated")
	}
}
func TestCapacitorIsSeparateInDeathSummary(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	hp := policyEvent(now.Add(-time.Minute), "shield_in")
	hp.Source = &Actor{Name: "Logi", Ship: "Basilisk"}
	cap := policyEvent(now.Add(-time.Second), "capacitor_in")
	cap.Source = &Actor{Name: "Battery", Ship: "Guardian"}
	outgoing := policyEvent(now.Add(-2*time.Second), "capacitor_out")
	death := Event{ID: "death", At: now.Format(time.RFC3339), Observer: "Pilot", CharacterID: 1, Kind: "loss_signal"}
	s := makeSummary(death, []Event{hp.Event, cap.Event, outgoing.Event})
	if len(s.Healing) != 1 || s.Healing[0].HP != 100 || len(s.Capacitor) != 1 || s.Capacitor[0].GJ != 100 || s.Emitted.Capacitor != 100 || s.Emitted.Healing != 0 {
		t.Fatalf("%+v", s)
	}
	root := t.TempDir()
	old := s
	old.Capacitor = nil
	if _, e := cachedSummary(root, &old); e != nil {
		t.Fatal(e)
	}
	body, e := cachedSummary(root, &s)
	if e != nil {
		t.Fatal(e)
	}
	var saved DeathSummary
	json.Unmarshal(body, &saved)
	if len(saved.Capacitor) != 1 || saved.Emitted != old.Emitted {
		t.Fatal("upgrade changed immutable totals or lost capacitor")
	}
}
func TestRecentFirstPreservesPreviousSessionHealingAndDamage(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	os.MkdirAll(folder, 0700)
	older := filepath.Join(folder, "20261126_235000_1.txt")
	newer := filepath.Join(folder, "20261127_000100_1.txt")
	os.WriteFile(older, []byte("Listener: Pilot\n[ 2026.11.26 23:55:00 ] (combat) 150 remote shield boosted by Basilisk [A] [C] [Logi] - - Rep\n[ 2026.11.26 23:56:00 ] (combat) 30 to Target[C](Ship) - Gun - Hits\n"), 0600)
	os.WriteFile(newer, []byte("Listener: Pilot\n[ 2026.11.27 00:02:00 ] (notify) Ship is out of control\n"), 0600)
	paths, e := txtFiles(folder)
	if e != nil {
		t.Fatal(e)
	}
	if paths[0] != newer {
		t.Fatal(paths)
	}
	p, _ := metadata(newer)
	_, events, e := readChunk(newer, p)
	if e != nil {
		t.Fatal(e)
	}
	context, e := previousContext(paths, newer, p, events[0].Event)
	if e != nil {
		t.Fatal(e)
	}
	summary := makeSummary(events[0].Event, context)
	if len(summary.Healing) != 1 || summary.Healing[0].HP != 150 || summary.Emitted.Damage != 30 {
		t.Fatalf("%+v", summary)
	}
}
func TestAdminReplayBypassesNormalCheckpointWithoutChangingIt(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	os.MkdirAll(folder, 0700)
	path := filepath.Join(folder, "20260503_235000_1.txt")
	os.WriteFile(path, []byte("Listener: Pilot\n[ 2026.05.03 23:59:59 ] (hint) Before\n[ 2026.05.04 00:00:01 ] (hint) Wanted\n[ 2026.05.04 00:00:02 ] (hint) After\n"), 0600)
	info, _ := os.Stat(path)
	state := Checkpoint{Positions: map[string]Position{filepath.Base(path): {Offset: info.Size()}}}
	request := ReplayRequest{ID: 7, CharacterID: 1, From: "2026-05-04T00:00:01Z", To: "2026-05-04T00:00:01Z"}
	c := Config{Folder: folder, Selection: &Selection{All: true}}
	pending, e := replayPending(c, []string{path}, state, []ReplayRequest{request})
	if e != nil {
		t.Fatal(e)
	}
	if pending == nil || len(pending.Uploads) != 1 || pending.Uploads[0].Count != 1 {
		t.Fatalf("%+v", pending)
	}
	if pending.Next.Positions[filepath.Base(path)].Offset != info.Size() {
		t.Fatal("normal progress changed")
	}
	var event RawEvent
	json.Unmarshal(pending.Uploads[0].Body, &event)
	if event.At != request.From {
		t.Fatal(event.At)
	}
	again, e := replayPending(c, []string{path}, pending.Next, []ReplayRequest{request})
	if e != nil || again != nil {
		t.Fatal("completed replay repeated", e)
	}
}
