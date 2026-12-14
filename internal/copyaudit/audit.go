// Package copyaudit independently compares a staged source and a restored tree.
// It never writes either tree, never follows symlinks, and is not a live-NAS scan.
package copyaudit

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxEntries = 1000000
const maxExamples = 100

type Difference struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type Report struct {
	Match    bool           `json:"match"`
	Source   int            `json:"source_entries"`
	Restored int            `json:"restored_entries"`
	Counts   map[string]int `json:"differences"`
	Examples []Difference   `json:"examples"`
}

type entry struct {
	kind string
	size int64
	sum  [32]byte
	link string
}

// Compare requires separate, stable trees on test or healthy staging storage.
// An unreadable or unsupported entry is a difference, not a match. This checks
// paths, entry types, regular file contents and symlink targets, not ACLs or
// replication metadata.
func Compare(ctx context.Context, source, restored string) (Report, error) {
	out := Report{Counts: map[string]int{}, Examples: []Difference{}}
	source, err := canonicalRoot(source)
	if err != nil {
		return out, err
	}
	restored, err = canonicalRoot(restored)
	if err != nil {
		return out, err
	}
	if inside(source, restored) || inside(restored, source) {
		return out, errors.New("source and restored roots must not overlap")
	}
	a, err := inventory(ctx, source)
	if err != nil {
		return out, err
	}
	b, err := inventory(ctx, restored)
	if err != nil {
		return out, err
	}
	out.Source, out.Restored = len(a), len(b)
	names := make([]string, 0, len(a)+len(b))
	for name := range a {
		names = append(names, name)
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		left, l := a[name]
		right, r := b[name]
		kind := ""
		switch {
		case l && left.kind == "unreadable":
			kind = "unreadable_source"
		case r && right.kind == "unreadable":
			kind = "unreadable_restore"
		case !r:
			kind = "missing"
		case !l:
			kind = "extra"
		case left.kind != right.kind:
			kind = "type_changed"
		case left != right:
			kind = "content_changed"
		}
		if kind != "" {
			out.Counts[kind]++
			if len(out.Examples) < maxExamples {
				out.Examples = append(out.Examples, Difference{Path: name, Kind: kind})
			}
		}
	}
	out.Match = len(out.Counts) == 0
	return out, nil
}

func canonicalRoot(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return "", errors.New("copy audit requires absolute, non-root paths")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if resolved == "/" {
		return "", errors.New("copy audit cannot inspect the filesystem root")
	}
	return resolved, nil
}

func inside(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

func inventory(ctx context.Context, path string) (map[string]entry, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries := make(map[string]entry)
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return walkErr
		}
		if len(entries) >= maxEntries {
			return errors.New("too many entries for one audit; split the staging tree")
		}
		item := entry{kind: "unreadable"}
		if walkErr == nil {
			item = readEntry(ctx, root, name, d)
		}
		entries[name] = item
		return ctx.Err()
	})
	return entries, err
}

func readEntry(ctx context.Context, root *os.Root, name string, d fs.DirEntry) entry {
	x := entry{kind: "unreadable"}
	switch {
	case d.IsDir():
		return entry{kind: "directory"}
	case d.Type()&fs.ModeSymlink != 0:
		link, err := root.Readlink(name)
		if err == nil {
			return entry{kind: "symlink", link: link}
		}
	case d.Type().IsRegular():
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			return x
		}
		file, err := root.Open(name)
		if err != nil {
			return x
		}
		defer file.Close()
		opened, err := file.Stat()
		if err != nil || !os.SameFile(info, opened) {
			return x
		}
		hash := sha256.New()
		size, err := io.Copy(hash, contextReader{ctx: ctx, inner: file})
		end, statErr := file.Stat()
		if err == nil && statErr == nil && size == info.Size() && end.ModTime() == info.ModTime() && end.Size() == size {
			x.kind, x.size = "file", size
			copy(x.sum[:], hash.Sum(nil))
		}
	}
	return x
}

type contextReader struct {
	ctx   context.Context
	inner io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.inner.Read(p)
}
