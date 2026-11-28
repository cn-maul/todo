package secret

import (
	"os"
	"testing"
)

func TestLoadOrCreateTightensExistingPermissions(t *testing.T) {
	dir := t.TempDir()
	key := make([]byte, KeyBytes)
	for i := range key {
		key[i] = byte(i)
	}
	if err := os.WriteFile(Path(dir), key, 0o644); err != nil {
		t.Fatal(err)
	}
	ring, err := LoadOrCreate(dir, "")
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if ring == nil {
		t.Fatal("nil keyring")
	}
	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permissions = %o, want 600", perm)
	}
}

func TestLoadOrCreateRejectsWrongSize(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(Path(dir), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(dir, ""); err == nil {
		t.Fatal("expected an error for a wrong-sized key file")
	}
}
