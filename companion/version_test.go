package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVersionSentAndUpgradeResponseStopsCollection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(companionVersionHeader) != companionVersion {
			t.Error("missing Companion version")
		}
		w.WriteHeader(http.StatusUpgradeRequired)
		io.WriteString(w, `{"status":"upgrade_required","companion_version":"022"}`)
	}))
	defer server.Close()
	c := Config{Site: server.URL, Token: testCollectorToken}
	if e := ready(context.Background(), server.Client(), c); !isUpdateRequired(e) {
		t.Fatal(e)
	}
	if e := send(context.Background(), server.Client(), c, Upload{Path: "/collector/combat-events", Body: []byte("test"), Count: 1}); !isUpdateRequired(e) {
		t.Fatal(e)
	}
	var value interface{}
	if e := ssoJSON(context.Background(), server.URL, "/collector/auth/start", "", map[string]string{}, &value); !isUpdateRequired(e) {
		t.Fatal(e)
	}
	folder := filepath.Join(t.TempDir(), "Gamelogs")
	os.MkdirAll(folder, 0700)
	file := filepath.Join(folder, "20261205_190000_1.txt")
	original := []byte("Listener: Pilot\n[ 2026.12.05 19:00:00 ] (combat) 10 to Target - Gun\n")
	os.WriteFile(file, original, 0600)
	root := t.TempDir()
	queued := filepath.Join(root, "keep-existing-queue")
	os.WriteFile(queued, []byte("keep"), 0600)
	r := newReader(root)
	if e := r.start(Config{Site: server.URL, Token: testCollectorToken, Folder: folder, ImportExisting: true}); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !r.snapshot().UpdateRequired && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	r.stop()
	status := r.snapshot()
	if !status.UpdateRequired || status.Read != 0 || status.Uploaded != 0 {
		t.Fatal(status)
	}
	raw, _ := os.ReadFile(file)
	if string(raw) != string(original) {
		t.Fatal("game log changed")
	}
	raw, _ = os.ReadFile(queued)
	if string(raw) != "keep" {
		t.Fatal("queue changed")
	}
}
func TestUpgradeButtonVisibleBeforeLoginAndDuringCollection(t *testing.T) {
	for _, running := range []bool{false, true} {
		m := sampleScreen()
		m.SSORequired = true
		m.Status.Running = running
		m.SSO.UpdateRequired = !running
		m.Status.UpdateRequired = running
		found := false
		for _, hit := range buildScreen(m).Hits {
			if hit.ID == "companion_update" && hit.Enabled {
				found = true
			}
			if hit.ID == "sso_connect" {
				t.Fatal("login shown instead of upgrade")
			}
		}
		if !found {
			t.Fatal("missing update button", running)
		}
	}
}
