package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ScanTree builds a manifest from an existing directory without copying it.
func ScanTree(root string, withHashes bool) (*Tree, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	t := &Tree{
		Version:   FormatVersion,
		RootMode:  uint32(info.Mode().Perm()),
		RootMTime: info.ModTime(),
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		item := TreeEntry{
			Path:  filepath.ToSlash(rel),
			Mode:  uint32(info.Mode().Perm()),
			MTime: info.ModTime(),
		}
		switch {
		case info.IsDir():
			item.Kind = TreeKindDir
		case info.Mode().IsRegular():
			item.Kind = TreeKindFile
			item.Size = info.Size()
			if withHashes {
				sum, err := HashFile(path)
				if err != nil {
					return err
				}
				item.SHA256 = sum
			}
		case info.Mode()&os.ModeSymlink != 0:
			item.Kind = TreeKindSymlink
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			item.Target = target
		default:
			return fmt.Errorf("unsupported file type at %s", path)
		}
		t.Entries = append(t.Entries, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	t.Normalize()
	return t, nil
}

// BuildTree copies src into the new directory dst and returns a manifest of the
// copied tree. src and dst must be on the same filesystem when the caller wants
// an atomic rename of dst afterwards.
func BuildTree(src, dst string) (*Tree, error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !srcInfo.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", src)
	}
	if _, err := os.Lstat(dst); err == nil {
		return nil, fmt.Errorf("%s already exists", dst)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.Mkdir(dst, 0o700); err != nil {
		return nil, err
	}
	t := &Tree{
		Version:   FormatVersion,
		RootMode:  uint32(srcInfo.Mode().Perm()),
		RootMTime: srcInfo.ModTime(),
	}
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == src {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		item := TreeEntry{
			Path:  filepath.ToSlash(rel),
			Mode:  uint32(info.Mode().Perm()),
			MTime: info.ModTime(),
		}
		switch {
		case info.IsDir():
			item.Kind = TreeKindDir
			if err := os.Mkdir(dstPath, 0o700); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			item.Kind = TreeKindFile
			size, sum, err := CopyFileHashed(path, dstPath, 0o600)
			if err != nil {
				return err
			}
			item.Size = size
			item.SHA256 = sum
			if err := os.Chmod(dstPath, info.Mode().Perm()); err != nil {
				return err
			}
			if err := os.Chtimes(dstPath, time.Now(), info.ModTime()); err != nil {
				return err
			}
		case info.Mode()&os.ModeSymlink != 0:
			item.Kind = TreeKindSymlink
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			item.Target = target
			if err := os.Symlink(target, dstPath); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported file type at %s", path)
		}
		t.Entries = append(t.Entries, item)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Directory permissions are applied after children are created.
	dirs := make([]TreeEntry, 0, len(t.Entries)+1)
	dirs = append(dirs, TreeEntry{Path: ".", Mode: t.RootMode, MTime: t.RootMTime})
	for _, e := range t.Entries {
		if e.Kind == TreeKindDir {
			dirs = append(dirs, e)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.Count(dirs[i].Path, "/") > strings.Count(dirs[j].Path, "/")
	})
	for _, d := range dirs {
		target := dst
		if d.Path != "." {
			target = filepath.Join(dst, filepath.FromSlash(d.Path))
		}
		if err := os.Chmod(target, os.FileMode(d.Mode)); err != nil {
			return nil, err
		}
		if !d.MTime.IsZero() {
			if err := os.Chtimes(target, time.Now(), d.MTime); err != nil {
				return nil, err
			}
		}
	}
	t.Normalize()
	return t, nil
}

// CopyFileHashed copies one regular file and returns its size and sha256.
func CopyFileHashed(src, dst string, createMode os.FileMode) (int64, string, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return 0, "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return 0, "", closeErr
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// CompareTrees compares an expected manifest with an actual one. With deep set,
// content hashes are compared too.
func CompareTrees(expected, actual *Tree, deep bool) []string {
	var problems []string
	if expected.RootMode != actual.RootMode {
		problems = append(problems, fmt.Sprintf("root mode %04o != expected %04o", actual.RootMode, expected.RootMode))
	}
	want := make(map[string]TreeEntry, len(expected.Entries))
	for _, e := range expected.Entries {
		want[filepath.ToSlash(e.Path)] = e
	}
	got := make(map[string]TreeEntry, len(actual.Entries))
	for _, e := range actual.Entries {
		got[filepath.ToSlash(e.Path)] = e
	}
	for path, w := range want {
		g, ok := got[path]
		if !ok {
			problems = append(problems, fmt.Sprintf("missing %s", path))
			continue
		}
		if w.Kind != g.Kind {
			problems = append(problems, fmt.Sprintf("%s: kind %s != expected %s", path, g.Kind, w.Kind))
			continue
		}
		if w.Mode != g.Mode {
			problems = append(problems, fmt.Sprintf("%s: mode %04o != expected %04o", path, g.Mode, w.Mode))
		}
		switch w.Kind {
		case TreeKindFile:
			if w.Size != g.Size {
				problems = append(problems, fmt.Sprintf("%s: size %d != expected %d", path, g.Size, w.Size))
			}
			if deep && w.SHA256 != g.SHA256 {
				problems = append(problems, fmt.Sprintf("%s: content hash differs", path))
			}
		case TreeKindSymlink:
			if w.Target != g.Target {
				problems = append(problems, fmt.Sprintf("%s: symlink target %q != expected %q", path, g.Target, w.Target))
			}
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			problems = append(problems, fmt.Sprintf("unexpected %s", path))
		}
	}
	sort.Strings(problems)
	return problems
}

// IsSubpath reports whether child is inside parent (or equal to it).
func IsSubpath(parent, child string) bool {
	parent, err1 := filepath.Abs(parent)
	child, err2 := filepath.Abs(child)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func RemovePath(path string) error {
	err := os.RemoveAll(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
