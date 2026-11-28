# data-manager

`data` is a small CLI for a personal, UUID-addressed data vault. It stores files
and whole directory trees as blobs and keeps the original names, tags and
hashes in a hidden `.meta` directory.

```
data import ~/Downloads/report.pdf
# 019b2c3d-...

data get 019b2c3d-...
# /home/zik/vault/019b2c3d-...

data open 019b2c3d-...
```

Directory imports are blobs too:

```
data import ~/projects/my-app
# vault/<uuid>/ is the project tree, filenames preserved
cd "$(data get <uuid>)"
```

## Features

- UUIDv7-named blobs; original names and extensions are metadata.
- Files and directory trees; contents are copied as-is, symlinks preserved.
- SHA-256 integrity checks, directory tree manifests, and `data doctor`.
- Multiple vaults with a union view and safe `data merge`.
- Soft delete to a trash, restore, and `data gc`.
- Tags, search, prefixes, JSON output, shell completion and optional `fzf` picker.
- Interactive dashboard (`data -i`) for browsing and managing blobs.
- Yazi multi-select picker for `data import --pick` and dashboard adds.
- Extension filters in `data list` and `data find`.
- `data open` launches yazi when it is available.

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
data get <id>                # path to the raw blob
data view <id>               # pretty path for scripts / external tools
data open <id>               # open in yazi (or a GUI file manager)
data open --app <id>         # open with the default application
data export <id> ~/Desktop   # copy out under the original name
data -i                      # interactive dashboard
```

`data import` prints the blob id to stdout. Human-readable progress goes to
stderr, so scripts can use the id directly.

### New empty blobs

`data new` creates an empty file blob. Without `--name`, its display name is
the same UUID as its id:

```sh
id=$(data new)
path=$(data get "$id")
cp something "$path"
data rehash "$id"

data new --name notes.txt          # display name and export name are notes.txt
data new --dir --name project      # empty directory blob
```

A new file is created with mode `0600`, a new directory with `0700`. Until you
write into it, the blob is empty and `data export <id>` uses the display name
(or the UUID if no name was given).

### Picking files with yazi

```sh
data import --pick
data import --pick ~/Downloads
```

Yazi opens as a picker. Select one or more files/directories with Space and
press Enter to import all of them. `--tag`, `--note`, `--move` and `--dedupe`
still apply to the batch.

### Filtering by extension

```sh
data list --ext pdf
data list --ext .pdf,.md
data find report --ext pdf
```

The extension is matched case-insensitively; the leading dot is optional.

## Vault format

```
vault/
├── .meta/
│   ├── config.json           # format version, vault id, name
│   ├── entries/<uuid>.json   # metadata for each blob
│   ├── trees/<uuid>.json     # manifest for directory blobs
│   ├── trash/<uuid>/         # soft-deleted blobs
│   └── tmp/                  # atomic imports
├── <uuid>                    # file blob
└── <uuid>/                   # directory blob
    ├── go.mod
    └── ...
