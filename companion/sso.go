package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type SSOCharacter struct {
	ID   int64  `json:"character_id"`
	Name string `json:"name"`
}
type SSOCredential struct {
	Token      string         `json:"token"`
	Characters []SSOCharacter `json:"characters"`
}
type SSOView struct {
	UpdateRequired  bool
	Connected, Busy bool
	Message         string
	Characters      []SSOCharacter
}

func ssoJSON(ctx context.Context, site, path, token string, body interface{}, dest interface{}) error {
	if e := validSite(site); e != nil {
		return e
	}
	method := "GET"
	var input io.Reader
	if body != nil {
		method = "POST"
		raw, e := json.Marshal(body)
		if e != nil {
			return e
		}
		input = bytes.NewReader(raw)
	}
	req, e := http.NewRequestWithContext(ctx, method, site+path, input)
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "EVEOSINT-Companion/"+companionVersion)
	req.Header.Set(companionVersionHeader, companionVersion)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	response, e := client.Do(req)
	if e != nil {
		return fmt.Errorf("Cannot reach EVEOSINT")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUpgradeRequired {
		return updateError(response)
	}
	if response.StatusCode != 200 {
		return fmt.Errorf("EVEOSINT HTTP %d", response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1024*1024)).Decode(dest)
}
func (d *Desktop) loadSSO() {
	raw, e := os.ReadFile(filepath.Join(d.root, "sso-session.bin"))
	if e != nil {
		return
	}
	raw, e = unprotectCredential(raw)
	if e != nil {
		return
	}
	var cred SSOCredential
	if json.Unmarshal(raw, &cred) == nil && tokenPattern.MatchString(cred.Token) {
		d.token = cred.Token
		d.authorized = cred.Characters
	}
}
func (d *Desktop) ssoView() SSOView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return SSOView{UpdateRequired: d.updateRequired, Connected: d.token != "", Busy: d.authBusy, Message: d.message, Characters: append([]SSOCharacter{}, d.authorized...)}
}
func (d *Desktop) connectSSO() {
	d.mu.Lock()
	if d.authBusy {
		d.mu.Unlock()
		return
	}
	d.authGeneration++
	generation := d.authGeneration
	d.authBusy = true
	d.message = "Complete the EVE login in your browser."
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	d.authCancel = cancel
	token, site := d.token, d.site
	d.mu.Unlock()
	go func() {
		defer cancel()
		cred, e := deviceLogin(ctx, site, token, openSSOBrowser)
		d.mu.Lock()
		defer d.mu.Unlock()
		if generation != d.authGeneration {
			return
		}
		if e == nil {
			raw, _ := json.Marshal(cred)
			raw, e = protectCredential(raw)
			if e == nil {
				e = saveFile(filepath.Join(d.root, "sso-session.bin"), raw)
			}
		}
		d.updateRequired = isUpdateRequired(e)
		d.authBusy = false
		d.authCancel = nil
		if e != nil {
			d.message = e.Error()
			return
		}
		d.token = cred.Token
		d.authorized = cred.Characters
		d.message = "EVE characters authenticated."
	}()
}
func deviceLogin(ctx context.Context, site, token string, open func(string) error) (SSOCredential, error) {
	empty := SSOCredential{}
	random := make([]byte, 32)
	if _, e := rand.Read(random); e != nil {
		return empty, e
	}
	proof := base64.RawURLEncoding.EncodeToString(random)
	sum := sha256.Sum256([]byte(proof))
	var start struct {
		State string `json:"state"`
		URL   string `json:"authorization_url"`
	}
	if e := ssoJSON(ctx, site, "/collector/auth/start", token, map[string]string{"proof_digest": hex.EncodeToString(sum[:])}, &start); e != nil {
		return empty, e
	}
	parsed, e := url.Parse(start.URL)
	origin, _ := url.Parse(site)
	if e != nil || parsed.Scheme != origin.Scheme || parsed.Host != origin.Host || parsed.User != nil || !strings.HasPrefix(parsed.Path, "/auth/eve/device/start/") {
		return empty, fmt.Errorf("Invalid login address")
	}
	if e = open(start.URL); e != nil {
		return empty, e
	}
	for {
		select {
		case <-ctx.Done():
			return empty, fmt.Errorf("EVE login cancelled or expired")
		case <-time.After(2 * time.Second):
		}
		var result struct {
			Status string `json:"status"`
			SSOCredential
		}
		e = ssoJSON(ctx, site, "/collector/auth/poll", "", map[string]string{"state": start.State, "proof": proof}, &result)
		if e != nil {
			return empty, e
		}
		if result.Status == "pending" {
			continue
		}
		if result.Status != "connected" || !tokenPattern.MatchString(result.Token) {
			return empty, fmt.Errorf("Invalid EVEOSINT session")
		}
		return result.SSOCredential, nil
	}
}
func (d *Desktop) cancelSSO() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.authGeneration++
	if d.authCancel != nil {
		d.authCancel()
	}
	d.authCancel = nil
	d.authBusy = false
}
func (d *Desktop) disconnectSSO() {
	d.reader.stop()
	d.cancelSSO()
	d.mu.Lock()
	token, site := d.token, d.site
	d.token = ""
	d.authorized = nil
	d.message = "Disconnected."
	_ = os.Remove(filepath.Join(d.root, "sso-session.bin"))
	d.mu.Unlock()
	if token != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			var result interface{}
			_ = ssoJSON(ctx, site, "/collector/auth/logout", token, map[string]string{}, &result)
		}()
	}
}

// The selection only exposes characters authenticated with CCP.
func authorizedCatalog(source Catalog, allowed []SSOCharacter) Catalog {
	result := Catalog{Dates: map[string]bool{}}
	keys := map[string]bool{}
	for _, ch := range source.Characters {
		for _, verified := range allowed {
			if ch.ID == verified.ID && strings.EqualFold(ch.Name, verified.Name) {
				result.Characters = append(result.Characters, ch)
				keys[ch.Key] = true
				break
			}
		}
	}
	for _, file := range source.Files {
		if keys[file.Character] {
			result.Files = append(result.Files, file)
			result.Dates[file.Date] = true
			if result.First == "" || file.Date < result.First {
				result.First = file.Date
			}
			if file.Date > result.Last {
				result.Last = file.Date
			}
		}
	}
	return result
}
