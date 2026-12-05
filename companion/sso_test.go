package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeviceLoginProofAndCharacterIdentity(t *testing.T) {
	proofDigest := ""
	opened := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			t.Error(e)
			return
		}
		switch r.URL.Path {
		case "/collector/auth/start":
			if r.Header.Get("Authorization") != "Bearer "+testCollectorToken {
				t.Error("existing session not used for Add character")
			}
			proofDigest = body["proof_digest"]
			json.NewEncoder(w).Encode(map[string]string{"state": strings.Repeat("S", 43), "authorization_url": "http://" + r.Host + "/auth/eve/device/start/" + strings.Repeat("S", 43)})
		case "/collector/auth/poll":
			sum := sha256.Sum256([]byte(body["proof"]))
			if hex.EncodeToString(sum[:]) != proofDigest || body["state"] != strings.Repeat("S", 43) || !opened {
				t.Error("device proof lost")
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"status": "connected", "token": testCollectorToken, "characters": []SSOCharacter{{ID: 123, Name: "Pilot"}}})
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cred, e := deviceLogin(ctx, server.URL, testCollectorToken, func(url string) error { opened = true; return nil })
	if e != nil || cred.Token != testCollectorToken || len(cred.Characters) != 1 {
		t.Fatal(cred, e)
	}
}
func TestDeviceLoginRejectsForeignBrowserTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"state": "anything", "authorization_url": "https://evil.invalid/auth/eve/device/start/state"})
	}))
	defer server.Close()
	_, e := deviceLogin(context.Background(), server.URL, "", func(string) error { t.Fatal("opened foreign website"); return nil })
	if e == nil {
		t.Fatal("foreign URL accepted")
	}
}
func TestAuthorizedCatalogDoesNotExposeOtherCharacters(t *testing.T) {
	source := Catalog{Characters: []CharacterChoice{{Key: "id:1", ID: 1, Name: "Alpha"}, {Key: "id:2", ID: 2, Name: "Beta"}}, Files: []CatalogFile{{Character: "id:1", Date: "2026-12-01"}, {Character: "id:2", Date: "2026-12-02"}}}
	filtered := authorizedCatalog(source, []SSOCharacter{{ID: 1, Name: "Alpha"}})
	if len(filtered.Characters) != 1 || len(filtered.Files) != 1 || filtered.Characters[0].ID != 1 {
		t.Fatal(filtered)
	}
	if len(source.Characters) != 2 {
		t.Fatal("changed source catalog")
	}
	if allowedObserver(2, "Beta", map[int64]string{1: "Alpha"}) {
		t.Fatal("unverified observer accepted")
	}
}
func TestSSOControlsAndStartGate(t *testing.T) {
	for _, size := range [][2]int{{960, 650}, {1180, 790}} {
		m := sampleScreen()
		m.Width, m.Height = size[0], size[1]
		m.Status.Running = false
		m.Setup = true
		m.SSORequired = true
		for _, connected := range []bool{false, true} {
			m.SSO.Connected = connected
			m.SelectedFiles = 1
			m.Choices = Selection{All: true}
			s := buildScreen(m)
			for _, h := range s.Hits {
				if h.Box.Y+h.Box.H > m.Height {
					t.Fatal("SSO control outside screen", size, h)
				}
				if h.ID == "toggle" && h.Enabled != connected {
					t.Fatal("SSO Start gate", connected, h)
				}
			}
		}
	}
}
