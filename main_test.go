package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestIdentity(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key")
	a, err := identity(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := identity(p)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("key rotated")
	}
	os.WriteFile(p, []byte("bad"), 0600)
	if _, err = identity(p); err == nil {
		t.Fatal("replaced corrupt key")
	}
}
func TestOrigin(t *testing.T) {
	for _, s := range []string{"http://example.org", "https://user:pw@example.org", "https://example.org/x", "https://example.org?q=x", "https:"} {
		if validOrigin(s) {
			t.Fatal(s)
		}
	}
	if !validOrigin("https://gateway.invalid:443") {
		t.Fatal("https rejected")
	}
}
