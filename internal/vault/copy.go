package vault

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"
)

// DirStats returns the total regular-file size and file count of a directory.
func DirStats(root string) (int64, int, error) {
	var size int64
	var files int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			size += info.Size()
			files++
		}
		return nil
	})
	return size, files, err
}

func CopyFile(src, dst string, createMode os.FileMode) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return 0, closeErr
	}
	return n, nil
}

// CopyTree copies a directory and returns total size and regular-file count.
func CopyTree(src, dst string) (int64, int, error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return 0, 0, err
	}
	if !srcInfo.IsDir() {
		return 0, 0, fmt.Errorf("%s is not a directory", src)
	}
	if _, err := os.Lstat(dst); err == nil {
		return 0, 0, fmt.Errorf("%s already exists", dst)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, 0, err
	}
	if err := os.Mkdir(dst, 0o700); err != nil {
		return 0, 0, err
	}
	var size int64
	var files int
	type dirMeta struct {
		path  string
		mode  os.FileMode
		mtime time.Time
	}
	dirs := []dirMeta{{path: dst, mode: srcInfo.Mode().Perm(), mtime: srcInfo.ModTime()}}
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
		switch {
		case info.IsDir():
			if err := os.Mkdir(dstPath, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, dirMeta{path: dstPath, mode: info.Mode().Perm(), mtime: info.ModTime()})
		case info.Mode().IsRegular():
			n, err := CopyFile(path, dstPath, 0o600)
			if err != nil {
				return err
			}
			size += n
			files++
			if err := os.Chmod(dstPath, info.Mode().Perm()); err != nil {
				return err
			}
			if err := os.Chtimes(dstPath, time.Now(), info.ModTime()); err != nil {
				return err
			}
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.Symlink(target, dstPath); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported file type at %s", path)
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.Count(dirs[i].path, string(filepath.Separator)) > strings.Count(dirs[j].path, string(filepath.Separator))
	})
	for _, d := range dirs {
		if err := os.Chmod(d.path, d.mode); err != nil {
			return 0, 0, err
		}
		if !d.mtime.IsZero() {
			if err := os.Chtimes(d.path, time.Now(), d.mtime); err != nil {
				return 0, 0, err
			}
		}
	}
	return size, files, nil
}

// CopyContent copies a regular file or directory, preserving modes and mtimes.
func CopyContent(src, dst string) (int64, int, error) {
	info, err := os.Stat(src)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case info.Mode().IsRegular():
		n, err := CopyFile(src, dst, 0o600)
		if err != nil {
			return 0, 0, err
		}
		if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
			return 0, 0, err
		}
		if err := os.Chtimes(dst, time.Now(), info.ModTime()); err != nil {
			return 0, 0, err
		}
		return n, 1, nil
	case info.IsDir():
		return CopyTree(src, dst)
	default:
		return 0, 0, fmt.Errorf("%s is not a regular file or directory", src)
	}
}

func DetectMIME(path string) string {
	mt, err := mimetype.DetectFile(path)
	if err != nil {
		return ""
	}
	return mt.String()
}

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
