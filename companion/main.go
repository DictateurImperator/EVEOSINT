package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func inspect(folder string) error {
	paths, e := txtFiles(folder)
	if e != nil {
		return e
	}
	counts := map[string]int{}
	n := 0
	for _, path := range paths {
		p, e := metadata(path)
		if e != nil {
			return e
		}
		f, e := openLog(path)
		if e != nil {
			return e
		}
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 65536), 1024*1024)
		offset := int64(0)
		if p.Encoding != "utf8" {
			f.Close()
			return fmt.Errorf("inspect CLI is UTF-8 only; live reader handles UTF-16")
		}
		for scan.Scan() {
			line := scan.Text()
			if event, ok := parseEvent(line, filepath.Base(path), offset, p.Listener, p.CharacterID); ok {
				counts[event.Kind]++
			}
			offset += int64(len(scan.Bytes()) + 1)
		}
		e = scan.Err()
		f.Close()
		if e != nil {
			return e
		}
		n++
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]interface{}{"files": n, "events": counts})
}
func main() {
	folder := flag.String("inspect", "", "Analyse logs offline without uploading")
	flag.Parse()
	if *folder != "" {
		if err := inspect(*folder); err != nil {
			showAppError(err.Error())
			os.Exit(1)
		}
		return
	}
	root := os.Getenv("LOCALAPPDATA")
	if root == "" {
		root, _ = os.UserConfigDir()
	}
	if root == "" {
		showAppError("Application data folder unavailable")
		return
	}
	root = filepath.Join(root, "EVEOSINT", "LogReader")
	if err := os.MkdirAll(root, 0700); err != nil {
		showAppError(err.Error())
		return
	}
	reader := newReader(root)
	defer reader.stop()
	if err := runDesktop(newDesktop(reader, root, productionSite)); err != nil {
		showAppError(err.Error())
	}
}
