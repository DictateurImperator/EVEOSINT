package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func writeSelectionFixture(t *testing.T, root string) {
	t.Helper()
	os.MkdirAll(filepath.Join(root, "old"), 0700)
	files := map[string]string{
		"old/20260503_230000_1.txt": "Listener: Alpha\n[ 2026.05.03 23:59:59 ] (hint) First day\n[ 2026.05.04 00:00:01 ] (hint) Same session after midnight\n",
		"old/20260503_230001_2.txt": "Listener: Beta\n[ 2026.05.03 23:59:59 ] (hint) Other character\n",
		"20261125_193000_1.txt":     "Listener: Alpha\n[ 2026.11.25 19:30:00 ] (hint) Another date\n",
	}
	for name, data := range files {
		if e := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
}
func TestCatalogSettingsAndSessionDates(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	writeSelectionFixture(t, folder)
	// Modification time deliberately differs; the original file name determines the session date.
	changed := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	os.Chtimes(filepath.Join(folder, "old", "20260503_230000_1.txt"), changed, changed)
	catalog, e := scanCatalog(context.Background(), folder)
	if e != nil {
		t.Fatal(e)
	}
	if len(catalog.Characters) != 2 || catalog.First != "2026-05-03" || catalog.Last != "2026-11-25" {
		t.Fatal(catalog)
	}
	root := t.TempDir()
	desktop := newDesktop(newReader(root), root, "http://127.0.0.1:1234")
	desktop.folder = folder
	desktop.token = testCollectorToken
	desktop.authorized = []SSOCharacter{{ID: 1, Name: "Alpha"}, {ID: 2, Name: "Beta"}}
	choices := Selection{Characters: []string{"id:1"}, IncludeHistory: true}
	if e = desktop.setChoices(choices); e != nil {
		t.Fatal(e)
	}
	restored := newDesktop(newReader(root), root, "http://127.0.0.1:1234")
	if restored.choices().canonical() != choices.canonical() || restored.folder != folder {
		t.Fatal("choices not restored")
	}
	if restored.reader.snapshot().Running {
		t.Fatal("started without an explicit start")
	}
	if files, chars := catalog.matching(choices); files != 2 || chars != 1 {
		t.Fatal(files, chars)
	}
	if checkpointScope(folder, &choices) == checkpointScope(folder, nil) {
		t.Fatal("selection can accidentally replay an unrestricted pending upload")
	}
}
func TestOnlySelectedCharactersAndSessionFilesAreSent(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	writeSelectionFixture(t, folder)
	root := t.TempDir()
	var mu sync.Mutex
	received := []RawEvent{}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if r.URL.Path == "/collector/status" {
			io.WriteString(w, `{"version":2,"status":"ready","characters":[{"character_id":1,"name":"Alpha"},{"character_id":2,"name":"Beta"}],"replay_requests":[{"id":42,"date_from":"2026-05-03T00:00:00Z","date_to":"2026-11-26T23:59:59Z"}]}`)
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
		sum := sha256.Sum256(body)
		if r.Header.Get("Idempotency-Key") != hex.EncodeToString(sum[:]) {
			t.Error("bad batch id")
		}
		rows := bytes.Split(bytes.TrimSpace(body), []byte("\n"))
		for _, line := range rows {
			var event RawEvent
			if json.Unmarshal(line, &event) != nil {
				t.Error("bad raw event")
			}
			duplicate := false
			for _, saved := range received {
				if saved.ID == event.ID {
					duplicate = true
					break
				}
			}
			if !duplicate {
				received = append(received, event)
			}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"version": 2, "batch_id": r.Header.Get("Idempotency-Key"), "accepted": len(rows), "status": "stored"})
	}))
	defer server.Close()
	desktop := newDesktop(newReader(root), root, server.URL)
	desktop.folder = folder
	desktop.token = testCollectorToken
	desktop.authorized = []SSOCharacter{{ID: 1, Name: "Alpha"}, {ID: 2, Name: "Beta"}}
	selection := Selection{Characters: []string{"id:1"}, IncludeHistory: true}
	desktop.setChoices(selection)
	catalog, e := scanCatalog(context.Background(), folder)
	if e != nil {
		t.Fatal(e)
	}
	if count, _ := catalog.matching(selection); count != 2 {
		t.Fatal(count)
	}
	mu.Lock()
	if calls != 0 {
		t.Fatal("network request before Start")
	}
	mu.Unlock()
	// A pre-existing unrestricted pending upload must remain untouched by this selection.
	legacy := filepath.Join(root, "v2", checkpointScope(folder, nil), "pending.json")
	if e = saveFile(legacy, []byte(`{"old":"unrestricted work must not run"}`)); e != nil {
		t.Fatal(e)
	}
	if e = desktop.start(folder, false); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	for desktop.reader.snapshot().Uploaded < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	desktop.reader.stop()
	mu.Lock()
	if len(received) != 3 {
		t.Fatal("wrong count", len(received))
	}
	for _, e := range received {
		if e.Observer != "Alpha" {
			t.Fatal("unselected character uploaded")
		}
	}
	if received[2].At != "2026-05-04T00:00:01Z" {
		t.Fatal("session was cropped at midnight")
	}
	mu.Unlock()
	if _, e = os.Stat(legacy); e != nil {
		t.Fatal("another selection's pending work was deleted")
	}
	// A character excluded above is still available for a later import.
	desktop.setChoices(Selection{Characters: []string{"id:2"}, IncludeHistory: true})
	if e = desktop.start(folder, false); e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(5 * time.Second)
	for desktop.reader.snapshot().Uploaded < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	desktop.reader.stop()
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 4 || received[3].Observer != "Beta" {
		t.Fatal("excluded file was incorrectly marked completed")
	}
}
func TestStableSummaryAcrossSelectionsAndCalendar(t *testing.T) {
	root := t.TempDir()
	s := DeathSummary{Version: 2, ID: "stable", At: "2026-05-03T18:18:07Z", Emitted: Totals{Damage: 100}}
	first, e := cachedSummary(root, &s)
	if e != nil {
		t.Fatal(e)
	}
	s.Emitted.Damage = 999
	retry, e := cachedSummary(root, &s)
	if e != nil || !bytes.Equal(first, retry) {
		t.Fatal("retry changed a previously prepared summary")
	}
	chars := []CharacterChoice{{Key: "id:1"}, {Key: "id:2"}}
	subset := toggleCharacter(Selection{All: true}, "id:1", chars)
	if subset.All || subset.acceptsCharacter("id:1") || !subset.acceptsCharacter("id:2") {
		t.Fatal(subset)
	}
	if (Selection{}).valid() == nil {
		t.Fatal("empty character selection accepted")
	}

}
func TestSelectionLayout(t *testing.T) {
	for _, size := range [][2]int{{1180, 790}, {960, 650}} {
		m := selectionPreview()
		m.Width, m.Height = size[0], size[1]
		for _, options := range []bool{false, true} {
			scene := buildScreen(m)
			for _, hit := range scene.Hits {
				if hit.Box.X < 0 || hit.Box.Y < 0 || hit.Box.X+hit.Box.W > m.Width || hit.Box.Y+hit.Box.H > m.Height {
					t.Fatal("selection control outside the window", hit, size, options)
				}
			}
			if scene.CharacterRows < 1 {
				t.Fatal("no character choices visible")
			}
		}
	}
}
func selectionPreview() screenModel {
	m := sampleScreen()
	m.Status = Status{Characters: map[string]int64{}}
	m.Setup = true
	m.Choices = Selection{Characters: []string{"id:1", "id:3"}}
	m.Catalog = Catalog{First: "2026-03-30", Last: "2026-11-25", Dates: map[string]bool{"2026-11-03": true, "2026-11-25": true}, Characters: []CharacterChoice{
		{Key: "id:1", Name: "Aster Vale", Files: 124, First: "2026-03-30", Last: "2026-11-25"},
		{Key: "id:2", Name: "Orion Voss", Files: 46, First: "2026-05-13", Last: "2026-11-25"},
		{Key: "id:3", Name: "Yuna Kael", Files: 78, First: "2026-04-14", Last: "2026-11-25"},
	}}
	m.SelectedFiles = 18
	m.SelectedCharacters = 2
	return m
}
func TestWriteSelectionPreview(t *testing.T) {
	path := os.Getenv("EVEOSINT_SELECTION_PREVIEW")
	if path == "" {
		t.Skip("optional visual inspection")
	}
	m := selectionPreview()
	if e := os.WriteFile(path, []byte(screenSVG(buildScreen(m), m.Width, m.Height)), 0600); e != nil {
		t.Fatal(e)
	}
}
