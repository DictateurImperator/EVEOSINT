package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

func TestDeathSummaryWindowAndDirections(t *testing.T) {
	window := map[string][]Event{}
	lines := []string{
		"[ 2026.05.03 17:00:00 ] (combat) 999 remote shield boosted by Basilisk [A] [C] [Too early] - - Rep",
		"[ 2026.05.03 18:00:00 ] (combat) 100 remote shield boosted by Basilisk [A] [C] [Logi A] - - Rep",
		"[ 2026.05.03 18:01:00 ] (combat) 200 remote armor repaired by Guardian [A] [C] [Logi B] - - Rep",
		"[ 2026.05.03 18:02:00 ] (combat) 50 remote shield boosted by Basilisk [A] [C] [Logi A] - - Rep",
		"[ 2026.05.03 18:03:00 ] (combat) 900 remote hull repaired by Ship [A] [C] [Ignored] - - Rep",
		"[ 2026.05.03 18:04:00 ] (combat) 30 to Target[C](Ship) - Gun - Hits",
		"[ 2026.05.03 18:05:00 ] (combat) 15 remote hull repaired to Ship [A] [C] [Friend] - - Rep",
		"[ 2026.05.03 18:06:00 ] (combat) 7 remote capacitor transmitted to Ship [A] [C] [Friend] - - Cap",
		"[ 2026.05.03 18:18:07 ] (notify) Ship is out of control",
	}
	var summary *DeathSummary
	for i, line := range lines {
		e, ok := rawEvent(line, "20260503_175110_1.txt", int64(i), Position{Listener: "Pilot", CharacterID: 1})
		if !ok {
			t.Fatal(line)
		}
		if s := updateWindow(window, e.Event); s != nil {
			summary = s
		}
	}
	if summary == nil || len(summary.Healing) != 2 || summary.Healing[0].HP != 200 || summary.Healing[1].HP != 150 || summary.Emitted.Damage != 30 || summary.Emitted.Healing != 15 || summary.Emitted.Capacitor != 7 {
		t.Fatalf("%+v", summary)
	}
}
func TestRawAllCategoriesUTFAndContinuations(t *testing.T) {
	for _, encoding := range []string{"utf8", "utf16le", "utf16be"} {
		t.Run(encoding, func(t *testing.T) {
			folder := t.TempDir()
			path := filepath.Join(folder, "20260503_175110_1.txt")
			text := "Listener: Pilot\n[ 2026.05.03 18:00:00 ] (question) <b>Original</b> message\ncontinuation\n[ 2026.05.03 18:01:00 ] (hint) second message\n"
			data := []byte(text)
			if encoding != "utf8" {
				u := utf16.Encode([]rune(text))
				data = make([]byte, 2+len(u)*2)
				if encoding == "utf16le" {
					copy(data, []byte{255, 254})
				} else {
					copy(data, []byte{254, 255})
				}
				for i, v := range u {
					if encoding == "utf16le" {
						binary.LittleEndian.PutUint16(data[2+i*2:], v)
					} else {
						binary.BigEndian.PutUint16(data[2+i*2:], v)
					}
				}
			}
			if e := os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
			p, e := metadata(path)
			if e != nil {
				t.Fatal(e)
			}
			p, events, e := readChunk(path, p)
			if e != nil || len(events) != 2 || events[0].Category != "question" || events[0].Kind != "other" || !strings.Contains(events[0].Raw, "<b>Original</b> message\ncontinuation") || p.Offset != int64(len(data)) {
				t.Fatal(p, events, e)
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(data, after) {
				t.Fatal("game file changed")
			}
		})
	}
}
func TestOnlyGamelogsAndOldNewestFirst(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	for _, sub := range []string{"old", "Chatlogs", "other"} {
		os.MkdirAll(filepath.Join(folder, sub), 0700)
	}
	for _, name := range []string{"20261103_000000_1.txt", "old/20260503_000000_1.txt", "Chatlogs/20260101_000000_1.txt", "other/20260101_000000_1.txt", "private.txt"} {
		os.WriteFile(filepath.Join(folder, name), []byte("test"), 0600)
	}
	paths, e := txtFiles(folder)
	if e != nil || len(paths) != 2 || strings.Contains(paths[0], "old") {
		t.Fatal(paths, e)
	}
}
func TestPipelineMaintenanceRetryAndRestart(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	os.MkdirAll(folder, 0700)
	root := t.TempDir()
	os.WriteFile(filepath.Join(folder, "20260503_175110_1.txt"), []byte("Listener: Pilot\n[ 2026.05.03 18:00:00 ] (combat) 150 remote shield boosted by Basilisk [A] [C] [Logi] - - Rep\n[ 2026.05.03 18:18:07 ] (notify) Ship is out of control\n"), 0600)
	os.WriteFile(filepath.Join(folder, "20261103_175110_1.txt"), []byte("Listener: Pilot\n[ 2026.11.03 18:00:00 ] (combat) 7 remote shield boosted by Basilisk [A] [C] [Later Logi] - - Rep\n"), 0600)
	var mu sync.Mutex
	paused := true
	firstUpload := true
	ids := map[string]bool{}
	summaries := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/collector/status" {
			if paused {
				w.WriteHeader(503)
				return
			}
			io.WriteString(w, `{"version":2,"status":"ready"}`)
			return
		}
		if firstUpload {
			firstUpload = false
			paused = true
			w.WriteHeader(503)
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
		h := sha256.Sum256(body)
		if hex.EncodeToString(h[:]) != r.Header.Get("Idempotency-Key") {
			t.Error("hash")
		}
		n := 0
		if r.URL.Path == "/collector/death-summaries" {
			var s DeathSummary
			json.Unmarshal(body, &s)
			if len(s.Healing) != 1 || s.Healing[0].HP != 150 {
				t.Error(s)
			}
			summaries++
			n = 1
		} else {
			for _, line := range bytes.Split(bytes.TrimSpace(body), []byte("\n")) {
				var e RawEvent
				json.Unmarshal(line, &e)
				ids[e.ID] = true
				n++
			}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"version": 2, "batch_id": r.Header.Get("Idempotency-Key"), "accepted": n, "status": "stored"})
	}))
	defer server.Close()
	r := newReader(root)
	c := Config{Folder: folder, Site: server.URL, Token: testCollectorToken, ImportExisting: true}
	if e := r.start(c); e != nil {
		t.Fatal(e)
	}
	time.Sleep(100 * time.Millisecond)
	r.stop()
	if r.snapshot().Read != 0 {
		t.Fatal("read files during maintenance")
	}
	mu.Lock()
	paused = false
	mu.Unlock()
	if e := r.start(c); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(r.snapshot().UploadError, "maintenance") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	r.stop()
	pendingFiles, _ := filepath.Glob(filepath.Join(root, "v2", "*", "pending.json"))
	if len(pendingFiles) != 1 {
		t.Fatal("pending unit not retained")
	}
	body, _ := os.ReadFile(pendingFiles[0])
	var pending Pending
	json.Unmarshal(body, &pending)
	if len(pending.Next.Positions) != 1 || pending.Index != 0 {
		t.Fatal("started another file or advanced unconfirmed progress")
	}
	mu.Lock()
	paused = false
	mu.Unlock()
	r = newReader(root)
	if e := r.start(c); e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(5 * time.Second)
	for r.snapshot().Uploaded < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	r.stop()
	mu.Lock()
	if len(ids) != 2 || summaries != 1 {
		t.Fatal(len(ids), summaries)
	}
	mu.Unlock()
	if e := r.start(c); e != nil {
		t.Fatal(e)
	}
	time.Sleep(100 * time.Millisecond)
	r.stop()
	mu.Lock()
	defer mu.Unlock()
	if len(ids) != 2 || summaries != 1 {
		t.Fatal("restart resubmitted committed progress")
	}
}
func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitRetry(ctx, time.Second) {
		t.Fatal("cancel ignored")
	}
}
