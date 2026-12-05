package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHistoryOffByDefaultAndOnlyOneHistoryControl(t *testing.T) {
	root := t.TempDir()
	d := newDesktop(newReader(root), root, productionSite)
	if d.choices().IncludeHistory {
		t.Fatal("history enabled by default")
	}
	// Old saved date ranges must not silently opt the user in.
	os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"folder":"Gamelogs","selection":{"all_characters":true,"from":"2026-01-01","to":"2026-12-31"}}`), 0600)
	if newDesktop(newReader(root), root, productionSite).choices().IncludeHistory {
		t.Fatal("legacy settings enable history")
	}
	m := selectionPreview()
	var history int
	for _, h := range buildScreen(m).Hits {
		if h.ID == "include_history" {
			history++
		}
		if strings.Contains(h.ID, "date") || h.ID == "all_history" || h.ID == "replay" || h.ID == "settings" {
			t.Fatal("old control remains", h.ID)
		}
	}
	if history != 1 {
		t.Fatal("missing history checkbox")
	}
}

func TestHourlyQueueAndConfirmedCleanup(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	state := Checkpoint{Positions: map[string]Position{}, Windows: map[string][]Event{}, Characters: map[string]int64{}, NextUploadAt: now.Add(time.Hour)}
	if e := queueRaw(dir, &state, []byte("first\n"), 1); e != nil {
		t.Fatal(e)
	}
	if e := queueRaw(dir, &state, []byte("second\n"), 1); e != nil {
		t.Fatal(e)
	}
	if p, e := hourlyPending(dir, state, now, time.Hour); e != nil || p != nil {
		t.Fatal("early upload", p, e)
	}
	p, e := hourlyPending(dir, state, now.Add(time.Hour), time.Hour)
	if e != nil || p == nil || !p.Next.FlushRaw || len(p.Next.RawQueue) != 1 || p.Next.Uploaded != 1 {
		t.Fatal(p, e)
	}
	if string(p.Uploads[0].Body) != "first\n" {
		t.Fatal("wrong outbox body")
	}
	next, e := hourlyPending(dir, p.Next, now.Add(time.Hour), time.Hour)
	if e != nil || next == nil || next.Next.FlushRaw || len(next.Next.RawQueue) != 0 || next.Next.Uploaded != 2 {
		t.Fatal(next, e)
	}
	if !next.Next.NextUploadAt.Equal(now.Add(2 * time.Hour)) {
		t.Fatal("wrong next deadline")
	}
	state.FlushRaw = true
	if p, e := hourlyPending(dir, state, now, time.Hour); e != nil || p == nil {
		t.Fatal("death did not bypass timer")
	}
}

func TestLiveSkipsHistoryBuffersContinuouslyAndDeathSendsImmediately(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	os.MkdirAll(filepath.Join(folder, "old"), 0700)
	path := filepath.Join(folder, "20261127_100000_1.txt")
	old := "Listener: Pilot\n[ 2020.01.01 12:00:00 ] (hint) Historical line\n"
	os.WriteFile(path, []byte(old), 0600)
	os.WriteFile(filepath.Join(folder, "old", "20200101_100000_1.txt"), []byte(old), 0600)
	root := t.TempDir()
	var mu sync.Mutex
	raw := []RawEvent{}
	summaries := []DeathSummary{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/collector/status" {
			io.WriteString(w, `{"version":2,"status":"ready"}`)
			return
		}
		gz, e := gzip.NewReader(r.Body)
		if e != nil {
			t.Error(e)
			w.WriteHeader(400)
			return
		}
		body, _ := io.ReadAll(gz)
		gz.Close()
		digest := sha256.Sum256(body)
		id := hex.EncodeToString(digest[:])
		if id != r.Header.Get("Idempotency-Key") {
			t.Error("bad batch hash")
		}
		mu.Lock()
		defer mu.Unlock()
		n := 0
		if r.URL.Path == "/collector/death-summaries" {
			var s DeathSummary
			if e := json.Unmarshal(body, &s); e != nil {
				t.Error(e)
			}
			summaries = append(summaries, s)
			n = 1
		} else {
			for _, line := range bytes.Split(bytes.TrimSpace(body), []byte("\n")) {
				var e RawEvent
				json.Unmarshal(line, &e)
				raw = append(raw, e)
				n++
			}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"version": 2, "status": "stored", "batch_id": id, "accepted": n})
	}))
	defer server.Close()
	r := newReader(root)
	c := Config{Folder: folder, Site: server.URL, Token: testCollectorToken, Selection: &Selection{All: true}}
	if e := r.start(c); e != nil {
		t.Fatal(e)
	}
	wait := func(f func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for !f() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !f() {
			t.Fatal("condition timed out", r.snapshot())
		}
	}
	// The start baseline is persisted without parsing/sending any historical record.
	cp := filepath.Join(root, "v2", checkpointScope(folder, c.Selection), "checkpoint.json")
	wait(func() bool { _, e := os.Stat(cp); return e == nil })
	appendLine := func(message string) {
		t.Helper()
		f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = fmt.Fprintf(f, "[ %s ] %s\n", time.Now().UTC().Format("2006.01.02 15:04:05"), message)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	appendLine("(combat) 150 remote shield boosted by Basilisk [A] [C] [Logi] - - Rep")
	wait(func() bool { return r.snapshot().Read == 1 && r.snapshot().Pending > 0 })
	mu.Lock()
	if len(raw) != 0 || len(summaries) != 0 {
		t.Fatal("uploaded before one hour")
	}
	mu.Unlock()
	// Keep reading while the first batch waits for its hourly deadline.
	appendLine("(combat) 25 to Target[C](Ship) - Gun - Hits")
	wait(func() bool { return r.snapshot().Read == 2 })
	// A restart keeps captured data durable, without importing offline/new historical lines.
	r.stop()
	r = newReader(root)
	if e := r.start(c); e != nil {
		t.Fatal(e)
	}
	wait(func() bool { return r.snapshot().Read == 2 && r.snapshot().Pending > 0 })
	appendLine("(notify) Ship is out of control")
	wait(func() bool { mu.Lock(); defer mu.Unlock(); return len(summaries) == 1 && len(raw) == 3 })
	r.stop()
	mu.Lock()
	defer mu.Unlock()
	for _, event := range raw {
		if strings.Contains(event.Raw, "Historical") {
			t.Fatal("history sent without opt in")
		}
	}
	// Captured healing/damage survives restart and remains in the death window.
	if len(summaries) != 1 || len(summaries[0].Healing) != 1 || summaries[0].Healing[0].HP != 150 || summaries[0].Emitted.Damage != 25 {
		t.Fatal("captured death window was lost", summaries)
	}
	outbox, _ := filepath.Glob(filepath.Join(root, "v2", "*", "outbox", "*.ndjson"))
	if len(outbox) != 0 {
		t.Fatal("acknowledged outbox was not removed", outbox)
	}
}
