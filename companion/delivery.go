package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	b, _ := json.Marshal(state)
	var next Checkpoint
	_ = json.Unmarshal(b, &next)
	return next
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
