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

## Install

Requirements: Go 1.27+.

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
data open <id>               # reveal in the file manager
data open --app <id>         # open with the default application
data export <id> ~/Desktop   # copy out under the original name
```

`data import` prints the blob id to stdout. Human-readable progress goes to
stderr, so scripts can use the id directly.

### New empty blobs

`data new` creates an empty file blob whose display name is the same UUID as
its id:

```sh
id=$(data new)
path=$(data get "$id")
cp something "$path"
data rehash "$id"

data new --dir        # empty directory blob, named after its id
```

A new file is created with mode `0600`, a new directory with `0700`. Until you
write into it, the blob is empty and `data export <id>` uses the UUID as the
filename.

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
entry. `data open` creates a disposable symlink in the cache with the original
name:

```
~/.cache/data-manager/open/<uuid>/report.pdf -> ~/vault/<uuid>
```

The file manager and `xdg-open` therefore see a normal `report.pdf`. Directory
blobs are opened directly because the names inside are already preserved.
`data open --raw` reveals the actual UUID path, and `data get` always returns
the raw path.

The presentation symlink is not a copy. In-place edits are visible, but editors
that save by replacing the file may replace the symlink instead of the blob.
For reliable editing use `data export`, edit, `data import --move`, or edit
`$(data get <id>)` and run `data rehash <id>`. Rehash is also needed after
intentional edits to directory blobs.

## Commands

```
data init [path] [--name NAME] [--default]
data new [--dir] [-t TAG] [-m NOTE] [--vault V]
data import <file|dir|->... [-t TAG] [-m NOTE] [--name NAME] [--move] [--dedupe] [--vault V]
data get <id|prefix> [--vault V]
data open <id|prefix> [--app] [--with APP] [--raw] [--print] [--vault V]
data list [--tag T] [--kind file|dir] [--vault V] [--sort KEY] [--limit N] [--ids] [--long]
data show <id|prefix> [--json] [--vault V]
data cat <id|prefix> [--vault V]
data export <id|prefix> [dest] [--force] [--vault V]
data rename <id|prefix> <name> [--vault V]
data find <query> [--tag T] [--kind file|dir] [--vault V]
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

The code is intentionally close to the standard library: Cobra, UUID, MIME
sniffing and file locking are the only external dependencies.
