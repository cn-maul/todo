package token

import (
	"os"
	"testing"
)

func TestEnsureGeneratesAndPersists(t *testing.T) {
	dir := t.TempDir()

	tok, generated, err := Ensure(dir, "")
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !generated {
		t.Error("first call should report generated=true")
	}
	if len(tok) < MinBytes {
		t.Errorf("token length = %d, want >= %d", len(tok), MinBytes)
	}

	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("token file mode = %o, want 600", perm)
	}

	again, generated, err := Ensure(dir, "")
	if err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if generated {
		t.Error("second call should report generated=false")
	}
	if again != tok {
		t.Error("token changed between calls")
	}
}

func TestEnsureUsesProvided(t *testing.T) {
	dir := t.TempDir()
	provided := "abcdefghijklmnopqrstuvwxyz0123456789"
	tok, generated, err := Ensure(dir, provided)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if generated || tok != provided {
		t.Fatalf("got (%q,%v), want (%q,false)", tok, generated, provided)
	}
	if _, err := os.Stat(Path(dir)); !os.IsNotExist(err) {
		t.Error("provided token should not be written to disk")
	}
}

func TestEnsureRejectsShortToken(t *testing.T) {
	if _, _, err := Ensure(t.TempDir(), "short"); err == nil {
		t.Fatal("expected an error for a short token")
	}
}

func TestEnsureTightensExistingPermissions(t *testing.T) {
	dir := t.TempDir()
	tok, _, err := Ensure(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(Path(dir), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _, err := Ensure(dir, "")
	if err != nil {
		t.Fatalf("Ensure after widening permissions: %v", err)
	}
	if got != tok {
		t.Fatal("token changed while tightening permissions")
	}
	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permissions = %o, want 600", perm)
	}
}
