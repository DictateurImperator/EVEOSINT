package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testCollectorToken = "evc_" + strings.Repeat("A", 43)

func TestSSORequiredAndRestoredWithoutSecretInSettings(t *testing.T) {
	root := t.TempDir()
	d := newDesktop(newReader(root), root, "http://127.0.0.1:1234")
	if d.token != "" {
		t.Fatal("embedded test token still used")
	}
	if d.start(t.TempDir(), false) == nil {
		t.Fatal("unauthenticated start allowed")
	}
	cred := SSOCredential{Token: testCollectorToken, Characters: []SSOCharacter{{ID: 123, Name: "Pilot"}}}
	raw, _ := json.Marshal(cred)
	raw, _ = protectCredential(raw)
	os.WriteFile(filepath.Join(root, "sso-session.bin"), raw, 0600)
	restored := newDesktop(newReader(root), root, d.site)
	if restored.token != testCollectorToken || len(restored.authorized) != 1 {
		t.Fatal("session not restored")
	}
	if e := restored.persist(); e != nil {
		t.Fatal(e)
	}
	raw, _ = os.ReadFile(filepath.Join(root, "settings.json"))
	if strings.Contains(string(raw), testCollectorToken) {
		t.Fatal("session leaked into settings")
	}
	restored.disconnectSSO()
	if newDesktop(newReader(root), root, d.site).token != "" {
		t.Fatal("disconnect not persisted")
	}
}
