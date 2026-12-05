package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type ReplayRequest struct {
	ID          int64  `json:"id"`
	CharacterID int64  `json:"character_id"`
	From        string `json:"date_from"`
	To          string `json:"date_to"`
}

func upgradeHistoryPolicy(state *Checkpoint, includeHistory bool) bool {
	if !includeHistory || state.RawPolicy >= 2 {
		return false
	}
	state.Positions = map[string]Position{}
	state.Windows = map[string][]Event{}
	state.RawPolicy = 2
	return true
}

func (r ReplayRequest) contains(e RawEvent) bool {
	if r.CharacterID > 0 && r.CharacterID != e.CharacterID {
		return false
	}
	// Requests are UTC RFC3339; compare instants, never file timestamps.
	at, a := time.Parse(time.RFC3339, e.At)
	from, b := time.Parse(time.RFC3339, r.From)
	to, c := time.Parse(time.RFC3339, r.To)
	return a == nil && b == nil && c == nil && !at.Before(from) && !at.After(to)
}
func keepRaw(e RawEvent, now time.Time, requests []ReplayRequest) bool {
	at, err := time.Parse(time.RFC3339, e.At)
	if err != nil {
		return false
	}
	if !at.Before(now.Add(-7 * 24 * time.Hour)) {
		return true
	}
	for _, r := range requests {
		if r.contains(e) {
			return true
		}
	}
	switch e.Kind {
	case "damage_in", "damage_out", "shield_in", "shield_out", "armor_in", "armor_out", "hull_out", "capacitor_in", "capacitor_out":
		return true
	}
	return false
}
func allowedObserver(id int64, name string, allowed map[int64]string) bool {
	if allowed == nil {
		return true
	}
	return allowed[id] != "" && strings.EqualFold(allowed[id], name)
}
func rawToSend(events []RawEvent, now time.Time, requests []ReplayRequest, allowed ...map[int64]string) []RawEvent {
	kept := make([]RawEvent, 0, len(events))
	for _, e := range events {
		if keepRaw(e, now, requests) && (len(allowed) == 0 || allowedObserver(e.CharacterID, e.Observer, allowed[0])) {
			kept = append(kept, e)
		}
	}
	return kept
}
func filterQueued(u *Upload, now time.Time, requests []ReplayRequest, allowed ...map[int64]string) error {
	decoder := json.NewDecoder(bytes.NewReader(u.Body))
	var kept []RawEvent
	count := 0
	for {
		var event RawEvent
		err := decoder.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		count++
		if keepRaw(event, now, requests) && (len(allowed) == 0 || allowedObserver(event.CharacterID, event.Observer, allowed[0])) {
			kept = append(kept, event)
		}
	}
	if count != len(kept) {
		u.Body = encodeRaw(kept)
		u.Count = len(kept)
	}
	return nil
}

func replayPending(c Config, paths []string, state Checkpoint, requests []ReplayRequest) (*Pending, error) {
	for _, request := range requests {
		if _, e := time.Parse(time.RFC3339, request.From); e != nil {
			return nil, fmt.Errorf("invalid requested start")
		}
		end, e := time.Parse(time.RFC3339, request.To)
		if e != nil {
			return nil, fmt.Errorf("invalid requested end")
		}
		id := fmt.Sprint(request.ID)
		for _, path := range paths {
			// A session cannot start after the requested period. It may start before
			// it and continue across midnight, so there is deliberately no lower file-date bound.
			if date := fileDate(path); date > end.Format("2006-01-02") {
				continue
			}
			key := filepath.Base(path)
			var pos Position
			var ok bool
			if state.Replays != nil {
				pos, ok = state.Replays[id][key]
			}
			info, e := os.Stat(path)
			if e != nil {
				return nil, e
			}
			if ok && pos.Offset == info.Size() {
				continue
			}
			if !ok {
				pos, e = metadata(path)
				if e != nil {
					return nil, e
				}
			}
			if request.CharacterID > 0 && pos.CharacterID != request.CharacterID {
				continue
			}
			if !allowedObserver(pos.CharacterID, pos.Listener, c.Allowed) {
				continue
			}
			if c.Selection != nil && !c.Selection.acceptsCharacter(characterKey(pos)) {
				continue
			}
			next, events, e := readChunk(path, pos)
			if e != nil {
				return nil, e
			}
			if next.Offset == pos.Offset {
				continue
			}
			future := copyCheckpoint(state)
			if future.Replays == nil {
				future.Replays = map[string]map[string]Position{}
			}
			if future.Replays[id] == nil {
				future.Replays[id] = map[string]Position{}
			}
			future.Replays[id][key] = next
			kept := []RawEvent{}
			for _, event := range events {
				if request.contains(event) {
					kept = append(kept, event)
				}
			}
			future.Uploaded += int64(len(kept))
			uploads := []Upload{}
			for i := 0; i < len(kept); {
				end := i + 100
				if end > len(kept) {
					end = len(kept)
				}
				body := encodeRaw(kept[i:end])
				for len(body) > 8*1024*1024 && end > i+1 {
					end = i + (end-i)/2
					body = encodeRaw(kept[i:end])
				}
				if len(body) > 8*1024*1024 {
					return nil, fmt.Errorf("un événement dépasse la taille de transport autorisée")
				}
				uploads = append(uploads, Upload{"/collector/combat-events", body, end - i})
				i = end
			}
			return &Pending{Next: future, Uploads: uploads}, nil
		}
	}
	return nil, nil
}

