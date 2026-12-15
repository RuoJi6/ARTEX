package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// A task sandbox can write its own workspace, so it can replace "uploads" with a
// symlink. The control-plane copy must not follow it out of dstRoot.
func TestCopyRegularFileSafeRefusesSymlinkedDestination(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	dst := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dst, "uploads")); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyRegularFileSafe(src, "a.txt", dst, "uploads"); err == nil {
		t.Fatal("expected refusal for symlinked destination dir")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("file written outside dstRoot: %v", entries)
	}
}

func TestOpenRegularInRootRefusesSymlinkAndFIFO(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "jwt.key")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(root, "k")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "d")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"k", "d/jwt.key", "../" + filepath.Base(outside) + "/jwt.key"} {
		if f, err := OpenRegularInRoot(root, filepath.Join(root, p)); err == nil {
			f.Close()
			t.Errorf("OpenRegularInRoot(%q) escaped root", p)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := OpenRegularInRoot(root, filepath.Join(root, "ok.txt"))
	if err != nil {
		t.Fatalf("legit open failed: %v", err)
	}
	f.Close()
}
