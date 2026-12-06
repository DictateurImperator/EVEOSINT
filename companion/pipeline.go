package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Checkpoint struct {
	RawPolicy    int                            `json:"raw_policy,omitempty"`
	Positions    map[string]Position            `json:"positions"`
	Windows      map[string][]Event             `json:"windows"`
	Read         int64                          `json:"read"`
	Uploaded     int64                          `json:"uploaded"`
	Characters   map[string]int64               `json:"characters"`
	RawQueue     []RawBatch                     `json:"raw_queue,omitempty"`
	NextUploadAt time.Time                      `json:"next_upload_at"`
	FlushRaw     bool                           `json:"flush_raw,omitempty"`
	Replays      map[string]map[string]Position `json:"replays,omitempty"`
}
type Upload struct {
	Path  string `json:"path"`
	Body  []byte `json:"body"`
	Count int    `json:"count"`
}
type Pending struct {
	Next    Checkpoint `json:"next"`
	Uploads []Upload   `json:"uploads"`
	Index   int        `json:"index"`
	Cleanup []string   `json:"cleanup,omitempty"`
}

func persist(path string, v interface{}) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return saveFile(path, b)
}

var sessionFileRE = regexp.MustCompile(`^\d{8}_\d{6}(_\d+)?\.txt$`)

func txtFiles(folder string) ([]string, error) {
	paths := []string{}
	err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path != folder {
			rel, _ := filepath.Rel(folder, path)
			if !strings.EqualFold(strings.Split(rel, string(filepath.Separator))[0], "old") {
				return filepath.SkipDir
			}
		}
		if entry.Type().IsRegular() && sessionFileRE.MatchString(entry.Name()) {
			paths = append(paths, path)
		}
		return nil
	})
	// Recent sessions first, including archives. Lines within a session stay chronological.
	sort.Slice(paths, func(i, j int) bool {
		a, b := filepath.Base(paths[i]), filepath.Base(paths[j])
		if a != b {
			return a > b
		}
		return paths[i] < paths[j]
	})
	return paths, err
}

func readChunk(path string, p Position) (Position, []RawEvent, error) {
	f, err := openLog(path)
	if err != nil {
		return p, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return p, nil, err
	}
	if p.Encoding == "" || p.Listener == "" || st.Size() < p.Offset {
		p, err = metadata(path)
		if err != nil {
			return p, nil, err
		}
	}
	if p.Listener == "" {
		p.Offset = st.Size()
		return p, nil, nil
	}
	delimiter := []byte{10}
	if p.Encoding == "utf16le" {
		delimiter = []byte{10, 0}
	} else if p.Encoding == "utf16be" {
		delimiter = []byte{0, 10}
	}
	size := 256 * 1024
	for {
		b := make([]byte, size)
		n, e := f.ReadAt(b, p.Offset)
		if e != nil && e != io.EOF {
			return p, nil, e
		}
		b = b[:n]
		eof := e == io.EOF || p.Offset+int64(n) >= st.Size()
		type record struct {
			raw    string
			offset int64
		}
		records := []record{}
		consumed := 0
		partial := false
		for rest := b; len(rest) > 0; {
			idx := bytes.Index(rest, delimiter)
			if idx < 0 {
				partial = true
				break
			}
			if p.Encoding != "utf8" && idx%2 != 0 {
				return p, nil, fmt.Errorf("invalid UTF-16 line")
			}
			raw := strings.TrimRight(decode(rest[:idx], p.Encoding), "\r")
			if lineRE.MatchString(raw) {
				records = append(records, record{raw, p.Offset + int64(consumed)})
			} else if len(records) > 0 {
				records[len(records)-1].raw += "\n" + raw
			}
			step := idx + len(delimiter)
			consumed += step
			rest = rest[step:]
		}
		// Leave the last record for the next chunk if a continuation could follow.
		if (!eof || partial) && len(records) > 0 {
			last := records[len(records)-1]
			consumed = int(last.offset - p.Offset)
			records = records[:len(records)-1]
		}
		if consumed == 0 && n == size {
			size *= 2
			continue
		}
		events := []RawEvent{}
		for _, v := range records {
			if e, ok := rawEvent(v.raw, path, v.offset, p); ok {
				events = append(events, e)
			}
		}
		p.Offset += int64(consumed)
		return p, events, nil
	}
}

