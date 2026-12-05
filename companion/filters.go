package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Selection struct {
	All            bool     `json:"all_characters"`
	Characters     []string `json:"characters"`
	IncludeHistory bool     `json:"include_history"`
}
type CharacterChoice struct {
	Key, Name   string
	ID          int64
	Files       int
	First, Last string
}
type CatalogFile struct {
	Path, Date, Character string
	Bytes                 int64
}
type Catalog struct {
	Characters  []CharacterChoice
	Files       []CatalogFile
	Dates       map[string]bool
	First, Last string
	Skipped     int
}

func characterKey(p Position) string {
	if p.CharacterID > 0 {
		return "id:" + strconv.FormatInt(p.CharacterID, 10)
	}
	return "name:" + strings.ToLower(p.Listener)
}
func fileDate(path string) string {
	name := filepath.Base(path)
	if len(name) < 8 {
		return ""
	}
	t, e := time.Parse("20060102", name[:8])
	if e != nil {
		return ""
	}
	return t.Format("2006-01-02")
}
func (s Selection) valid() error {
	if !s.All && len(s.Characters) == 0 {
		return fmt.Errorf("Select at least one character")
	}
	return nil
}
func (s Selection) acceptsCharacter(key string) bool {
	if s.All {
		return true
	}
	for _, id := range s.Characters {
		if id == key {
			return true
		}
	}
	return false
}
func (s Selection) canonical() string {
	copy := s
	copy.Characters = append([]string{}, s.Characters...)
	sort.Strings(copy.Characters)
	if copy.All {
		copy.Characters = nil
	}
	b, _ := json.Marshal(copy)
	return string(b)
}
func (c Catalog) matching(s Selection) (int, int) {
	count := 0
	chars := map[string]bool{}
	for _, f := range c.Files {
		if s.acceptsCharacter(f.Character) {
			count++
			chars[f.Character] = true
		}
	}
	return count, len(chars)
}
func scanCatalog(ctx context.Context, folder string) (Catalog, error) {
	c := Catalog{Dates: map[string]bool{}}
	paths, e := txtFiles(folder)
	if e != nil {
		return c, e
	}
	chars := map[string]*CharacterChoice{}
	for _, path := range paths {
		if ctx.Err() != nil {
			return c, ctx.Err()
		}
		date := fileDate(path)
		if date == "" {
			c.Skipped++
			continue
		}
		p, e := metadata(path)
		if e != nil || p.Listener == "" {
			c.Skipped++
			continue
		}
		st, e := os.Stat(path)
		if e != nil {
			c.Skipped++
			continue
		}
		key := characterKey(p)
		ch := chars[key]
		if ch == nil {
			ch = &CharacterChoice{Key: key, Name: p.Listener, ID: p.CharacterID, First: date, Last: date}
			chars[key] = ch
		}
		ch.Files++
		if date < ch.First {
			ch.First = date
		}
		if date > ch.Last {
			ch.Last = date
		}
		c.Files = append(c.Files, CatalogFile{path, date, key, st.Size()})
		c.Dates[date] = true
		if c.First == "" || date < c.First {
			c.First = date
		}
		if date > c.Last {
			c.Last = date
		}
	}
	for _, ch := range chars {
		c.Characters = append(c.Characters, *ch)
	}
	sort.Slice(c.Characters, func(i, j int) bool {
		return strings.ToLower(c.Characters[i].Name) < strings.ToLower(c.Characters[j].Name)
	})
	return c, nil
}
func checkpointScope(folder string, selection *Selection) string {
	s := Selection{All: true, IncludeHistory: true}
	if selection != nil {
		s = *selection
	}
	key := folder + "\x00history-choice-v2\x00" + s.canonical()
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:12])
}
func cachedSummary(root string, s *DeathSummary) ([]byte, error) {
	// A retried observation always retains the same summary payload, including
	// when the user changes an overlapping file selection later.
	path := filepath.Join(root, "v2", "summary-cache", s.ID+".json")
	if b, e := os.ReadFile(path); e == nil {
		var saved DeathSummary
		if json.Unmarshal(b, &saved) != nil || saved.ID != s.ID || saved.Version != 2 {
			return nil, fmt.Errorf("Saved death summary is unreadable")
		}
		if len(s.Capacitor) > 0 {
			merged := map[string]Battery{}
			for _, v := range saved.Capacitor {
				merged[strings.ToLower(v.Name)] = v
			}
			for _, v := range s.Capacitor {
				key := strings.ToLower(v.Name)
				if v.GJ > merged[key].GJ {
					merged[key] = v
				}
			}
			saved.Capacitor = nil
			for _, v := range merged {
				saved.Capacitor = append(saved.Capacitor, v)
			}
			sort.Slice(saved.Capacitor, func(i, j int) bool {
				return strings.ToLower(saved.Capacitor[i].Name) < strings.ToLower(saved.Capacitor[j].Name)
			})
			b, e = json.Marshal(saved)
			if e != nil {
				return nil, e
			}
			return b, saveFile(path, b)
		}
		return b, nil
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	b, e := json.Marshal(s)
	if e != nil {
		return nil, e
	}
	return b, saveFile(path, b)
}
