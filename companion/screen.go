package main

import (
	"fmt"
	"strings"
)

type box struct{ X, Y, W, H int }

func (b box) contains(x, y int) bool { return x >= b.X && y >= b.Y && x < b.X+b.W && y < b.Y+b.H }

type paint struct {
	Kind          string
	Box           box
	Color, Border uint32
	Radius        int
	Text          string
	Size          int
	Bold          bool
	Align         int
}
type hit struct {
	ID      string
	Box     box
	Enabled bool
}
type scene struct {
	Draw                              []paint
	Hits                              []hit
	Rows                              int
	MaxScroll                         int
	CharacterRows, MaxCharacterScroll int
}
type screenModel struct {
	SSORequired                                        bool
	SSO                                                SSOView
	Width, Height                                      int
	Status                                             Status
	Folder, Error, Hover, Focus                        string
	MeterCharacter                                     string
	Busy, Closing                                      bool
	Scroll                                             int
	Setup, Scanning                                    bool
	Choices                                            Selection
	Catalog                                            Catalog
	SelectedFiles, SelectedCharacters, CharacterScroll int
}

const (
	bg       uint32 = 0x080D17
	surface  uint32 = 0x101A2B
	surface2 uint32 = 0x152237
	stroke   uint32 = 0x24344B
	white    uint32 = 0xE8EFFA
	muted    uint32 = 0x8597B3
	blue     uint32 = 0x5BA4FF
	cyan     uint32 = 0x55D6E8
	green    uint32 = 0x5DDDAB
	amber    uint32 = 0xEABF72
	red      uint32 = 0xF08796
)

