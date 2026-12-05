package main

import (
	"bytes"
	"debug/pe"
	"os"
	"testing"
)

func TestNativeSelectionAndEmbeddedExecutables(t *testing.T) {
	cases := []struct {
		arch    uint16
		version uint32
		name    string
		machine uint16
	}{{0, 10, "386", pe.IMAGE_FILE_MACHINE_I386}, {9, 10, "amd64", pe.IMAGE_FILE_MACHINE_AMD64}, {12, 10, "arm64", pe.IMAGE_FILE_MACHINE_ARM64}, {0, 6, "legacy-386", pe.IMAGE_FILE_MACHINE_I386}, {9, 6, "legacy-amd64", pe.IMAGE_FILE_MACHINE_AMD64}}
	for _, c := range cases {
		name, e := variant(c.arch, c.version)
		if e != nil || name != c.name {
			t.Fatalf("selection: %s %v", name, e)
		}
		b, e := executable(name)
		if e != nil {
			t.Fatal(e)
		}
		exe, e := pe.NewFile(bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		if exe.Machine != c.machine {
			t.Fatal("wrong embedded architecture")
		}
		exe.Close()
		root := t.TempDir()
		path, e := install(root, name)
		if e != nil {
			t.Fatal(e)
		}
		actual, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(b, actual) {
			t.Fatal("extraction changed the executable")
		}
		if e = os.WriteFile(path, []byte("damaged"), 0700); e != nil {
			t.Fatal(e)
		}
		again, e := install(root, name)
		if e != nil || again != path {
			t.Fatal("replacement failed")
		}
		actual, e = os.ReadFile(path)
		if e != nil || !bytes.Equal(b, actual) {
			t.Fatal("damaged cached executable not repaired")
		}
	}
	if _, e := variant(0, 5); e == nil {
		t.Fatal("unsupported OS accepted")
	}
	if _, e := variant(99, 10); e == nil {
		t.Fatal("unsupported architecture accepted")
	}
}