```

- A blob id is a UUIDv7 and never changes.
- File blobs store `size`, `sha256`, `mime`, mode and timestamps.
- Directory blobs store a manifest with per-file hashes, modes and symlink
  targets; `tree_sha256` identifies the whole tree.
- Metadata is written atomically. Imports are copied into `.meta/tmp` and
  renamed into place.
- A vault is a normal directory: it can be copied, backed up, or synced. Because
  blobs are UUID-named, two vaults can even be merged with `cp -n`; `data merge`
  does it safely and verifies content.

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
imports go to the default vault unless `--vault` is given. Merge never
overwrites: the same UUID with different content is reported as a conflict.

## Opening files and extensions

Blobs have no extension. The original name and MIME type are stored in the
entry. `data open` uses yazi by default when it is installed and the command is
running in a terminal. It creates a disposable symlink in the cache with the
original name:

```
~/.cache/data-manager/open/<uuid>/report.pdf -> ~/vault/<uuid>
```

Yazi, a GUI file manager or `xdg-open` therefore see a normal `report.pdf`.
Directory blobs are opened directly because the names inside are already
preserved. `data open --raw` opens the actual UUID path, and `data get` always
returns the raw path. `data open --app` uses the default application,
`--with APP` a specific one, and `--print` prints the path that would be opened.

`data view` is the script-friendly version of that:

```sh
data view <id>          # pretty path with the original name/extension
data view --raw <id>    # raw UUID path, same as data get
```

For directories both forms return the real directory path.

`FILE_MANAGER` overrides the default opener. If yazi is absent, the command
falls back to Nautilus, Dolphin, Thunar, Nemo or `xdg-open`.

The presentation symlink is not a copy. In-place edits are visible, but editors
that save by replacing the file may replace the symlink instead of the blob.
For reliable editing use `data export`, edit, `data import --move`, or edit
`$(data get <id>)` and run `data rehash <id>`. Rehash is also needed after
intentional edits to directory blobs.

## Dashboard

```sh
data -i
```

`data -i` opens a full-screen dashboard over all registered vaults. It shows
the same metadata as `data list` and lets you manage blobs without leaving the
terminal:

```
↑/k ↓/j     move
g / G       top / bottom
enter / o   open in yazi
O           open the raw UUID path in yazi
a           import with yazi (space selects multiple)
A           import by typed path
n / N       new empty file / directory
d / D       move to trash / delete permanently
u           undo the last soft delete
r           rename
t           edit tags
m           edit note
x           export
R           rehash
v           cycle the default vault
/           filter
s           cycle sort
Ctrl+r      refresh
?           help
q           quit
```

`a` launches yazi as a picker: select any number of files or directories with
Space and press Enter. `A` is the manual path prompt. Imports and exports run in
the background with a spinner. `--no-color` and `NO_COLOR` are respected. The
dashboard needs an interactive terminal.

## Commands

```
data -i [--no-color]             # interactive dashboard
data init [path] [--name NAME] [--default]
data new [--name NAME] [--dir] [-t TAG] [-m NOTE] [--vault V]
data import [--pick [start-dir]] | <file|dir|->... [-t TAG] [-m NOTE] [--name NAME] [--move] [--dedupe] [--vault V]
data get <id|prefix> [--vault V]
data view <id|prefix> [--raw] [--vault V]
data open <id|prefix> [--app] [--with APP] [--raw] [--print] [--vault V]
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
data rehash <id|prefix> [--vault V]
data vault add|remove|list|use ...
data merge [vault...] [--all] [--into V] [--dry-run]
data doctor [--quick] [--fix]
data gc [--older 30d] [--dry-run] [--yes]
data dedupe
data stats
data recent [--limit N]
data pick [--open] [--app]
data completion bash|zsh|fish
data version
```

Global flags: `--json`, `--quiet`, `--no-color`.

## Doctor

By default `data doctor` checks every blob, including content hashes. `--quick`
skips hashing. It reports:

- invalid metadata and mismatched vault/entry ids;
- missing blobs, kind or size mismatches, hash mismatches;
- missing or broken directory tree manifests and modified trees;
- orphan blobs, orphan manifests and entries without data;
- conflicting UUIDs across vaults and duplicate content;
- stale temporary files and unmanaged files at the vault root.

`--fix` only does safe repairs: quarantines orphans into
`.meta/quarantine/<timestamp>/`, removes stale temp files and never deletes
hash-mismatched data. The report reflects the pre-fix state, so run
`data doctor` again after a repair. Exit codes: `0` clean, `1` warnings,
`2` errors.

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
- `DATA_CACHE` — cache directory;
- `DATA_VAULT` — use only this vault;
- `DATA_VAULTS` — colon-separated ad-hoc vault list.

## Notes and limitations

- SHA-256 is an integrity/consistency tool, not a signature. Someone with write
  access can change both a blob and its metadata. Encryption is not implemented.
- File modes and mtimes are preserved; ACLs and extended attributes are not.
- Symlinks are preserved and never followed during recursive imports. Special
  files (sockets, FIFOs, devices) are rejected.
- The presentation cache is disposable and can be cleaned by `data gc`.
- `dedupe` reports duplicate content; it does not delete anything.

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
