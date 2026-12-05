package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var productionSite = "https://www.eveosint.com"
var tokenPattern = regexp.MustCompile(`^evc_[A-Za-z0-9_-]{43}$`)

type Desktop struct {
	mu                                 sync.Mutex
	reader                             *Reader
	root, site, token, folder, message string
	selection                          Selection
	authorized                         []SSOCharacter
	authBusy                           bool
	authCancel                         context.CancelFunc
	authGeneration                     uint64
	updateRequired                     bool
}
type savedSettings struct {
	Folder    string     `json:"folder"`
	Selection *Selection `json:"selection,omitempty"`
}

func newDesktop(reader *Reader, root, site string) *Desktop {
	d := &Desktop{reader: reader, root: root, site: site, folder: defaultFolder(), selection: Selection{All: true}}
	if raw, e := os.ReadFile(filepath.Join(root, "settings.json")); e == nil {
		var s savedSettings
		if json.Unmarshal(raw, &s) == nil && s.Folder != "" {
			d.folder = s.Folder
			if s.Selection != nil {
				d.selection = *s.Selection
			}
		}
	}
	d.loadSSO()
	return d
}
func (d *Desktop) persist() error {
	raw, e := json.Marshal(savedSettings{Folder: d.folder, Selection: &d.selection})
	if e != nil {
		return e
	}
	return saveFile(filepath.Join(d.root, "settings.json"), raw)
}
func (d *Desktop) info() map[string]interface{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return map[string]interface{}{"folder": d.folder, "message": d.message}
}
func (d *Desktop) start(folder string, replay bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !tokenPattern.MatchString(d.token) {
		return fmt.Errorf("Connect with EVE Online before starting")
	}
	d.folder = folder
	if e := d.persist(); e != nil {
		return e
	}
	allowed := map[int64]string{}
	selection := d.selection
	selection.All = false
	selection.Characters = nil
	for _, ch := range d.authorized {
		if d.selection.acceptsCharacter("id:" + fmt.Sprint(ch.ID)) {
			allowed[ch.ID] = ch.Name
			selection.Characters = append(selection.Characters, "id:"+fmt.Sprint(ch.ID))
		}
	}
	if len(allowed) == 0 {
		return fmt.Errorf("Add or select an authenticated EVE character")
	}
	return d.reader.start(Config{Allowed: allowed, Folder: folder, Replay: replay, ImportExisting: d.selection.IncludeHistory, Site: d.site, Token: d.token, Selection: &selection})
}

func (d *Desktop) choices() Selection {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.selection
	s.Characters = append([]string{}, s.Characters...)
	return s
}
func (d *Desktop) setChoices(s Selection) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	s.Characters = append([]string{}, s.Characters...)
	d.selection = s
	return d.persist()
}
