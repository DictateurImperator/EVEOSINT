package main

import (
	"bytes"
	"context"

	"encoding/binary"

	"io"

	"os"
	"path/filepath"
	"regexp"

	"strconv"
	"strings"
	"sync"
	"time"

	"unicode/utf16"
)

type Config struct {
	Allowed        map[int64]string `json:"-"`
	Folder         string           `json:"folder"`
	Site           string           `json:"site"`
	Token          string           `json:"token"`
	Replay         bool             `json:"replay"`
	ImportExisting bool             `json:"-"`
	Selection      *Selection       `json:"-"`
	StartedAt      time.Time        `json:"-"`
	InitialFiles   map[string]int64 `json:"-"`
	UploadInterval time.Duration    `json:"-"`
	Requests       *[]ReplayRequest `json:"-"`
}
type Position struct {
	Offset      int64  `json:"offset"`
	Listener    string `json:"listener"`
	CharacterID int64  `json:"character_id"`
	Encoding    string `json:"encoding"`
}
type Status struct {
	UpdateRequired bool                   `json:"update_required"`
	Running        bool                   `json:"running"`
	Read           int64                  `json:"read"`
	Uploaded       int64                  `json:"uploaded"`
	Pending        int                    `json:"pending"`
	ReadError      string                 `json:"read_error"`
	UploadError    string                 `json:"upload_error"`
	Current        string                 `json:"current"`
	Recent         []Event                `json:"recent"`
	Characters     map[string]int64       `json:"characters"`
	Meters         map[string]CombatMeter `json:"-"`
}
type Reader struct {
	mu     sync.Mutex
	root   string
	scope  string
	status Status
	meters localMeters
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var listenerRE = regexp.MustCompile(`(?m)^\s*Listener:\s*([^\r\n]+)`)
var charRE = regexp.MustCompile(`_(\d+)\.txt$`)

func newReader(root string) *Reader {
	return &Reader{root: root, status: Status{Recent: []Event{}, Characters: map[string]int64{}}}
}
func decode(b []byte, encoding string) string {
	if encoding == "utf16le" || encoding == "utf16be" {
		n := len(b) / 2
		u := make([]uint16, n)
		for i := 0; i < n; i++ {
			if encoding == "utf16le" {
				u[i] = binary.LittleEndian.Uint16(b[i*2:])
			} else {
				u[i] = binary.BigEndian.Uint16(b[i*2:])
			}
		}
		return strings.TrimPrefix(string(utf16.Decode(u)), "\ufeff")
	}
	return strings.TrimPrefix(string(b), "\ufeff")
}
func metadata(path string) (Position, error) {
	p := Position{Encoding: "utf8"}
	f, e := openLog(path)
	if e != nil {
		return p, e
	}
	defer f.Close()
	b := make([]byte, 65536)
	n, e := f.Read(b)
	if e != nil && e != io.EOF {
		return p, e
	}
	b = b[:n]
	if bytes.HasPrefix(b, []byte{255, 254}) {
		p.Encoding = "utf16le"
	} else if bytes.HasPrefix(b, []byte{254, 255}) {
		p.Encoding = "utf16be"
	}
	if m := listenerRE.FindStringSubmatch(decode(b, p.Encoding)); m != nil {
		p.Listener = strings.TrimSpace(m[1])
	}
	if m := charRE.FindStringSubmatch(filepath.Base(path)); m != nil {
		p.CharacterID, _ = strconv.ParseInt(m[1], 10, 64)
	}
	return p, nil
}
func saveFile(path string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return atomicRename(tmp, path)
}
func (r *Reader) snapshot() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	s.Recent = append([]Event{}, s.Recent...)
	s.Meters = r.meters.snapshot(time.Now().UTC())
	s.Characters = map[string]int64{}
	for k, v := range r.status.Characters {
		s.Characters[k] = v
	}
	return s
}
func (r *Reader) failRead(e error) { r.mu.Lock(); r.status.ReadError = e.Error(); r.mu.Unlock() }
