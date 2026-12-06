package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func BenchmarkDenseCombatWindow(b *testing.B) {
	for _, n := range []int{2000, 6000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			amount := int64(1)
			events := make([]Event, n)
			at := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)
			for i := range events {
				events[i] = Event{At: at.Add(time.Duration(i/20) * time.Second).Format(time.RFC3339), Observer: "Synthetic Pilot", CharacterID: 1, Kind: "damage_out", Amount: &amount}
			}
			b.ResetTimer()
			for run := 0; run < b.N; run++ {
				windows := map[string][]Event{}
				for _, event := range events {
					updateWindow(windows, event)
				}
			}
		})
	}
}
func BenchmarkCheckpointWithCombatWindow(b *testing.B) {
	amount := int64(1)
	state := Checkpoint{Positions: map[string]Position{}, Windows: map[string][]Event{}, Characters: map[string]int64{}}
	for i := 0; i < 6000; i++ {
		state.Windows["1:Pilot"] = append(state.Windows["1:Pilot"], Event{At: "2026-12-05T20:00:00Z", Observer: "Pilot", CharacterID: 1, Kind: "damage_out", Amount: &amount, Source: &Actor{Name: "Pilot"}, Target: &Actor{Name: "Target"}})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copyCheckpoint(state)
	}
}

func referenceWindow(windows map[string][]Event, e Event) *DeathSummary {
	key := fmt.Sprintf("%d:%s", e.CharacterID, e.Observer)
	at, _ := time.Parse(time.RFC3339, e.At)
	start := at.Add(-30 * time.Minute).Format(time.RFC3339)
	kept := []Event{}
	for _, old := range windows[key] {
		if old.At >= start && old.At <= e.At {
			kept = append(kept, old)
		}
	}
	if summaryRelevant(e) {
		kept = append(kept, e)
	}
	windows[key] = kept
	if e.Kind == "loss_signal" && e.CharacterID > 0 {
		s := makeSummary(e, kept)
		return &s
	}
	return nil
}

func TestRollingWindowKeepsOriginalSummaryRules(t *testing.T) {
	expected, actual := map[string][]Event{}, map[string][]Event{}
	start := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)
	offsets := []int{0, 0, 10, 1800, 1801, 1801, 900, 901, 2700, 2701, 4502}
	for i, offset := range offsets {
		for _, kind := range []string{"shield_in", "armor_in", "damage_out", "shield_out", "capacitor_in", "capacitor_out", "other", "loss_signal"} {
			amount := int64(i + 1)
			event := Event{ID: fmt.Sprint(i, kind), At: start.Add(time.Duration(offset) * time.Second).Format(time.RFC3339), Observer: "Pilot", CharacterID: 1, Kind: kind, Amount: &amount, Source: &Actor{Name: "Logi", Ship: "Basilisk"}}
			want, got := referenceWindow(expected, event), updateWindow(actual, event)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("summary changed at %d %s: got %+v want %+v", offset, kind, got, want)
			}
			a, b := actual["1:Pilot"], expected["1:Pilot"]
			if len(a) != len(b) {
				t.Fatalf("window length changed: %d != %d", len(a), len(b))
			}
			for index := range a {
				if !reflect.DeepEqual(a[index], b[index]) {
					t.Fatal("window contents changed")
				}
			}
		}
	}
}

func TestExpiredCombatWindowReleasesReferences(t *testing.T) {
	windows := map[string][]Event{}
	amount := int64(100)
	for i := 0; i < 6000; i++ {
		updateWindow(windows, Event{At: "2026-12-05T20:00:00Z", Observer: "Pilot", CharacterID: 1, Kind: "damage_out", Amount: &amount, Source: &Actor{Name: "Pilot"}})
	}
	if len(windows["1:Pilot"]) != 6000 {
		t.Fatal("dense window was truncated")
	}
	backing := windows["1:Pilot"]
	updateWindow(windows, Event{At: "2026-12-05T20:30:01Z", Observer: "Pilot", CharacterID: 1, Kind: "other"})
	if windows["1:Pilot"] != nil {
		t.Fatal("expired backing array retained")
	}
	for _, event := range backing {
		if !reflect.DeepEqual(event, Event{}) {
			t.Fatal("expired event references retained")
		}
	}
}

func TestCheckpointCopyIsolatedAndExistingProgressPreserved(t *testing.T) {
	amount, deflected := int64(100), int64(20)
	original := Checkpoint{RawPolicy: 2, Read: 1000, Uploaded: 900, FlushRaw: true, NextUploadAt: time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC),
		Positions:  map[string]Position{"file.txt": {Offset: 123, Listener: "Pilot", CharacterID: 1, Encoding: "utf8"}},
		Windows:    map[string][]Event{"1:Pilot": {{At: "2026-12-05T20:00:00Z", Amount: &amount, Deflected: &deflected, Source: &Actor{Name: "Pilot"}, Target: &Actor{Name: "Target"}}}},
		Characters: map[string]int64{"Pilot": 1000}, RawQueue: []RawBatch{{File: "pending.ndjson", Count: 100}}, Replays: map[string]map[string]Position{"1": {"file.txt": {Offset: 42}}}}
	body, _ := json.Marshal(original)
	// The same checkpoint format remains readable after an application upgrade.
	var restored Checkpoint
	if err := json.Unmarshal(body, &restored); err != nil {
		t.Fatal(err)
	}
	cloned := copyCheckpoint(restored)
	if !reflect.DeepEqual(restored, cloned) {
		t.Fatal("saved progress changed while copying")
	}
	cloned.Positions["file.txt"] = Position{Offset: 999}
	cloned.Windows["1:Pilot"][0].Source.Name = "changed"
	cloned.Windows["1:Pilot"][0].Target.Name = "changed"
	*cloned.Windows["1:Pilot"][0].Amount = 999
	*cloned.Windows["1:Pilot"][0].Deflected = 999
	cloned.Characters["Pilot"] = 999
	cloned.RawQueue[0].File = "changed"
	cloned.Replays["1"]["file.txt"] = Position{Offset: 999}
	after, _ := json.Marshal(restored)
	if string(after) != string(body) {
		t.Fatal("future progress modified the unacknowledged checkpoint")
	}
}
