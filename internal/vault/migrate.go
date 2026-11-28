package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"

	cfg "github.com/Zik42/data-manager/internal/config"
)

type legacyConfig struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type legacyEntry struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Kind       Kind      `json:"kind"`
	Name       string    `json:"name"`
	ImportedAt time.Time `json:"imported_at"`
	Tags       []string  `json:"tags"`
	Note       string    `json:"note"`
}

type MigrationReport struct {
	Vault   string   `json:"vault"`
	DryRun  bool     `json:"dry_run"`
	Blobs   int      `json:"blobs"`
	Trash   int      `json:"trash"`
	Backup  string   `json:"backup,omitempty"`
	Actions []string `json:"actions"`
}

// MigrateVault converts a v1 vault to the wrapper-based v2 layout.
func MigrateVault(path string, dryRun bool) (*MigrationReport, error) {
	p, err := cfg.Canonical(path)
	if err != nil {
		return nil, err
	}
	meta := filepath.Join(p, MetaDir)
	b, err := os.ReadFile(filepath.Join(meta, "config.json"))
	if err != nil {
		return nil, fmt.Errorf("%s is not a vault: %w", p, err)
	}
	var lc legacyConfig
	if err := json.Unmarshal(b, &lc); err != nil {
		return nil, fmt.Errorf("parse vault config: %w", err)
	}
	if lc.Version == FormatVersion {
		return &MigrationReport{Vault: p, DryRun: dryRun, Actions: []string{"already v2"}}, nil
	}
	if lc.Version != 1 {
		return nil, fmt.Errorf("unsupported source vault format %d", lc.Version)
	}

	lock := flock.New(filepath.Join(meta, "lock"))
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer func() { _ = lock.Unlock() }()

	report := &MigrationReport{Vault: p, DryRun: dryRun, Actions: []string{}}
	entriesDir := filepath.Join(meta, "entries")
	items, err := os.ReadDir(entriesDir)
	if err != nil {
		return nil, err
	}
	var entries []legacyEntry
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		bb, err := os.ReadFile(filepath.Join(entriesDir, item.Name()))
		if err != nil {
			return nil, err
		}
		var le legacyEntry
		if err := json.Unmarshal(bb, &le); err != nil {
			return nil, fmt.Errorf("parse %s: %w", item.Name(), err)
		}
		if le.Name == "" {
			le.Name = strings.TrimSuffix(item.Name(), ".json")
		}
		if _, err := SanitizeName(le.Name); err != nil {
			le.Name = strings.TrimSuffix(item.Name(), ".json")
		}
		entries = append(entries, le)
	}

	if !dryRun {
		backup := filepath.Join(meta, "v1-backup-"+time.Now().UTC().Format("20060102-150405"))
		if err := os.MkdirAll(backup, 0o700); err != nil {
			return nil, err
		}
		for _, name := range []string{"config.json", "entries", "trees", "trash"} {
			src := filepath.Join(meta, name)
			if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
				continue
			}
			if _, _, err := CopyContent(src, filepath.Join(backup, name)); err != nil {
				return nil, fmt.Errorf("backup %s: %w", name, err)
			}
		}
		report.Backup = backup
	}

	if err := os.MkdirAll(filepath.Join(meta, "tmp"), 0o700); err != nil {
		return nil, err
	}

	for _, le := range entries {
		src := filepath.Join(p, le.ID)
		if _, err := os.Lstat(src); err != nil {
			return nil, fmt.Errorf("blob %s: %w", le.ID, err)
		}
		report.Blobs++
		action := fmt.Sprintf("%s -> %s/%s", le.ID, le.ID, le.Name)
		report.Actions = append(report.Actions, action)
		if dryRun {
			continue
		}
		temp := filepath.Join(meta, "tmp", "migrate-"+le.ID)
		if err := os.RemoveAll(temp); err != nil {
			return nil, err
		}
		if err := os.Mkdir(temp, 0o700); err != nil {
			return nil, err
		}
		if err := os.Rename(src, filepath.Join(temp, le.Name)); err != nil {
			_ = os.RemoveAll(temp)
			return nil, fmt.Errorf("wrap %s: %w", le.ID, err)
		}
		if err := os.Rename(temp, src); err != nil {
			_ = os.RemoveAll(temp)
			return nil, fmt.Errorf("publish %s: %w", le.ID, err)
		}
		e := &Entry{
			Version:    FormatVersion,
			ID:         le.ID,
			Name:       le.Name,
			Kind:       le.Kind,
			ImportedAt: le.ImportedAt,
			Tags:       NormalizeTags(le.Tags),
			Note:       strings.TrimSpace(le.Note),
		}
		if _, info, err := RootChild(src); err == nil {
			if info.IsDir() {
				e.Kind = KindDir
			} else if info.Mode().IsRegular() {
				e.Kind = KindFile
				e.Ext = filepath.Ext(e.Name)
			}
		}
		if err := writeSidecarOnly(filepath.Join(entriesDir, le.ID+".json"), e); err != nil {
			return nil, err
		}
		_ = os.Remove(filepath.Join(meta, "trees", le.ID+".json"))
	}

	// Migrate trash wrappers.
	trashDir := filepath.Join(meta, "trash")
	if trashItems, err := os.ReadDir(trashDir); err == nil {
		for _, item := range trashItems {
			if !item.IsDir() {
				continue
			}
			id := item.Name()
			blob := filepath.Join(trashDir, id, "blob")
			if _, err := os.Lstat(blob); err != nil {
				continue
			}
			eb, err := os.ReadFile(filepath.Join(trashDir, id, "entry.json"))
			if err != nil {
				continue
			}
			var le legacyEntry
			if err := json.Unmarshal(eb, &le); err != nil {
				continue
			}
			if le.Name == "" {
				le.Name = id
			}
			if _, err := SanitizeName(le.Name); err != nil {
				le.Name = id
			}
			report.Trash++
			report.Actions = append(report.Actions, "trash/"+id+" -> trash/"+id+"/blob/"+le.Name)
			if dryRun {
				continue
			}
			temp := filepath.Join(trashDir, id, "wrap")
			_ = os.RemoveAll(temp)
			if err := os.Mkdir(temp, 0o700); err != nil {
				return nil, err
			}
			if err := os.Rename(blob, filepath.Join(temp, le.Name)); err != nil {
				_ = os.RemoveAll(temp)
				return nil, err
			}
			if err := os.Rename(temp, blob); err != nil {
				_ = os.RemoveAll(temp)
				return nil, err
			}
			e := &Entry{Version: FormatVersion, ID: id, Name: le.Name, Kind: le.Kind, ImportedAt: le.ImportedAt, Tags: NormalizeTags(le.Tags), Note: le.Note}
			if err := writeSidecarOnly(filepath.Join(trashDir, id, "entry.json"), e); err != nil {
				return nil, err
			}
			_ = os.Remove(filepath.Join(trashDir, id, "tree.json"))
		}
	}

	if dryRun {
		return report, nil
	}

	lc.Version = FormatVersion
	cb, err := json.MarshalIndent(lc, "", "  ")
	if err != nil {
		return nil, err
	}
	cb = append(cb, '\n')
	if err := cfg.WriteFileAtomic(filepath.Join(meta, "config.json"), cb, 0o600); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(meta, "trees"))
	return report, nil
}

func writeSidecarOnly(path string, e *Entry) error {
	sc := sidecarEntry{
		Version:    FormatVersion,
		ID:         e.ID,
		ImportedAt: e.ImportedAt,
		Tags:       NormalizeTags(e.Tags),
		Note:       strings.TrimSpace(e.Note),
	}
	b, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return cfg.WriteFileAtomic(path, b, 0o600)
}
