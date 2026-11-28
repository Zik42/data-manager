# data-manager

`data` is a small CLI for a personal, UUID-addressed data vault. Every blob is
a UUID-named directory containing the real file or directory, so names and
extensions are the actual filesystem names.

```
vault/
├── .meta/
│   ├── config.json
│   ├── entries/<uuid>.json
│   ├── trash/
│   └── tmp/
├── <uuid>/
│   └── report.pdf
└── <uuid>/
    └── my-project/
        ├── go.mod
        └── ...
```

```
data import ~/Downloads/report.pdf
# 019b2c3d-...

data adopt ~/journal --name journal -t app:journal
# 019b2c3e-... (moved, not copied)

data get 019b2c3d-...
# /home/zik/vault/019b2c3d-.../report.pdf

data open 019b2c3d-...
```

Renaming `report.pdf` in yazi or in the vault itself changes the real name.
There is no presentation symlink and no name metadata to synchronize.

## Features

- UUIDv7 blob directories with one real file/directory inside.
- Names, kinds, extensions, sizes and modes are derived from the filesystem.
- Minimal sidecar metadata: tags, note and `imported_at`.
- Multiple vaults with a union view and `data merge`.
- Soft delete to a trash, restore, and `data gc`.
- Interactive dashboard (`data -i`) for browsing and managing blobs.
- Yazi multi-select picker for `data import --pick` and dashboard adds.
- Extension filters in `data list` and `data find`.
- `data open` launches yazi when it is available.
- `data doctor` checks structure and free inode availability.

## Install

Requirements: Go 1.27+. For `data open`, install yazi (preferred) or a GUI
file manager.

```sh
make build
sudo install -m 0755 bin/data-manager /usr/local/bin/data-manager
sudo ln -sf data-manager /usr/local/bin/data
```

Or install locally:

```sh
make install                 # ~/.local/bin/data-manager + ~/.local/bin/data
```

## Quick start

```sh
data init ~/vault            # create and register a vault
data import ~/photo.jpg -t photos
data list
data get <id>                # /home/zik/vault/<uuid>/photo.jpg
data open <id>               # open in yazi (or a GUI file manager)
data open --app <id>         # open with the default application
data export <id> ~/Desktop   # copy out under the real name
data -i                      # interactive dashboard
```

`data import` prints the blob id to stdout. Human-readable progress goes to
stderr, so scripts can use the id directly.

### New empty blobs

`data new` creates an empty file blob. Without `--name`, its root name is the
same UUID as its id:

```sh
id=$(data new)
path=$(data get "$id")
cp something "$path"

data new --name notes.txt          # <uuid>/notes.txt
data new --dir --name project      # <uuid>/project/
```

A new file is created with mode `0600`, a new directory with `0700`. There is
no hash or rehash step: edit the real file and the next `data list`/`get` sees
the current size and name.

### Adopting an existing directory

`data adopt` moves an existing file or directory into the vault by rename. It
is meant for turning an app data directory into a blob without copying gigabytes
of data. The source and the vault must be on the same filesystem.

```sh
data adopt ~/journal --name journal -t app:journal --dry-run
data adopt ~/journal --name journal -t app:journal
data adopt --undo <id> ~/journal          # move the blob back
```

`--dry-run` prints the source, kind, size, file count and target vault. The
real command prints the new blob id on stdout. `--undo` requires a destination
that does not exist yet.

### Picking files with yazi

```sh
data import --pick
data import --pick ~/Downloads
```

Yazi opens as a picker. Select one or more files/directories with Space and
press Enter to import all of them. `--tag`, `--note` and `--move` apply to the
whole batch.

### Filtering by extension

```sh
data list --ext pdf
data list --ext .pdf,.md
data find report --ext pdf
```

The extension is matched case-insensitively; the leading dot is optional.
Compound suffixes such as `tar.gz` work too.

## Vault format

```
vault/
├── .meta/
│   ├── config.json           # format version 2, vault id, name
│   ├── entries/<uuid>.json   # tags, note, imported_at
│   ├── trash/<uuid>/
│   │   ├── blob/             # the wrapper directory
│   │   └── entry.json
│   └── tmp/                  # atomic imports
├── <uuid>/                   # wrapper directory
│   └── <name>                # file or directory
```

- A blob id is a UUIDv7 and never changes.
- `<uuid>/` contains exactly one root entry.
- The root entry name is the real filename/dirname.
- Sidecar metadata is optional and minimal:

```json
{
  "version": 2,
  "id": "01a21...",
  "tags": ["..."],
  "note": "...",
  "imported_at": "..."
}
```

- No content hashes are stored. `data doctor` validates structure, not bit rot.
- Imports are copied into `.meta/tmp/<uuid>/<name>` and renamed into place.

### Migrating from format 1

Format 1 stored file blobs as `vault/<uuid>` and kept names/hashes in
`.meta/entries`. Format 2 wraps every blob as `vault/<uuid>/<name>`.

```sh
data migrate --dry-run
data migrate --yes
```

The migration:

- wraps file and directory blobs using rename, without copying data;
- writes minimal v2 sidecars;
- migrates trash wrappers;
- removes `.meta/trees`;
- writes `.meta/v1-backup-<timestamp>`;
- switches the vault to format 2.

Make a vault backup before the first run. Format 1 is not supported after the
upgrade.

## Multiple vaults

```sh
data init /mnt/backup/vault --name backup
data vault add /mnt/backup/vault
data vault list
data vault use backup
data merge --all              # copy missing blobs into the default vault
data merge /mnt/backup/vault --into ~/vault
```

All registered vaults are visible to `list`, `find`, `get` and `open`. New
imports go to the default vault unless `--vault` is given.

