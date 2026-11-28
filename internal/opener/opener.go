package opener

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/vault"
)

// Reveal opens the real blob content in yazi when available and interactive,
// otherwise in a GUI file manager.
func Reveal(e *vault.Entry, contentPath string) error {
	path := contentPath
	if fm := os.Getenv("FILE_MANAGER"); fm != "" {
		if filepath.Base(fm) == "yazi" {
			if !isTerminal() {
				return errors.New("yazi requires an interactive terminal; use --app")
			}
			return RunInteractive(fm, path)
		}
		return launch(fm, path)
	}
	if has("yazi") && isTerminal() {
		return RunInteractive("yazi", path)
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
		return errors.New("no file manager found (install yazi, nautilus, dolphin, thunar, nemo or xdg-open)")
	}
}

// YaziCommand builds an interactive yazi command for tea.ExecProcess.
func YaziCommand(e *vault.Entry, contentPath string) (*exec.Cmd, error) {
	if !has("yazi") {
		return nil, errors.New("yazi is not installed")
	}
	return exec.Command("yazi", contentPath), nil
}

// OpenApp opens a blob with its default application.
func OpenApp(e *vault.Entry, contentPath string) error {
	if runtime.GOOS == "darwin" && has("open") {
		return launch("open", contentPath)
	}
	if !has("xdg-open") {
		return errors.New("xdg-open is not installed")
	}
	return launch("xdg-open", contentPath)
}

func OpenWith(app string, contentPath string) error {
	return launch(app, contentPath)
}

// RunInteractive runs a terminal UI in the foreground, attached to the current
// terminal. It blocks until the program exits.
func RunInteractive(name string, args ...string) error {
	return RunInteractiveCommand(exec.Command(name, args...))
}

func RunInteractiveCommand(cmd *exec.Cmd) error {
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run %s: %w", cmd.Path, err)
	}
	return nil
}

// NewYaziPicker prepares an interactive yazi invocation that writes selected
// paths to a temporary chooser file. The caller owns the file and should pass
// it to ReadYaziChooser and remove it afterwards.
func NewYaziPicker(startDir string) (*exec.Cmd, string, error) {
	if !has("yazi") {
		return nil, "", errors.New("yazi is not installed")
	}
	f, err := os.CreateTemp("", "data-manager-yazi-picker-*")
	if err != nil {
		return nil, "", err
	}
	chooser := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(chooser)
		return nil, "", err
	}
	args := []string{"--chooser-file", chooser}
	if startDir != "" {
		expanded, err := cfg.ExpandPath(startDir)
		if err != nil {
			_ = os.Remove(chooser)
			return nil, "", err
		}
		args = append(args, expanded)
	}
	return exec.Command("yazi", args...), chooser, nil
}

// PickYazi opens yazi in the foreground and returns the selected paths.
func PickYazi(startDir string) ([]string, error) {
	if !isTerminal() {
		return nil, errors.New("the yazi picker needs an interactive terminal")
	}
	cmd, chooser, err := NewYaziPicker(startDir)
	if err != nil {
		return nil, err
	}
	defer os.Remove(chooser)
	if err := RunInteractiveCommand(cmd); err != nil {
		return nil, err
	}
	return ReadYaziChooser(chooser)
}

// ReadYaziChooser reads one selected path per line, ignoring empty lines.
func ReadYaziChooser(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return out, nil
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

func isTerminal() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}
