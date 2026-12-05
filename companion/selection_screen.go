package main

import (
	"fmt"
)

func drawSelection(s *scene, m screenModel, y int) {
	rect := func(b box, fill, border uint32, r int) {
		s.Draw = append(s.Draw, paint{Kind: "rect", Box: b, Color: fill, Border: border, Radius: r})
	}
	text := func(b box, label string, size int, color uint32, bold bool, align int) {
		s.Draw = append(s.Draw, paint{Kind: "text", Box: b, Text: label, Size: size, Color: color, Bold: bold, Align: align})
	}
	button := func(id, label string, b box, enabled bool) {
		fill, edge, fg := surface2, stroke, white
		if m.Hover == id && enabled {
			fill = 0x1E3150
			edge = blue
		}
		if !enabled {
			fg = muted
		}
		rect(b, fill, edge, 8)
		if m.Focus == id && enabled {
			rect(box{b.X - 2, b.Y - 2, b.W + 4, b.H + 4}, 0, blue, 10)
		}
		text(box{b.X + 10, b.Y, b.W - 20, b.H}, label, 12, fg, false, 1)
		s.Hits = append(s.Hits, hit{id, b, enabled})
	}
	enabled := !m.Status.Running && !m.Scanning && !m.Busy && !m.Closing
	margin := 28
	w := m.Width
	content := w - margin*2
	bottom := m.Height - 48
	rect(box{margin, y, content, max(220, bottom-y)}, surface, stroke, 12)
	text(box{margin + 20, y + 13, content - 270, 30}, "Choose what to send", 20, white, true, 0)
	scopeLabel := fmt.Sprintf("Live · %d characters", m.SelectedCharacters)
	if m.Choices.IncludeHistory {
		scopeLabel = fmt.Sprintf("%s files · %d characters", comma(int64(m.SelectedFiles)), m.SelectedCharacters)
	}
	text(box{w - margin - 260, y + 15, 240, 26}, scopeLabel, 12, cyan, true, 2)
	text(box{margin + 20, y + 47, content - 40, 20}, "Nothing is sent until you click Start. Your choices are remembered on this device.", 12, muted, false, 0)
	historyColor := surface2
	if m.Choices.IncludeHistory {
		historyColor = 0x2573DD
	}
	rect(box{margin + 20, y + 83, 17, 17}, historyColor, stroke, 4)
	if m.Choices.IncludeHistory {
		text(box{margin + 20, y + 81, 17, 20}, "✓", 13, white, true, 1)
	}
	text(box{margin + 49, y + 75, content - 80, 33}, "Inclure l’historique", 13, white, true, 0)
	s.Hits = append(s.Hits, hit{"include_history", box{margin + 18, y + 75, content - 36, 34}, enabled})
	text(box{margin + 20, y + 113, content - 40, 20}, "Live: uploads every hour · death summaries immediately · full events for 7 days.", 11, muted, false, 0)
	if m.Choices.IncludeHistory {
		text(box{margin + 20, y + 136, content - 40, 20}, "Existing logs, including old, will also be imported.", 11, cyan, false, 0)
	}
	rowY := y + 172
	checked := m.Choices.All
	boxColor := surface2
	if checked {
		boxColor = 0x2573DD
	}
	rect(box{margin + 20, rowY + 8, 17, 17}, boxColor, stroke, 4)
	if checked {
		text(box{margin + 20, rowY + 6, 17, 20}, "✓", 13, white, true, 1)
	}
	text(box{margin + 49, rowY, 270, 32}, "All authenticated characters", 13, white, true, 0)
	s.Hits = append(s.Hits, hit{"all_characters", box{margin + 18, rowY, 295, 33}, enabled})
	button("refresh_catalog", "Refresh list", box{w - margin - 128, rowY, 108, 32}, enabled)
	listY := rowY + 45
	if m.Scanning {
		text(box{margin + 20, listY, content - 40, 50}, "Reading log headers…", 15, muted, false, 1)
	} else if len(m.Catalog.Characters) == 0 {
		emptyText := "No character logs found"
		if m.SSORequired {
			emptyText = "Add your EVE characters to show their logs"
		}
		text(box{margin + 20, listY, content - 40, 45}, emptyText, 16, white, true, 1)
		text(box{margin + 20, listY + 43, content - 40, 24}, "Choose your EVE Gamelogs folder, then refresh the list.", 12, muted, false, 1)
	}
	columns := 2
	if w < 1050 {
		columns = 1
	}
	rowH := 59
	s.CharacterRows = max(1, (bottom-listY-42)/rowH)
	perPage := s.CharacterRows * columns
	s.MaxCharacterScroll = max(0, len(m.Catalog.Characters)-perPage)
	start := min(max(0, m.CharacterScroll), s.MaxCharacterScroll)
	cellW := (content - 40 - 12*(columns-1)) / columns
	for visible := 0; visible < perPage && start+visible < len(m.Catalog.Characters); visible++ {
		ch := m.Catalog.Characters[start+visible]
		selected := m.Choices.acceptsCharacter(ch.Key)
		x := margin + 20 + (visible%columns)*(cellW+12)
		ry := listY + (visible/columns)*rowH
		fill, edge := surface2, stroke
		if selected {
			fill = 0x14263D
			edge = 0x2C4D71
		}
		if m.Hover == "character:"+ch.Key {
			edge = blue
		}
		rect(box{x, ry, cellW, 51}, fill, edge, 8)
		c := box{x + 12, ry + 17, 16, 16}
		cb := surface
		if selected {
			cb = 0x2573DD
		}
		rect(c, cb, stroke, 4)
		if selected {
			text(box{c.X, c.Y - 2, 16, 20}, "✓", 13, white, true, 1)
		}
		text(box{x + 40, ry + 5, cellW - 52, 22}, ch.Name, 13, white, true, 0)
		text(box{x + 40, ry + 27, cellW - 52, 17}, fmt.Sprintf("%d files · %s → %s", ch.Files, ch.First, ch.Last), 10, muted, false, 0)
		s.Hits = append(s.Hits, hit{"character:" + ch.Key, box{x, ry, cellW, 51}, enabled})
	}
	hint := "Select your characters, then click Start."
	if err := m.Choices.valid(); err != nil {
		hint = err.Error()
	}
	if m.Error != "" {
		hint = m.Error
	}
	color := muted
	if m.Error != "" || m.Choices.valid() != nil {
		color = amber
	}
	text(box{margin + 20, bottom - 31, content - 40, 22}, hint, 11, color, false, 0)
	text(box{margin, m.Height - 34, content - 270, 22}, "Preview only · no data is being sent", 10, muted, false, 0)
	text(box{w - margin - 260, m.Height - 34, 260, 22}, "EVE files remain untouched · 019", 10, muted, false, 2)
}
func toggleCharacter(s Selection, key string, chars []CharacterChoice) Selection {
	selected := s.acceptsCharacter(key)
	if s.All {
		s.All = false
		s.Characters = nil
		for _, ch := range chars {
			if ch.Key != key {
				s.Characters = append(s.Characters, ch.Key)
			}
		}
		return s
	}
	result := []string{}
	for _, id := range s.Characters {
		if id != key {
			result = append(result, id)
		}
	}
	if !selected {
		result = append(result, key)
	}
	s.Characters = result
	return s
}