func comma(n int64) string {
	s := fmt.Sprint(n)
	negative := strings.HasPrefix(s, "-")
	if negative {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if negative {
		return "-" + s
	}
	return s
}
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func eventLabel(kind string) (string, uint32) {
	switch kind {
	case "damage_in":
		return "Damage received", red
	case "damage_out":
		return "Damage dealt", cyan
	case "shield_in", "armor_in", "hull_in":
		return "Healing received", green
	case "shield_out", "armor_out", "hull_out":
		return "Healing given", green
	case "capacitor_in", "capacitor_out":
		return "Capacitor", 0xB9A0F5
	case "loss_signal":
		return "Loss signal", red
	case "jump":
		return "System jump", blue
	case "undock":
		return "Undocking", blue
	case "warp":
		return "Warp", blue
	case "module":
		return "Module", muted
	case "miss_in", "miss_out":
		return "Miss", muted
	case "jammed", "warp_scramble", "warp_disruption":
		return "Electronic warfare", amber
	default:
		return "Observation", muted
	}
}
func eventDetails(e Event) string {
	name := func(a *Actor) string {
		if a == nil {
			return ""
		}
		s := a.Name
		if s == "" {
			s = a.Ship
		}
		if a.Name != "" && a.Ship != "" {
			s += " · " + a.Ship
		}
		return s
	}
	if e.Source != nil || e.Target != nil {
		s := name(e.Source) + " → " + name(e.Target)
		if e.Weapon != "" {
			s += " · " + e.Weapon
		}
		return s
	}
	if e.FromSystem != "" || e.ToSystem != "" {
		return e.FromSystem + " → " + e.ToSystem
	}
	return e.Message
}
func buildScreen(m screenModel) scene {
	s := scene{}
	w, h := m.Width, m.Height
	rect := func(b box, fill, border uint32, r int) {
		s.Draw = append(s.Draw, paint{Kind: "rect", Box: b, Color: fill, Border: border, Radius: r})
	}
	text := func(b box, value string, size int, color uint32, bold bool, align int) {
		s.Draw = append(s.Draw, paint{Kind: "text", Box: b, Text: value, Size: size, Color: color, Bold: bold, Align: align})
	}
	line := func(x, y, length int, color uint32) { rect(box{x, y, length, 1}, color, 0, 0) }
	button := func(id, label string, b box, primary, enabled bool) {
		fill, border, fg := surface2, stroke, white
		if primary {
			fill = 0x2573DD
			border = fill
		}
		if m.Hover == id && enabled {
			if primary {
				fill = 0x3386F4
			} else {
				fill = 0x1E3150
			}
			border = blue
		}
		if !enabled {
			fill = 0x111A29
			fg = 0x53647D
		}
		rect(b, fill, border, 9)
		if m.Focus == id && enabled {
			rect(box{b.X - 3, b.Y - 3, b.W + 6, b.H + 6}, 0, blue, 11)
		}
		text(box{b.X + 10, b.Y, b.W - 20, b.H}, label, 13, fg, true, 1)
		s.Hits = append(s.Hits, hit{id, b, enabled})
	}
	rect(box{0, 0, w, h}, bg, 0, 0)
	rect(box{0, 0, w, 73}, 0x0B121F, 0, 0)
	line(0, 72, w, 0x1B2A40)
	rect(box{28, 19, 34, 34}, 0x132A43, 0x254766, 10)
	text(box{28, 18, 34, 34}, "E", 23, cyan, true, 1)
	text(box{74, 16, 220, 24}, "EVEOSINT", 21, white, true, 0)
	text(box{75, 41, 220, 16}, "C O M P A N I O N", 9, muted, false, 0)
	rect(box{w - 159, 24, 128, 27}, 0x112B2A, 0x234A42, 13)
	text(box{w - 153, 24, 116, 27}, "READ ONLY", 10, green, true, 1)
	compact := h < 720
	margin := 28
	content := w - 2*margin
	titleY, subtitleY := 91, 130
	if compact {
		titleY, subtitleY = 83, 121
	}
	text(box{margin, titleY, content - 200, 36}, "Combat logs", 29, white, true, 0)
	text(box{margin, subtitleY, content - 200, 22}, "Your observations. One clear timeline.", 13, muted, false, 0)
	state, stateColor := "Paused", muted
	if m.Setup {
		state = "Ready to start"
		stateColor = blue
	}
	if m.Scanning {
		state = "Reading headers"
		stateColor = amber
	}
	if m.Status.Running {
		state = "Collecting"
		stateColor = green
	}
	if m.Status.Running && m.Status.UploadError != "" {
		state = "Waiting for site"
		stateColor = amber
	}
	if m.Status.UpdateRequired || m.SSO.UpdateRequired {
		state = "Update required"
		stateColor = amber
	}
	if m.Status.ReadError != "" || m.Error != "" {
		state = "Needs attention"
		stateColor = amber
	}
	if m.Busy {
		state = "Stopping…"
		stateColor = amber
	}
	if m.Closing {
		state = "Closing…"
		stateColor = amber
	}
	rect(box{w - 184, 105, 156, 29}, surface, stroke, 14)
	text(box{w - 174, 105, 136, 29}, "●  "+state, 11, stateColor, false, 1)
	y := 166
	if compact {
		y = 150
	}
	sourceH := 76
	rect(box{margin, y, content, sourceH}, surface, stroke, 12)
	text(box{margin + 18, y + 12, content - 380, 18}, "LOG SOURCE", 10, muted, true, 0)
	folder := m.Folder
	if folder == "" {
		folder = "Choose your EVE Gamelogs folder"
	}
	text(box{margin + 18, y + 34, content - 380, 24}, folder, 13, white, false, 0)
	enabled := !m.Status.Running && !m.Busy && !m.Closing && !m.Scanning
	button("browse", "Change folder", box{w - margin - 252, y + 20, 126, 36}, false, enabled)
	action := "Start"
	if m.Status.Running {
		action = "Pause"
	}
	canStart := !m.Busy && !m.Closing && !m.Scanning
	if m.SSORequired && !m.Status.Running {
		canStart = canStart && m.SSO.Connected && !m.SSO.Busy
	}
	if m.Setup && !m.Status.Running {
		canStart = canStart && m.Choices.valid() == nil && (!m.Choices.IncludeHistory || m.SelectedFiles > 0)
	}
	button("toggle", action, box{w - margin - 113, y + 20, 96, 36}, true, canStart)
	y += sourceH + 18
	if m.SSORequired {
		rect(box{margin, y, content, 62}, surface, stroke, 10)
		label := "Connect with EVE Online"
		if m.SSO.Connected {
			label = "Add EVE character"
		}
		authEnabled := !m.Status.Running && !m.SSO.Busy && !m.Busy && !m.Closing
		needsUpdate := m.SSO.UpdateRequired || m.Status.UpdateRequired
		if needsUpdate {
			button("companion_update", "Download update", box{margin + 12, y + 13, 215, 36}, true, !m.Busy && !m.Closing)
		} else {
			button("sso_connect", label, box{margin + 12, y + 13, 215, 36}, true, authEnabled)
		}
		button("sso_disconnect", "Disconnect", box{margin + 240, y + 13, 110, 36}, false, authEnabled && m.SSO.Connected)
		message := fmt.Sprintf("%d authenticated characters", len(m.SSO.Characters))
		if m.SSO.Message != "" {
			message = m.SSO.Message
		}
		if needsUpdate {
			message = "Companion update required. Download the current version to resume sending."
		}
		text(box{margin + 365, y + 8, content - 380, 46}, message, 12, muted, false, 0)
		y += 76
	}
	if m.Setup {
		drawSelection(&s, m, y)
		return s
	}
	name := activeMeterCharacter(m)
	meter := m.Status.Meters[name]
	panelH := 150
	if compact {
		panelH = 128
	}
	rect(box{margin, y, content, panelH}, surface, stroke, 12)
	text(box{margin + 18, y + 10, 115, 25}, "YOUR OUTPUT", 10, muted, true, 0)
	displayName := name
	if displayName == "" {
		displayName = "Waiting for a character"
	}
	text(box{margin + 142, y + 7, content - 250, 30}, displayName, 16, white, true, 0)
	canSwitch := len(meterCharacters(m)) > 1 && !m.Busy && !m.Closing
	button("meter_previous", "‹", box{w - margin - 94, y + 7, 32, 30}, false, canSwitch)
	button("meter_next", "›", box{w - margin - 52, y + 7, 32, 30}, false, canSwitch)
	gap := 10
	cardW := (content - 36 - gap*3) / 4
	labels := []string{"DPS", "HEALING / SEC", "DAMAGE · 5 MIN", "HEALING · 5 MIN"}
	values := []string{meterRate(meter.DPS()), meterRate(meter.HPS()), comma(meter.Damage300), comma(meter.Healing300)}
	notes := []string{"Last 60 seconds · HP/s", "Last 60 seconds · HP/s", "Last 5 minutes · HP", "Last 5 minutes · HP"}
	colors := []uint32{cyan, green, cyan, green}
	cardTop, cardH, valueSize := y+47, 88, 28
	if compact {
		cardTop = y + 42
		cardH = 75
		valueSize = 25
	}
	for i, label := range labels {
		x := margin + 18 + i*(cardW+gap)
		rect(box{x, cardTop, cardW, cardH}, surface2, stroke, 8)
		rect(box{x + 12, cardTop + 13, 3, 10}, colors[i], 0, 1)
		text(box{x + 23, cardTop + 7, cardW - 32, 22}, label, 9, muted, true, 0)
		text(box{x + 12, cardTop + 28, cardW - 24, 32}, values[i], valueSize, colors[i], true, 0)
		noteY := cardTop + 64
		if compact {
			noteY = cardTop + 56
		}
		text(box{x + 12, noteY, cardW - 24, 17}, notes[i], 9, muted, false, 0)
	}
	y += panelH + 8
	syncText := fmt.Sprintf("Read %s · Synced %s · Waiting %d batches", comma(m.Status.Read), comma(m.Status.Uploaded), m.Status.Pending)
	text(box{margin + 2, y, content - 4, 25}, syncText, 11, muted, false, 0)
	y += 33
	errText := m.Error
	if errText == "" {
		errText = m.Status.ReadError
	}
	if errText == "" {
		errText = m.Status.UploadError
	}
	if errText != "" {
		rect(box{margin, y, content, 43}, 0x282317, 0x51412A, 9)
		text(box{margin + 14, y + 3, content - 28, 37}, errText, 12, amber, false, 0)
		if compact {
			y += 49
		} else {
			y += 57
		}
	}
	tableH := max(50, h-y-49)
	rect(box{margin, y, content, tableH}, surface, stroke, 12)
	text(box{margin + 18, y + 11, content - 210, 29}, "Recent activity", 17, white, true, 0)
	text(box{w - margin - 190, y + 12, 172, 26}, "LOCAL OBSERVATIONS · UTC", 9, muted, true, 2)
	headerY := y + 50
	if compact {
		headerY = y + 43
	}
	line(margin+1, headerY-1, content-2, stroke)
	cols := []int{margin + 18, margin + 130, margin + 290, margin + 450, w - margin - 126}
	widths := []int{100, 148, 148, max(24, content-596), 108}
	headings := []string{"TIME (UTC)", "CHARACTER", "EVENT", "DETAILS", "AMOUNT"}
	for i, name := range headings {
		align := 0
		if i == 4 {
			align = 2
		}
		text(box{cols[i], headerY + 3, widths[i], 24}, name, 9, muted, true, align)
	}
	rowY := headerY + 34
	rowH := 49
	if compact {
		rowY = headerY + 28
		rowH = 44
	}
	s.Rows = max(0, (y+tableH-rowY-10)/rowH)
	s.MaxScroll = max(0, len(m.Status.Recent)-s.Rows)
	offset := min(max(m.Scroll, 0), s.MaxScroll)
	if len(m.Status.Recent) == 0 && s.Rows > 0 {
		text(box{margin + 30, rowY + 10, content - 60, 30}, "Your timeline is ready", 17, white, true, 1)
		text(box{margin + 30, rowY + 43, content - 60, 26}, "New observations will appear here when the collector starts reading.", 12, muted, false, 1)
	}
	for row := 0; row < s.Rows && row+offset < len(m.Status.Recent); row++ {
		e := m.Status.Recent[len(m.Status.Recent)-1-row-offset]
		ry := rowY + row*rowH
		if row%2 == 0 {
			rect(box{margin + 8, ry, content - 16, rowH}, 0x121E30, 0, 5)
		}
		at := e.At
		if len(at) >= 19 {
			at = at[11:19]
		}
		text(box{cols[0], ry + 3, widths[0], 23}, at, 12, white, false, 0)
		if len(e.At) >= 10 {
			text(box{cols[0], ry + 25, widths[0], 16}, e.At[:10], 9, muted, false, 0)
		}
		text(box{cols[1], ry, widths[1], rowH}, e.Observer, 12, white, false, 0)
		label, color := eventLabel(e.Kind)
		text(box{cols[2], ry, widths[2], rowH}, label, 11, color, false, 0)
		text(box{cols[3], ry, widths[3], rowH}, eventDetails(e), 11, muted, false, 0)
		amount := "—"
		if e.Amount != nil {
			unit := " HP"
			if strings.HasPrefix(e.Kind, "capacitor") {
				unit = " GJ"
			}
			amount = comma(*e.Amount) + unit
		}
		if e.Deflected != nil {
			text(box{cols[4], ry + 3, widths[4], 24}, amount, 12, color, true, 2)
			text(box{cols[4], ry + 27, widths[4], 16}, comma(*e.Deflected)+" deflected", 9, muted, false, 2)
		} else {
			text(box{cols[4], ry, widths[4], rowH}, amount, 12, color, true, 2)
		}
	}
	if s.MaxScroll > 0 && s.Rows > 0 {
		trackH := s.Rows * rowH
		thumbH := max(22, trackH*s.Rows/len(m.Status.Recent))
		thumbY := rowY + (trackH-thumbH)*offset/max(1, s.MaxScroll)
		rect(box{w - margin - 6, rowY, 3, trackH}, 0x1B2A40, 0, 1)
		rect(box{w - margin - 6, thumbY, 3, thumbH}, 0x48627F, 0, 1)
	}
	current := m.Status.Current
	if current == "" {
		current = "Waiting for a log file"
	}
	text(box{margin, h - 34, content - 250, 22}, current, 10, muted, false, 0)
	text(box{w - margin - 245, h - 34, 245, 22}, "EVE files remain untouched · "+companionVersion, 10, muted, false, 2)
	return s
}