func validSite(site string) error {
	u, e := url.Parse(site)
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return fmt.Errorf("site must be an HTTPS origin")
	}
	if u.Scheme == "http" && u.Hostname() == "127.0.0.1" {
		return nil
	}
	if u.Scheme == "https" && (u.Host == "www.eveosint.com" || u.Host == "eveosint.com") {
		return nil
	}
	return fmt.Errorf("invalid site origin")
}
func authorized(ctx context.Context, c Config, method, path string, body io.Reader) (*http.Request, error) {
	req, e := http.NewRequestWithContext(ctx, method, c.Site+path, body)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", "EVEOSINT-Companion/"+companionVersion)
	req.Header.Set(companionVersionHeader, companionVersion)
	return req, nil
}
func ready(ctx context.Context, client *http.Client, c Config) error {
	req, e := authorized(ctx, c, "GET", "/collector/status", nil)
	if e != nil {
		return e
	}
	res, e := client.Do(req)
	if e != nil {
		return fmt.Errorf("site unavailable: %v", e)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUpgradeRequired {
		return updateError(res)
	}
	if res.StatusCode == 503 {
		return fmt.Errorf("maintenance: lecture et envoi suspendus; reprise automatique")
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("site HTTP %d; lecture suspendue", res.StatusCode)
	}
	var status struct {
		Version    int             `json:"version"`
		Status     string          `json:"status"`
		Requests   []ReplayRequest `json:"replay_requests"`
		Characters []SSOCharacter  `json:"characters"`
	}
	if json.NewDecoder(res.Body).Decode(&status) != nil || status.Version != 2 || status.Status != "ready" {
		return fmt.Errorf("le site doit être à jour")
	}
	if c.Allowed != nil {
		for id := range c.Allowed {
			delete(c.Allowed, id)
		}
		for _, ch := range status.Characters {
			if c.Selection == nil || c.Selection.acceptsCharacter("id:"+fmt.Sprint(ch.ID)) {
				c.Allowed[ch.ID] = ch.Name
			}
		}
	}
	if c.Requests != nil {
		*c.Requests = status.Requests
	}
	return nil
}
func send(ctx context.Context, client *http.Client, c Config, u Upload) error {
	sum := sha256.Sum256(u.Body)
	id := hex.EncodeToString(sum[:])
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, e := zw.Write(u.Body); e != nil {
		return e
	}
	if e := zw.Close(); e != nil {
		return e
	}
	req, e := authorized(ctx, c, "POST", u.Path, &compressed)
	if e != nil {
		return e
	}
	req.Header.Set("Idempotency-Key", id)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "application/x-ndjson")
	if u.Path == "/collector/death-summaries" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := client.Do(req)
	if e != nil {
		return fmt.Errorf("site unavailable: %v", e)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUpgradeRequired {
		return updateError(res)
	}
	if res.StatusCode == 503 {
		return fmt.Errorf("maintenance: lecture et envoi suspendus; données conservées")
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("site HTTP %d; données conservées pour réessai", res.StatusCode)
	}
	var ack struct {
		Version  int    `json:"version"`
		ID       string `json:"batch_id"`
		Accepted int    `json:"accepted"`
		Status   string `json:"status"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&ack) != nil || ack.Version != 2 || ack.ID != id || ack.Accepted != u.Count || ack.Status != "stored" {
		return fmt.Errorf("accusé de réception invalide; données conservées")
	}
	return nil
}
func waitRetry(ctx context.Context, delay time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}
func (r *Reader) syncStatus(state Checkpoint, events []RawEvent, pending bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	r.meters.seed(state.Windows, now)
	for _, event := range events {
		r.meters.add(event.Event, now)
	}
	r.status.Read = state.Read
	r.status.Uploaded = state.Uploaded
	r.status.Characters = state.Characters
	r.status.Pending = len(state.RawQueue)
	if pending {
		r.status.Pending++
	}
	for _, e := range events {
		r.status.Recent = append(r.status.Recent, e.Event)
	}
	if len(r.status.Recent) > 100 {
		r.status.Recent = r.status.Recent[len(r.status.Recent)-100:]
	}
}
func (r *Reader) watch(ctx context.Context, c Config) {
	defer r.wg.Done()
	dir := filepath.Join(r.root, "v2", checkpointScope(c.Folder, c.Selection))
	checkpoint, pendingPath := filepath.Join(dir, "checkpoint.json"), filepath.Join(dir, "pending.json")
	state := Checkpoint{Positions: map[string]Position{}, Windows: map[string][]Event{}, Characters: map[string]int64{}}
	if !c.Replay {
		if b, e := os.ReadFile(checkpoint); e == nil {
			if e = json.Unmarshal(b, &state); e != nil {
				r.failRead(e)
				return
			}
		} else if !os.IsNotExist(e) {
			r.failRead(e)
			return
		}
	}
	// Replay is deliberately idempotent; abandon only this prototype's own progress.
	if c.Replay {
		if e := os.Remove(pendingPath); e != nil && !os.IsNotExist(e) {
			r.failRead(e)
			return
		}
	}
	var pending *Pending
	if b, e := os.ReadFile(pendingPath); e == nil {
		pending = &Pending{}
		if e = json.Unmarshal(b, pending); e != nil {
			r.failRead(e)
			return
		}
	} else if !os.IsNotExist(e) {
		r.failRead(e)
		return
	}
	if state.NextUploadAt.IsZero() {
		state.NextUploadAt = c.StartedAt.Add(c.UploadInterval)
	}
	baselineNeeded := !c.ImportExisting
	var requests []ReplayRequest
	c.Requests = &requests
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	initialView := state
	if pending != nil {
		initialView = pending.Next
		initialView.Uploaded = state.Uploaded
	}
	r.syncStatus(initialView, nil, pending != nil)
	for {
		if ctx.Err() != nil {
			return
		}
		if err := ready(ctx, client, c); err != nil {
			r.mu.Lock()
			r.status.UploadError = err.Error()
			r.status.UpdateRequired = isUpdateRequired(err)
			r.mu.Unlock()
			if isUpdateRequired(err) {
				<-ctx.Done()
				return
			}
			if !waitRetry(ctx, 5*time.Second) {
				return
			}
			continue
		}
		r.mu.Lock()
		r.status.UploadError = ""
		r.status.UpdateRequired = false
		r.mu.Unlock()
		if pending != nil {
			failed := false
			for pending.Index < len(pending.Uploads) {
				u := &pending.Uploads[pending.Index]
				if u.Path == "/collector/combat-events" {
					before := u.Count
					if err := filterQueued(u, time.Now().UTC(), requests, c.Allowed); err != nil {
						r.failRead(err)
						return
					}
					pending.Next.Uploaded -= int64(before - u.Count)
					if err := persist(pendingPath, pending); err != nil {
						r.failRead(err)
						return
					}
				}
				if u.Path == "/collector/death-summaries" && c.Allowed != nil {
					var summary DeathSummary
					if json.Unmarshal(u.Body, &summary) != nil || !allowedObserver(summary.CharacterID, summary.CharacterName, c.Allowed) {
						pending.Index++
						continue
					}
				}
				if u.Count == 0 {
					pending.Index++
					continue
				}
				if err := send(ctx, client, c, *u); err != nil {
					r.mu.Lock()
					r.status.UploadError = err.Error()
					r.status.UpdateRequired = isUpdateRequired(err)
					r.mu.Unlock()
					if isUpdateRequired(err) {
						<-ctx.Done()
						return
					}
					failed = true
					break
				}
				pending.Index++
				if err := persist(pendingPath, pending); err != nil {
					r.failRead(err)
					return
				}
			}
			if failed {
				if !waitRetry(ctx, 5*time.Second) {
					return
				}
				continue
			}
			if err := persist(checkpoint, pending.Next); err != nil {
				r.failRead(err)
				return
			}
			state = pending.Next
			for _, name := range pending.Cleanup {
				path, e := rawBatchPath(dir, name)
				if e != nil {
					r.failRead(e)
					return
				}
				if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
					r.failRead(e)
					return
				}
			}
			if err := os.Remove(pendingPath); err != nil {
				r.failRead(err)
				return
			}
			pending = nil
			r.syncStatus(state, nil, false)
			continue
		}
		if baselineNeeded {
			if e := liveBaseline(&state, c); e != nil {
				r.failRead(e)
				return
			}
			if e := persist(checkpoint, state); e != nil {
				r.failRead(e)
				return
			}
			baselineNeeded = false
			r.syncStatus(state, nil, false)
		}
		// After finishing any pending upload, revisit history once for newly
		// retained damage lines. Keep the outbox, replay requests and IDs intact.
		if upgradeHistoryPolicy(&state, c.ImportExisting) {
			if e := persist(checkpoint, state); e != nil {
				r.failRead(e)
				return
			}
		}
		scheduled, e := hourlyPending(dir, state, time.Now().UTC(), c.UploadInterval)
		if e != nil {
			r.failRead(e)
			return
		}
		if scheduled != nil {
			if e = persist(pendingPath, scheduled); e != nil {
				r.failRead(e)
				return
			}
			pending = scheduled
			r.syncStatus(state, nil, true)
			continue
		}
		paths, err := txtFiles(c.Folder)
		if err != nil {
			r.failRead(err)
			return
		}
		changed := false
		for _, path := range paths {
			if ctx.Err() != nil {
				return
			}
			key := filepath.Base(path)
			if !c.ImportExisting && filepath.Dir(path) != filepath.Clean(c.Folder) {
				continue
			}
			pos, ok := state.Positions[key]
			st, err := os.Stat(path)
			if err != nil {
				r.failRead(err)
				return
			}
			if ok && pos.Offset == st.Size() {
				continue
			}
			// No new file is read/queued until the server has confirmed it is accepting writes.
			if err = ready(ctx, client, c); err != nil {
				r.mu.Lock()
				r.status.UploadError = err.Error()
				r.status.UpdateRequired = isUpdateRequired(err)
				r.mu.Unlock()
				if isUpdateRequired(err) {
					<-ctx.Done()
					return
				}
				break
			}
			if !ok {
				pos, err = metadata(path)
				if err != nil {
					r.failRead(err)
					return
				}
			}
			if !allowedObserver(pos.CharacterID, pos.Listener, c.Allowed) {
				continue
			}
			if c.Selection != nil && !c.Selection.acceptsCharacter(characterKey(pos)) {
				continue
			}
			r.mu.Lock()
			r.status.Current = key
			r.mu.Unlock()
			next, events, err := readChunk(path, pos)
			if err != nil {
				r.failRead(err)
				return
			}
			if next.Offset == pos.Offset {
				continue
			}
			if !c.ImportExisting {
				recent := events[:0]
				cutoff := c.StartedAt.Truncate(time.Second).Format(time.RFC3339)
				for _, event := range events {
					if event.At >= cutoff {
						recent = append(recent, event)
					}
				}
				events = recent
			}
			// Commit progress only after every local outbox file has been saved.
			future := copyCheckpoint(state)
			future.Positions[key] = next
			future.Read += int64(len(events))
			uploads := []Upload{}
			historical := c.ImportExisting && pos.Offset < c.InitialFiles[path]
			if historical {
				future.Uploaded += int64(len(rawToSend(events, time.Now().UTC(), requests, c.Allowed)))
			}
			// Filtering only affects transmission, not local summary or meter calculation.
			selectedRaw := rawToSend(events, time.Now().UTC(), requests, c.Allowed)
			// Small transport batches are not a limit on the number of files or events.
			for i := 0; i < len(selectedRaw); {
				end := i + 100
				if end > len(selectedRaw) {
					end = len(selectedRaw)
				}
				raw := encodeRaw(selectedRaw[i:end])
				for len(raw) > 8*1024*1024 && end > i+1 {
					end = i + (end-i)/2
					raw = encodeRaw(selectedRaw[i:end])
				}
				if len(raw) > 8*1024*1024 {
					r.failRead(fmt.Errorf("un événement dépasse la taille de transport autorisée"))
					return
				}
				if historical {
					uploads = append(uploads, Upload{"/collector/combat-events", raw, end - i})
				} else if e := queueRaw(dir, &future, raw, end-i); e != nil {
					r.failRead(e)
					return
				}
				i = end
			}
			// A reversed file order must not borrow a newer session's window.
			if c.ImportExisting && len(events) > 0 && (pos.Offset == 0 || windowIsNewer(future.Windows, events[0].Event)) {
				context, e := previousContext(paths, path, pos, events[0].Event)
				if e != nil {
					r.failRead(e)
					return
				}
				future.Windows[fmt.Sprintf("%d:%s", pos.CharacterID, pos.Listener)] = context
			}
			for _, e := range events {
				future.Characters[e.Observer]++
				if s := updateWindow(future.Windows, e.Event); s != nil {
					body, e := cachedSummary(r.root, s)
					if e != nil {
						r.failRead(e)
						return
					}
					uploads = append(uploads, Upload{"/collector/death-summaries", body, 1})
					future.FlushRaw = true
				}
			}
			pending = &Pending{Next: future, Uploads: uploads}
			if err = persist(pendingPath, pending); err != nil {
				r.failRead(err)
				return
			}
			visible := future
			visible.Uploaded = state.Uploaded
			r.syncStatus(visible, events, len(uploads) > 0)
			changed = true
			break // Finish this unit before reading another file/chunk.
		}
		if !changed {
			replay, e := replayPending(c, paths, state, requests)
			if e != nil {
				r.failRead(e)
				return
			}
			if replay != nil {
				if e = persist(pendingPath, replay); e != nil {
					r.failRead(e)
					return
				}
				pending = replay
				visible := replay.Next
				visible.Uploaded = state.Uploaded
				r.syncStatus(visible, nil, len(replay.Uploads) > 0)
				continue
			}
		}
		if !changed && !waitRetry(ctx, time.Second) {
			return
		}
	}
}
func (r *Reader) start(c Config) error {
	c.Site = strings.TrimRight(strings.TrimSpace(c.Site), "/")
	c.Token = strings.TrimSpace(c.Token)
	c.Folder = strings.TrimSpace(c.Folder)
	if c.Selection != nil {
		if e := c.Selection.valid(); e != nil {
			return e
		}
		c.ImportExisting = c.Selection.IncludeHistory
		copy := *c.Selection
		copy.Characters = append([]string{}, copy.Characters...)
		c.Selection = &copy
	}
	if e := validSite(c.Site); e != nil {
		return e
	}
	if !regexp.MustCompile(`^evc_[A-Za-z0-9_-]{43}$`).MatchString(c.Token) {
		return fmt.Errorf("invalid collector session")
	}
	st, e := os.Stat(c.Folder)
	if e != nil || !st.IsDir() || !strings.EqualFold(filepath.Base(filepath.Clean(c.Folder)), "Gamelogs") {
		return fmt.Errorf("sélectionnez uniquement le dossier EVE/logs/Gamelogs")
	}
	if c.UploadInterval <= 0 {
		c.UploadInterval = time.Hour
	}
	c.StartedAt = time.Now().UTC()
	c.InitialFiles = map[string]int64{}
	paths, e := txtFiles(c.Folder)
	if e != nil {
		return e
	}
	for _, path := range paths {
		if !c.ImportExisting && filepath.Dir(path) != filepath.Clean(c.Folder) {
			continue
		}
		info, e := os.Stat(path)
		if e != nil {
			return e
		}
		c.InitialFiles[path] = info.Size()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return fmt.Errorf("stop the current reading first")
	}
	scope := checkpointScope(c.Folder, c.Selection)
	if r.scope != scope {
		r.status.Read = 0
		r.status.Uploaded = 0
		r.status.Pending = 0
		r.status.Recent = []Event{}
		r.status.Characters = map[string]int64{}
		r.meters = localMeters{}
		r.scope = scope
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.status.Running = true
	r.status.ReadError = ""
	r.status.UploadError = ""
	r.status.UpdateRequired = false
	r.wg.Add(1)
	go r.watch(ctx, c)
	return nil
}
func (r *Reader) stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
		r.wg.Wait()
		r.mu.Lock()
		r.cancel = nil
		r.status.Running = false
		r.mu.Unlock()
	}
}