func windowIsNewer(windows map[string][]Event, e Event) bool {
	for _, v := range windows[fmt.Sprintf("%d:%s", e.CharacterID, e.Observer)] {
		if v.At > e.At {
			return true
		}
	}
	return false
}

// Read the tail of this session and any preceding session overlapping the
// 30-minute window. All handles use the same read-only EVE log opener.
func tailContext(path string, end int64, start, before time.Time) ([]Event, time.Time, error) {
	p, err := metadata(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	f, err := openLog(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	if end < 0 {
		info, e := f.Stat()
		if e != nil {
			return nil, time.Time{}, e
		}
		end = info.Size()
	}
	size := int64(64 * 1024)
	for {
		offset := end - size
		if offset < 0 {
			offset = 0
		}
		if p.Encoding != "utf8" {
			offset -= offset % 2
		}
		data := make([]byte, end-offset)
		n, e := f.ReadAt(data, offset)
		if e != nil && e != io.EOF {
			return nil, time.Time{}, e
		}
		data = data[:n]
		delimiter := []byte{10}
		if p.Encoding == "utf16le" {
			delimiter = []byte{10, 0}
		}
		if p.Encoding == "utf16be" {
			delimiter = []byte{0, 10}
		}
		consumed := int64(0)
		if offset > 0 {
			i := bytes.Index(data, delimiter)
			if i < 0 {
				if offset == 0 {
					return nil, time.Time{}, nil
				}
				size *= 2
				continue
			}
			step := i + len(delimiter)
			data = data[step:]
			consumed += int64(step)
		}
		type record struct {
			raw    string
			offset int64
		}
		records := []record{}
		for len(data) > 0 {
			i := bytes.Index(data, delimiter)
			if i < 0 {
				break
			}
			raw := strings.TrimRight(decode(data[:i], p.Encoding), "\r")
			if lineRE.MatchString(raw) {
				records = append(records, record{raw, offset + consumed})
			} else if len(records) > 0 {
				records[len(records)-1].raw += "\n" + raw
			}
			step := i + len(delimiter)
			consumed += int64(step)
			data = data[step:]
		}
		result := []Event{}
		var first, last time.Time
		for _, r := range records {
			event, ok := rawEvent(r.raw, path, r.offset, p)
			if !ok {
				continue
			}
			at, e := time.Parse(time.RFC3339, event.At)
			if e != nil {
				continue
			}
			if first.IsZero() || at.Before(first) {
				first = at
			}
			if at.After(last) {
				last = at
			}
			if !at.Before(start) && at.Before(before) && summaryRelevant(event.Event) {
				result = append(result, event.Event)
			}
		}
		if offset == 0 || (!first.IsZero() && !first.After(start)) {
			return result, last, nil
		}
		size *= 2
	}
}
func previousContext(paths []string, path string, p Position, first Event) ([]Event, error) {
	before, e := time.Parse(time.RFC3339, first.At)
	if e != nil {
		return nil, e
	}
	start := before.Add(-30 * time.Minute)
	result, _, e := tailContext(path, p.Offset, start, before)
	if e != nil {
		return nil, e
	}
	for _, older := range paths {
		if filepath.Base(older) >= filepath.Base(path) {
			continue
		}
		meta, e := metadata(older)
		if e != nil {
			return nil, e
		}
		if characterKey(meta) != characterKey(p) {
			continue
		}
		events, last, e := tailContext(older, -1, start, before)
		if e != nil {
			return nil, e
		}
		result = append(result, events...)
		if !last.IsZero() && last.Before(start) {
			break
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].At < result[j].At })
	return result, nil
}
