package main

import (
	"fmt"
	"sort"
	"strings"
)

func meterCharacters(m screenModel) []string {
	seen := map[string]bool{}
	for name := range m.Status.Characters {
		seen[name] = true
	}
	for name := range m.Status.Meters {
		seen[name] = true
	}
	for _, ch := range m.Catalog.Characters {
		if m.Choices.acceptsCharacter(ch.Key) {
			seen[ch.Name] = true
		}
	}
	names := []string{}
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
func activeMeterCharacter(m screenModel) string {
	names := meterCharacters(m)
	for _, name := range names {
		if name == m.MeterCharacter {
			return name
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}
func nextMeterCharacter(m screenModel, delta int) string {
	names := meterCharacters(m)
	if len(names) == 0 {
		return ""
	}
	current := activeMeterCharacter(m)
	for i, name := range names {
		if name == current {
			return names[(i+delta+len(names))%len(names)]
		}
	}
	return names[0]
}
func meterRate(value float64) string {
	parts := strings.Split(fmt.Sprintf("%.1f", value), ".")
	// Keep the same thousands separator as the rest of the application.
	whole := ""
	for i, c := range parts[0] {
		if i > 0 && (len(parts[0])-i)%3 == 0 {
			whole += ","
		}
		whole += string(c)
	}
	return whole + "." + parts[1]
}
