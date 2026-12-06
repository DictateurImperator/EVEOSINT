package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Actor struct {
	Name        string `json:"name,omitempty"`
	Ship        string `json:"ship,omitempty"`
	Corporation string `json:"corporation,omitempty"`
	Alliance    string `json:"alliance,omitempty"`
	CharacterID int64  `json:"character_id,omitempty"`
}
type Event struct {
	ID          string `json:"event_id"`
	At          string `json:"occurred_at"`
	Observer    string `json:"observer"`
	CharacterID int64  `json:"character_id"`
	Kind        string `json:"kind"`
	Amount      *int64 `json:"amount,omitempty"`
	Deflected   *int64 `json:"deflected,omitempty"`
	Source      *Actor `json:"source,omitempty"`
	Target      *Actor `json:"target,omitempty"`
	Weapon      string `json:"weapon,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Message     string `json:"message,omitempty"`
	FromSystem  string `json:"from_system,omitempty"`
	ToSystem    string `json:"to_system,omitempty"`
}

var tagRE = regexp.MustCompile(`<[^>]*>`)
var lineRE = regexp.MustCompile(`^\[\s*([0-9.]+ [0-9:]+)\s*\]\s*\(([^)]+)\)\s*(.*)$`)
var damageRE = regexp.MustCompile(`^(\d+) (to|from) (.+)$`)
var repRE = regexp.MustCompile(`^(\d+) remote (shield boosted|armor repaired|hull repaired|capacitor transmitted) (by|to) (.+?) - - (.+)$`)
var bracketRE = regexp.MustCompile(`\[([^\]]+)\]`)
var deflectRE = regexp.MustCompile(` - (?:Glances Off|Penetrates|Smashes|Grazes|Wrecks|Hits) \((\d+) deflected\)$`)
var qualityRE = regexp.MustCompile(` - (Glances Off|Penetrates|Smashes|Grazes|Wrecks|Hits)$`)
var tackleRE = regexp.MustCompile(`^Warp (scramble|disruption) attempt from (.+?) (?:- )?to (.+)$`)
var missOutRE = regexp.MustCompile(`^Your (.+?) misses (.+?) completely(?: - (.+))?$`)
var missInRE = regexp.MustCompile(`^(.+?) misses you completely(?: - (.+))?$`)
var neutralRE = regexp.MustCompile(`^(\d+) GJ energy neutralized (.+)$`)
var drainRE = regexp.MustCompile(`^([+-]?\d+) GJ energy drained (from|to) (.+)$`)
var jumpRE = regexp.MustCompile(`^Jumping from (.+?) to (.+)$`)
var undockRE = regexp.MustCompile(`^Undocking from (.+?) to (.+?) solar system\.$`)

func plain(s string) string {
	s = html.UnescapeString(tagRE.ReplaceAllString(s, ""))
	s = strings.Map(func(r rune) rune {
		if r < 32 {
			return ' '
		}
		return r
	}, s)
	r := []rune(strings.TrimSpace(s))
	if len(r) > 2048 {
		r = r[:2048]
	}
	return string(r)
}
func cleanField(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 256 {
		r = r[:256]
	}
	return string(r)
}
func number(s string) *int64 { n, _ := strconv.ParseInt(s, 10, 64); return &n }
func actor(s string, self Actor) *Actor {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), " -"))
	if s == "you" || s == "you!" {
		a := self
		return &a
	}
	a := Actor{}
	parts := bracketRE.FindAllStringSubmatch(s, -1)
	if strings.HasSuffix(s, ")") {
		if i := strings.LastIndex(s, "("); i >= 0 {
			a.Ship = cleanField(s[i+1 : len(s)-1])
			prefix := s[:i]
			bp := bracketRE.FindAllStringSubmatch(prefix, -1)
			if len(bp) > 0 {
				a.Corporation = cleanField(bp[len(bp)-1][1])
				a.Name = cleanField(prefix[:strings.Index(prefix, "[")])
			} else {
				a.Name = cleanField(prefix)
			}
			return &a
		}
	}
	if len(parts) > 0 {
		a.Name = cleanField(parts[len(parts)-1][1])
		a.Ship = cleanField(s[:strings.Index(s, "[")])
		if len(parts) >= 2 {
			a.Corporation = cleanField(parts[len(parts)-2][1])
		}
		if len(parts) >= 3 {
			a.Alliance = cleanField(parts[len(parts)-3][1])
		}
	} else {
		a.Name = cleanField(s)
	}
	return &a
}

// Custom overview labels keep ship and pilot in separate bold spans, followed
// by [ALLIANCE/CORPORATION] and the player's freely chosen ship name.
var customSupportLabelRE = regexp.MustCompile(`(?s)<u>\s*<b>(.*?)</b>\s*</u>.*?<b>(.*?)</b>(.*)`)
var customSupportTagsRE = regexp.MustCompile(`\[([^\[\]/\s]+)/([^\[\]/\s]+)\]`)

func customSupportActor(raw string) *Actor {
	m := customSupportLabelRE.FindStringSubmatch(raw)
	if m == nil {
		return nil
	}
	tags := customSupportTagsRE.FindStringSubmatch(plain(m[3]))
	name, ship := cleanField(plain(m[2])), cleanField(plain(m[1]))
	if tags == nil || name == "" || ship == "" {
		return nil
	}
	return &Actor{Name: name, Ship: ship, Alliance: tags[1], Corporation: tags[2]}
}

func splitWeapon(s string) (string, string) {
	i := strings.LastIndex(s, " - ")
	if i < 0 {
		return strings.TrimSpace(s), ""
	}
	return strings.TrimSpace(s[:i]), cleanField(s[i+3:])
}
func parseEvent(raw, filename string, offset int64, listener string, charID int64) (Event, bool) {
	e := Event{}
	m := lineRE.FindStringSubmatch(raw)
	if m == nil || listener == "" {
		return e, false
	}
	at, err := time.ParseInLocation("2006.01.02 15:04:05", m[1], time.UTC)
	if err != nil {
		return e, false
	}
	msg := plain(m[3])
	self := Actor{Name: listener, CharacterID: charID}
	e = Event{At: at.Format("2006-01-02T15:04:05Z"), Observer: listener, CharacterID: charID, Message: msg}
	switch m[2] {
	case "combat":
		if r := repRE.FindStringSubmatch(msg); r != nil {
			kind := map[string]string{"shield boosted": "shield", "armor repaired": "armor", "hull repaired": "hull", "capacitor transmitted": "capacitor"}[r[2]]
			e.Amount = number(r[1])
			e.Weapon = cleanField(r[5])
			peer := actor(r[4], self)
			if custom := customSupportActor(raw); custom != nil {
				peer = custom
			}
			if r[3] == "by" {
				e.Kind = kind + "_in"
				e.Source = peer
				e.Target = &self
			} else {
				e.Kind = kind + "_out"
				e.Source = &self
				e.Target = peer
			}
		} else if d := damageRE.FindStringSubmatch(msg); d != nil {
			e.Amount = number(d[1])
			tail := d[3]
			if f := deflectRE.FindStringSubmatch(tail); f != nil {
				e.Deflected = number(f[1])
				tail = strings.TrimSuffix(tail, f[0])
			}
			if q := qualityRE.FindStringSubmatch(tail); q != nil {
				e.Quality = q[1]
				tail = strings.TrimSuffix(tail, q[0])
			}
			peer, weapon := splitWeapon(tail)
			e.Weapon = weapon
			if d[2] == "to" {
				e.Kind = "damage_out"
				e.Source = &self
				e.Target = actor(peer, self)
			} else {
				e.Kind = "damage_in"
				e.Source = actor(peer, self)
				e.Target = &self
			}
		} else if r := tackleRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "warp_" + r[1]
			e.Source = actor(r[2], self)
			e.Target = actor(r[3], self)
		} else if r := missOutRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "miss_out"
			e.Source = &self
			e.Target = actor(r[2], self)
			e.Weapon = cleanField(r[1])
			if r[3] != "" {
				e.Weapon = cleanField(r[3])
			}
			e.Amount = number("0")
		} else if r := missInRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "miss_in"
			e.Source = actor(r[1], self)
			e.Target = &self
			e.Weapon = cleanField(r[2])
			e.Amount = number("0")
		} else if r := neutralRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "capacitor_neutralized"
			e.Amount = number(r[1])
			_, e.Weapon = splitWeapon(r[2])
		} else if r := drainRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "capacitor_drained"
			e.Amount = number(r[1])
			peer, w := splitWeapon(r[3])
			e.Weapon = w
			if r[2] == "from" {
				e.Source = actor(peer, self)
				e.Target = &self
			} else {
				e.Source = &self
				e.Target = actor(peer, self)
			}
		} else if strings.HasPrefix(msg, "Your target locks broken by ") {
			e.Kind = "jammed"
			peer, w := splitWeapon(strings.TrimPrefix(msg, "Your target locks broken by "))
			e.Source = actor(peer, self)
			e.Target = &self
			e.Weapon = w
		} else {
			e.Kind = "combat_other"
		}
	case "notify":
		if msg == "Ship is out of control" {
			e.Kind = "loss_signal"
			e.Source = &self
		} else if strings.HasPrefix(msg, "Following ") && strings.HasSuffix(msg, " in warp") {
			e.Kind = "warp"
		} else if strings.Contains(msg, "deactivates") || strings.Contains(msg, "is currently being reloaded") || strings.Contains(msg, "has run out of charges") || strings.HasPrefix(msg, "Loading the ") {
			e.Kind = "module"
		} else {
			return e, false
		}
	case "None":
		if r := jumpRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "jump"
			e.FromSystem = cleanField(r[1])
			e.ToSystem = cleanField(r[2])
		} else if r := undockRE.FindStringSubmatch(msg); r != nil {
			e.Kind = "undock"
			e.FromSystem = cleanField(r[1])
			e.ToSystem = cleanField(r[2])
		} else {
			return e, false
		}
	default:
		return e, false
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", filename, offset, raw)))
	e.ID = hex.EncodeToString(digest[:])
	return e, true
}
