package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadHandleAllowsGameAppendRenameAndDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.txt")
	_ = os.WriteFile(path, []byte("one"), 0600)
	f, e := openLog(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	writer, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = writer.WriteString("two")
	writer.Close()
	if e != nil {
		t.Fatal(e)
	}
	newPath := path + ".renamed"
	if e = os.Rename(path, newPath); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(newPath); e != nil {
		t.Fatal(e)
	}
}
