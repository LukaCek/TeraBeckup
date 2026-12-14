package copyaudit

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareIndependentTrees(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write := func(root, path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{a, b} {
		write(root, "same-size", "aaa")
		write(root, "lost", "abc")
		if err := os.Symlink("/outside/not-inspected", filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	r, err := Compare(ctx, a, b)
	if err != nil || !r.Match || r.Source != 3 || r.Restored != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	write(b, "same-size", "bbb")
	write(b, "extra", "one")
	if err := os.Remove(filepath.Join(b, "lost")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b, "link")); err != nil {
		t.Fatal(err)
	}
	write(b, "link", "not a symlink")
	r, err = Compare(ctx, a, b)
	if err != nil || r.Match || len(r.Examples) != 4 ||
		r.Counts["missing"] != 1 || r.Counts["extra"] != 1 ||
		r.Counts["type_changed"] != 1 || r.Counts["content_changed"] != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := Compare(ctx, a, a); err == nil {
		t.Fatal("duplicate roots accepted")
	}
	sub := filepath.Join(a, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Compare(ctx, a, sub); err == nil {
		t.Fatal("nested roots accepted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if r, err := Compare(cancelled, a, b); err == nil || r.Match {
		t.Fatal("cancelled compare reported success")
	}
}
