package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Only references live in the checkpoint; queued event bodies stay in this app's outbox.
type RawBatch struct {
	File  string `json:"file"`
	Count int    `json:"count"`
}

func copyCheckpoint(state Checkpoint) Checkpoint {
	next := state
	next.Positions = copyPositions(state.Positions)
	if state.Windows != nil {
		next.Windows = make(map[string][]Event, len(state.Windows))
		for key, events := range state.Windows {
			copied := append([]Event(nil), events...)
			for i := range copied {
				e := &copied[i]
				if e.Amount != nil {
					value := *e.Amount
					e.Amount = &value
				}
				if e.Deflected != nil {
					value := *e.Deflected
					e.Deflected = &value
				}
				if e.Source != nil {
					value := *e.Source
					e.Source = &value
				}
				if e.Target != nil {
					value := *e.Target
					e.Target = &value
				}
			}
			next.Windows[key] = copied
		}
	}
	if state.Characters != nil {
		next.Characters = make(map[string]int64, len(state.Characters))
		for key, value := range state.Characters {
			next.Characters[key] = value
		}
	}
	next.RawQueue = append([]RawBatch(nil), state.RawQueue...)
	if state.Replays != nil {
		next.Replays = make(map[string]map[string]Position, len(state.Replays))
		for key, positions := range state.Replays {
			next.Replays[key] = copyPositions(positions)
		}
	}
	return next
}

func copyPositions(positions map[string]Position) map[string]Position {
	if positions == nil {
		return nil
	}
	copy := make(map[string]Position, len(positions))
	for key, value := range positions {
		copy[key] = value
	}
	return copy
}
func rawBatchPath(dir, name string) (string, error) {
	if !regexp.MustCompile(`^[a-f0-9]{64}\.ndjson$`).MatchString(name) {
		return "", fmt.Errorf("Invalid local outbox entry")
	}
	return filepath.Join(dir, "outbox", name), nil
}
func queueRaw(dir string, state *Checkpoint, body []byte, count int) error {
	sum := sha256.Sum256(body)
	name := hex.EncodeToString(sum[:]) + ".ndjson"
	path, _ := rawBatchPath(dir, name)
	if e := saveFile(path, body); e != nil {
		return e
	}
	state.RawQueue = append(state.RawQueue, RawBatch{name, count})
	return nil
}
func hourlyPending(dir string, state Checkpoint, now time.Time, interval time.Duration) (*Pending, error) {
	if len(state.RawQueue) == 0 || (!state.FlushRaw && now.Before(state.NextUploadAt)) {
		return nil, nil
	}
	item := state.RawQueue[0]
	path, e := rawBatchPath(dir, item.File)
	if e != nil {
		return nil, e
	}
	body, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	next := copyCheckpoint(state)
	next.RawQueue = next.RawQueue[1:]
	next.Uploaded += int64(item.Count)
	next.FlushRaw = len(next.RawQueue) > 0
	if !next.FlushRaw {
		next.NextUploadAt = now.Add(interval)
	}
	return &Pending{Next: next, Uploads: []Upload{{"/collector/combat-events", body, item.Count}}, Cleanup: []string{item.File}}, nil
}
func liveBaseline(state *Checkpoint, c Config) error {
	// No historical body is parsed. Pin existing sessions to their size when Start was clicked.
	for path, size := range c.InitialFiles {
		pos, e := metadata(path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		pos.Offset = size
		state.Positions[filepath.Base(path)] = pos
	}
	return nil
}