`data merge` only copies UUIDs missing in the target. If the UUID already
exists, it is treated as the same blob: tags are unioned and the target's name
wins. Content is not compared because no hashes are stored.

## Opening, paths and editing

`data get <id>` is the only command that prints a path. It returns the real
`vault/<uuid>/<name>` for both files and directories.

`data open <id>` opens that real path in yazi, or falls back to Nautilus,
Dolphin, Thunar, Nemo or `xdg-open`. `--app` opens with the default application;
`--with APP` uses a specific one. `FILE_MANAGER` overrides the opener.

Because the file is real:

- rename and edit work in place;
- symlinks inside directory blobs work normally;
- the next `data list`/`data get` reflects the new name and size;
- deleting the file in yazi deletes the stored data (not a disposable link).

## Dashboard

```sh
data -i
```

`data -i` opens a full-screen dashboard over all registered vaults:

```
↑/k ↓/j     move
g / G       top / bottom
enter / o   open in yazi
a           import with yazi (space selects multiple)
A           import by typed path
n / N       new empty file / directory
d / D       move to trash / delete permanently
u           undo the last soft delete
r           rename
t           edit tags
m           edit note
x           export
v           cycle the default vault
/           filter
s           cycle sort
Ctrl+r      refresh
?           help
q           quit
```

Imports and exports run in the background with a spinner. `--no-color` and
`NO_COLOR` are respected. The dashboard needs an interactive terminal.

## Commands

```
data -i [--no-color]             # interactive dashboard
data init [path] [--name NAME] [--default]
data new [--name NAME] [--dir] [-t TAG] [-m NOTE] [--vault V]
data adopt <path> [--name NAME] [-t TAG] [-m NOTE] [--vault V] [--dry-run]
data adopt --undo <id|prefix> <dest> [--vault V]
data import [--pick [start-dir]] | <file|dir|->... [-t TAG] [-m NOTE] [--name NAME] [--move] [--vault V]
data get <id|prefix> [--vault V]
data open <id|prefix> [--app] [--with APP] [--vault V]
data list [--ext EXT] [--tag T] [--kind file|dir] [--vault V] [--sort KEY] [--limit N] [--ids] [--long]
data show <id|prefix> [--json] [--vault V]
data cat <id|prefix> [--vault V]
data export <id|prefix> [dest] [--force] [--vault V]
data rename <id|prefix> <name> [--vault V]
data find <query> [--ext EXT] [--tag T] [--kind file|dir] [--vault V]
data tag add|rm <id|prefix> <tag>...
data tag list <id|prefix>
data rm <id|prefix> [--hard] [--yes] [--vault V]
data restore <id|prefix> [--vault V]
data vault add|remove|list|use ...
data merge [vault...] [--all] [--into V] [--dry-run]
data doctor [--fix]
data gc [--older 30d] [--dry-run] [--yes]
data stats
data recent [--limit N]
data pick [--open] [--app]
data migrate [--vault V] [--dry-run] [--yes]
data completion bash|zsh|fish
data version
```

Global flags: `--json`, `--quiet`, `--no-color`.

## Doctor

`data doctor` checks structure and inode availability:

- every UUID entry is a wrapper directory with exactly one file/directory;
- sidecars are valid and not orphaned;
- trash wrappers and temporary files;
- unmanaged entries at the vault root;
- leftover v1 tree manifests;
- duplicate vault ids;
- free inodes on each vault filesystem (error below 1000, warning below 5%);
  on XFS-like filesystems without a fixed inode limit it says so.

It does not verify content hashes because format 2 does not store them.
`--fix` quarantines orphan sidecars, stale temp files and leftover tree
manifests into `.meta/quarantine/<timestamp>/`.

Exit codes: `0` clean, `1` warnings, `2` errors.

## Configuration

The user config lives at `~/.config/data-manager/config.json`:

```json
{
  "version": 1,
  "default_vault": "/home/zik/vault",
  "vaults": ["/home/zik/vault", "/mnt/backup/vault"]
}
```

Environment overrides:

- `DATA_CONFIG` — config file path;
- `DATA_VAULT` — use only this vault;
- `DATA_VAULTS` — colon-separated ad-hoc vault list.

## Library

`pkg/vault` is the public Go API. It exposes `Open`, `OpenDefault`, `OpenAll`,
`ScanEntries`, `NewEmpty`, `ImportPath`, `AdoptPath`, `Unadopt`, `Resolve` and
the entry types. The `internal/*` trees stay private to the CLI.

```go
v, err := vault.OpenDefault()
entry, err := v.AdoptPath("~/journal", vault.AdoptOptions{
    Name: "journal",
    Tags: []string{"app:journal"},
})
```

## Notes and limitations

- There are no content hashes: no bit-rot verification and no dedupe command.
- `data merge` trusts UUID identity and does not compare content.
- Editing or deleting the real file in yazi affects the stored data.
- File modes and mtimes are preserved; ACLs and extended attributes are not.
- Symlinks are preserved and never followed during recursive imports. Special
  files (sockets, FIFOs, devices) are rejected.
- Directory sizes and file counts are computed by walking the tree, so `list`
  can be slower for huge directories.
- `data adopt` needs the source and the vault on one filesystem; otherwise it
  refuses and points at `data import --move`.
- Format 1 is not supported; run `data migrate` once.

## Development

```sh
go test ./...
go vet ./...
make build
```

The repository includes a `.mise.toml` pinning Go 1.27.4 for mise users.
`mise install` (or `mise use`) makes the `go` shim resolve locally.

The CLI is intentionally close to the standard library. The dashboard uses
Bubble Tea, Bubbles and Lip Gloss; the rest is Cobra, UUID, MIME sniffing and
file locking.
