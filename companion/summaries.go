package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type RawEvent struct {
	Event
	Version  int    `json:"version"`
	Category string `json:"category"`
	Raw      string `json:"raw"`
}
type Healing struct {
	Actor
	HP int64 `json:"hp"`
}
type Battery struct {
	Actor
	GJ int64 `json:"gj"`
}
type Totals struct {
	Damage    int64 `json:"damage_hp"`
	Healing   int64 `json:"healing_hp"`
	Capacitor int64 `json:"capacitor_gj"`
}
type DeathSummary struct {
	Version       int       `json:"version"`
	ID            string    `json:"summary_id"`
	CharacterID   int64     `json:"character_id"`
	CharacterName string    `json:"character_name"`
	At            string    `json:"death_signal_at"`
	Window        int       `json:"window_seconds"`
	Emitted       Totals    `json:"emitted"`
	Healing       []Healing `json:"received_healing"`
	Capacitor     []Battery `json:"received_capacitor,omitempty"`
}

func rawEvent(raw, path string, offset int64, p Position) (RawEvent, bool) {
	// The complete original record is retained, including markup and continuations.
	first := strings.SplitN(raw, "\n", 2)[0]
	m := lineRE.FindStringSubmatch(first)
	if m == nil || p.Listener == "" {
		return RawEvent{}, false
	}
	at, err := time.ParseInLocation("2006.01.02 15:04:05", m[1], time.UTC)
	if err != nil {
		return RawEvent{}, false
	}
	e, ok := parseEvent(first, filepath.Base(path), offset, p.Listener, p.CharacterID)
	if !ok {
		e = Event{At: at.Format("2006-01-02T15:04:05Z"), Observer: p.Listener, CharacterID: p.CharacterID, Kind: "other", Message: plain(m[3])}
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", filepath.Base(path), offset, raw)))
	e.ID = hex.EncodeToString(digest[:])
	return RawEvent{Event: e, Version: 2, Category: m[2], Raw: raw}, true
}

func summaryRelevant(e Event) bool {
	switch e.Kind {
	case "shield_in", "armor_in", "damage_out", "shield_out", "armor_out", "hull_out", "capacitor_out", "capacitor_in":
		return e.Amount != nil && *e.Amount > 0
	}
	return false
}
func makeSummary(death Event, events []Event) DeathSummary {
	s := DeathSummary{Version: 2, ID: death.ID, CharacterID: death.CharacterID, CharacterName: death.Observer, At: death.At, Window: 1800, Healing: []Healing{}}
	end, _ := time.Parse(time.RFC3339, death.At)
	start := end.Add(-30 * time.Minute)
	healers := map[string]*Healing{}
	batteries := map[string]*Battery{}
	for _, e := range events {
		at, err := time.Parse(time.RFC3339, e.At)
		if err != nil || at.Before(start) || at.After(end) || e.Amount == nil || *e.Amount <= 0 {
			continue
		}
		n := *e.Amount
		switch e.Kind {
		case "damage_out":
			s.Emitted.Damage += n
		case "shield_out", "armor_out", "hull_out":
			s.Emitted.Healing += n
		case "capacitor_out":
			s.Emitted.Capacitor += n
		case "capacitor_in":
			if e.Source == nil || e.Source.Name == "" || strings.EqualFold(e.Source.Name, death.Observer) {
				continue
			}
			key := strings.ToLower(e.Source.Name)
			b := batteries[key]
			if b == nil {
				b = &Battery{Actor: *e.Source}
				batteries[key] = b
			}
			b.GJ += n
			if e.Source.Ship != "" {
				b.Ship = e.Source.Ship
			}
			if e.Source.Corporation != "" {
				b.Corporation = e.Source.Corporation
			}
			if e.Source.Alliance != "" {
				b.Alliance = e.Source.Alliance
			}
		case "shield_in", "armor_in":
			if e.Source == nil || e.Source.Name == "" || strings.EqualFold(e.Source.Name, death.Observer) {
				continue
			}
			key := strings.ToLower(e.Source.Name)
			h := healers[key]
			if h == nil {
				h = &Healing{Actor: *e.Source}
				healers[key] = h
			}
			h.HP += n
			if e.Source.Ship != "" {
				h.Ship = e.Source.Ship
			}
			if e.Source.Corporation != "" {
				h.Corporation = e.Source.Corporation
			}
			if e.Source.Alliance != "" {
				h.Alliance = e.Source.Alliance
			}
		}
	}
	for _, b := range batteries {
		s.Capacitor = append(s.Capacitor, *b)
	}
	sort.Slice(s.Capacitor, func(i, j int) bool {
		if s.Capacitor[i].GJ != s.Capacitor[j].GJ {
			return s.Capacitor[i].GJ > s.Capacitor[j].GJ
		}
		return s.Capacitor[i].Name < s.Capacitor[j].Name
	})
	for _, h := range healers {
		s.Healing = append(s.Healing, *h)
	}
	sort.Slice(s.Healing, func(i, j int) bool {
		if s.Healing[i].HP != s.Healing[j].HP {
			return s.Healing[i].HP > s.Healing[j].HP
		}
		return s.Healing[i].Name < s.Healing[j].Name
	})
	return s
}
func updateWindow(windows map[string][]Event, e Event) *DeathSummary {
	key := fmt.Sprintf("%d:%s", e.CharacterID, e.Observer)
	at, _ := time.Parse(time.RFC3339, e.At)
	start := at.Add(-30 * time.Minute).Format(time.RFC3339)
	old := windows[key]
	// Context is chronological. Trim the rolling window rather than copying
	// its entire contents for every line of a dense fight.
	first := sort.Search(len(old), func(i int) bool { return old[i].At >= start })
	end := first + sort.Search(len(old)-first, func(i int) bool { return old[first+i].At > e.At })
	for i := 0; i < first; i++ {
		old[i] = Event{}
	}
	for i := end; i < len(old); i++ {
		old[i] = Event{}
	}
	kept := old[first:end]
	if len(kept) == 0 {
		kept = nil
	} else if cap(kept) > 4*len(kept) {
		// Release an oversized backing array after a burst. This never limits
		// the number of events retained in the thirty-minute window.
		kept = append([]Event(nil), kept...)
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
func encodeRaw(events []RawEvent) []byte {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for _, e := range events {
		_ = enc.Encode(e)
	}
	return []byte(b.String())
}
