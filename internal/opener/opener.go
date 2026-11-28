package opener

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/vault"
)

// ViewLink returns a disposable path that carries the original filename and
// extension. For directories the real blob path is used, because names inside
// the directory are already human friendly.
func ViewLink(e *vault.Entry, dataPath string) (string, error) {
	if e.Kind == vault.KindDir {
		return dataPath, nil
	}
	root, err := cfg.CacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "open", e.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name, err := vault.SanitizeName(e.Name)
	if err != nil {
		name = e.ID
	}
	link := filepath.Join(dir, name)
	abs, err := filepath.Abs(dataPath)
	if err != nil {
		return "", err
	}
	if target, err := os.Readlink(link); err == nil && target == abs {
		return link, nil
	}
	// The cache directory is disposable. Remove stale presentation entries.
	if items, err := os.ReadDir(dir); err == nil {
		for _, item := range items {
			if item.Name() != name {
				_ = os.RemoveAll(filepath.Join(dir, item.Name()))
			}
		}
	}
	_ = os.RemoveAll(link)
	tmp := link + ".tmp-link"
	_ = os.RemoveAll(tmp)
	if err := os.Symlink(abs, tmp); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return link, nil
}

// Reveal opens the blob in the file manager. raw shows the actual UUID path;
// otherwise files are shown through a human-named symlink.
func Reveal(e *vault.Entry, dataPath string, raw bool) error {
	path := dataPath
	if !raw {
		p, err := ViewLink(e, dataPath)
		if err != nil {
			p = dataPath
		}
		path = p
	}
	if fm := os.Getenv("FILE_MANAGER"); fm != "" {
		return launch(fm, path)
	}
	if runtime.GOOS == "darwin" && has("open") {
		if e.Kind == vault.KindDir {
			return launch("open", path)
		}
		return launch("open", "-R", path)
	}
	switch {
	case has("nautilus"):
		if e.Kind == vault.KindDir {
			return launch("nautilus", path)
		}
		return launch("nautilus", "--select", path)
	case has("dolphin"):
		if e.Kind == vault.KindDir {
			return launch("dolphin", path)
		}
		return launch("dolphin", "--select", path)
	case has("thunar"):
		if e.Kind == vault.KindDir {
			return launch("thunar", path)
		}
		return launch("thunar", filepath.Dir(path))
	case has("nemo"):
		if e.Kind == vault.KindDir {
			return launch("nemo", path)
		}
		return launch("nemo", "--no-desktop", filepath.Dir(path))
	case has("xdg-open"):
		if e.Kind == vault.KindDir {
			return launch("xdg-open", path)
		}
		return launch("xdg-open", filepath.Dir(path))
	default:
		return errors.New("no file manager found (install nautilus, dolphin, thunar, nemo or xdg-open)")
	}
}

// OpenApp opens a blob with its default application.
func OpenApp(e *vault.Entry, dataPath string) error {
	path, err := ViewLink(e, dataPath)
	if err != nil {
		path = dataPath
	}
	if runtime.GOOS == "darwin" && has("open") {
		return launch("open", path)
	}
	if !has("xdg-open") {
		return errors.New("xdg-open is not installed")
	}
	return launch("xdg-open", path)
}

func OpenWith(app string, e *vault.Entry, dataPath string) error {
	path, err := ViewLink(e, dataPath)
	if err != nil {
		path = dataPath
	}
	return launch(app, path)
}

func launch(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	return cmd.Process.Release()
}

func has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
