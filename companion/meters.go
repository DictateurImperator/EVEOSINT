package main

import "time"

// Per-character local display only. Never added to a collector payload.
type CombatMeter struct {
	Damage60   int64
	Healing60  int64
	Damage300  int64
	Healing300 int64
}

func (m CombatMeter) DPS() float64 { return float64(m.Damage60) / 60 }
func (m CombatMeter) HPS() float64 { return float64(m.Healing60) / 60 }

type meterBucket struct {
	At              int64
	Damage, Healing int64
}
type localMeters struct{ Characters map[string]*[300]meterBucket }

func (m *localMeters) add(e Event, now time.Time) {
	if e.Amount == nil || *e.Amount <= 0 || e.Observer == "" {
		return
	}
	damage, healing := int64(0), int64(0)
	switch e.Kind {
	case "damage_out":
		damage = *e.Amount
	case "shield_out", "armor_out", "hull_out":
		healing = *e.Amount
	default:
		return
	}
	at, err := time.Parse(time.RFC3339, e.At)
	if err != nil {
		return
	}
	second := at.Unix()
	age := now.Unix() - second
	if second <= 0 || age < 0 || age >= 300 {
		return
	}
	if m.Characters == nil {
		m.Characters = map[string]*[300]meterBucket{}
	}
	buckets := m.Characters[e.Observer]
	if buckets == nil {
		buckets = &[300]meterBucket{}
		m.Characters[e.Observer] = buckets
	}
	b := &buckets[second%300]
	if b.At != second {
		*b = meterBucket{At: second}
	}
	b.Damage += damage
	b.Healing += healing
}
func (m *localMeters) seed(windows map[string][]Event, now time.Time) {
	if m.Characters != nil {
		return
	}
	m.Characters = map[string]*[300]meterBucket{}
	for _, events := range windows {
		for _, e := range events {
			m.add(e, now)
		}
	}
}
func (m *localMeters) snapshot(now time.Time) map[string]CombatMeter {
	out := map[string]CombatMeter{}
	for name, buckets := range m.Characters {
		totals := CombatMeter{}
		for _, b := range buckets {
			age := now.Unix() - b.At
			if b.At == 0 || age < 0 || age >= 300 {
				continue
			}
			totals.Damage300 += b.Damage
			totals.Healing300 += b.Healing
			if age < 60 {
				totals.Damage60 += b.Damage
				totals.Healing60 += b.Healing
			}
		}
		out[name] = totals
	}
	return out
}
