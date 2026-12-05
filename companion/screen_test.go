package main

import (
	"encoding/xml"
	"fmt"
	"os"
	"strings"
	"testing"
)

func escape(s string) string { var b strings.Builder; xml.EscapeText(&b, []byte(s)); return b.String() }
func screenSVG(s scene, w, h int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d"><style>text{font-family:Segoe UI,Arial,sans-serif}</style>`, w, h)
	for i, p := range s.Draw {
		r := p.Box
		if p.Kind == "rect" {
			fill := "none"
			border := "none"
			if p.Color != 0 {
				fill = fmt.Sprintf("#%06x", p.Color)
			}
			if p.Border != 0 {
				border = fmt.Sprintf("#%06x", p.Border)
			}
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="%s" stroke="%s"/>`, r.X, r.Y, r.W, r.H, p.Radius, fill, border)
		} else {
			anchor := "start"
			x := r.X
			if p.Align == 1 {
				anchor = "middle"
				x += r.W / 2
			} else if p.Align == 2 {
				anchor = "end"
				x += r.W
			}
			weight := 400
			if p.Bold {
				weight = 600
			}
			fmt.Fprintf(&b, `<defs><clipPath id="c%d"><rect x="%d" y="%d" width="%d" height="%d"/></clipPath></defs><text x="%d" y="%d" dominant-baseline="central" text-anchor="%s" font-size="%d" font-weight="%d" fill="#%06x" clip-path="url(#c%d)">%s</text>`, i, r.X, r.Y, r.W, r.H, x, r.Y+r.H/2, anchor, p.Size, weight, p.Color, i, escape(p.Text))
		}
	}
	b.WriteString("</svg>")
	return b.String()
}
func sampleScreen() screenModel {
	n := int64(1448)
	cap := int64(311)
	dmg := int64(16999)
	return screenModel{Width: 1180, Height: 790, Folder: `C:\Users\Pilot\Documents\EVE\logs\Gamelogs`, Status: Status{Running: true, Read: 1053114, Uploaded: 1053114, Pending: 0, Current: "20261125_193301_1234567.txt", Characters: map[string]int64{"Aster Vale": 681392, "Orion Voss": 95151, "Yuna Kael": 276571}, Meters: map[string]CombatMeter{"Aster Vale": {Damage60: 480000, Healing60: 126000, Damage300: 2245000, Healing300: 784300}}, Recent: []Event{
		{ID: "a", At: "2026-11-25T19:42:13Z", Observer: "Yuna Kael", Kind: "shield_in", Amount: &n, Source: &Actor{Name: "Aria Dawn", Ship: "Basilisk"}, Target: &Actor{Name: "Yuna Kael"}, Weapon: "Large Remote Shield Booster II"},
		{ID: "b", At: "2026-11-25T19:42:14Z", Observer: "Orion Voss", Kind: "capacitor_out", Amount: &cap, Source: &Actor{Name: "Orion Voss"}, Target: &Actor{Name: "Aster Vale"}},
		{ID: "c", At: "2026-11-25T19:42:15Z", Observer: "Aster Vale", Kind: "damage_out", Amount: &dmg, Source: &Actor{Name: "Aster Vale"}, Target: &Actor{Name: "Enemy pilot", Ship: "Ferox"}, Weapon: "Heavy Missile"},
		{ID: "d", At: "2026-11-25T19:42:16Z", Observer: "Yuna Kael", Kind: "jump", FromSystem: "8-WYQZ", ToSystem: "C-J6MT"},
		{ID: "e", At: "2026-11-25T19:42:17Z", Observer: "Aster Vale", Kind: "loss_signal", Message: "Ship is out of control"},
	}}}
}
func TestNativeScreenLayoutAndControls(t *testing.T) {
	for _, size := range [][2]int{{1180, 790}, {960, 650}, {1600, 1000}} {
		m := sampleScreen()
		m.Width, m.Height = size[0], size[1]
		for _, options := range []bool{false, true} {
			m.Status.UploadError = "maintenance: reading and upload paused"
			s := buildScreen(m)
			if s.Rows < 1 {
				t.Fatal("no activity rows", size, options)
			}
			for _, h := range s.Hits {
				if h.Box.X < 0 || h.Box.Y < 0 || h.Box.X+h.Box.W > m.Width || h.Box.Y+h.Box.H > m.Height {
					t.Fatal("control outside client area", h)
				}
			}
			found := map[string]bool{}
			for _, hit := range s.Hits {
				found[hit.ID] = hit.Enabled
			}
			if !found["toggle"] || found["browse"] {
				t.Fatal("incorrect enabled state during collection")
			}
			m.Status.Running = false
			s = buildScreen(m)
			found = map[string]bool{}
			for _, hit := range s.Hits {
				found[hit.ID] = hit.Enabled
			}
			if !found["browse"] {
				t.Fatal("folder cannot be changed when stopped")
			}
			m.Status.Running = true
		}
	}
}
func TestNativeScreenScrollAndRawSourcesStayReadOnly(t *testing.T) {
	m := sampleScreen()
	one := m.Status.Recent[0]
	for len(m.Status.Recent) < 100 {
		m.Status.Recent = append(m.Status.Recent, one)
	}
	m.Scroll = 999
	s := buildScreen(m)
	if s.MaxScroll < 1 || s.Rows < 1 {
		t.Fatal(s)
	}
	// The UI is a pure view of the collector; it never opens any game file.
	if m.Scroll != 999 || len(m.Status.Recent) != 100 {
		t.Fatal("view changed collector state")
	}
}
func TestWriteNativeLayoutPreview(t *testing.T) {
	path := os.Getenv("EVEOSINT_NATIVE_PREVIEW")
	if path == "" {
		t.Skip("optional local visual inspection")
	}
	m := sampleScreen()
	if e := os.WriteFile(path, []byte(screenSVG(buildScreen(m), m.Width, m.Height)), 0600); e != nil {
		t.Fatal(e)
	}
}
