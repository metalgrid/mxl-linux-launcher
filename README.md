# mxl-launcher

A native Linux launcher for [Median XL](https://median-xl.com), the largest
and most popular Diablo II mod — built as a single self-contained binary on
a small custom SDL3 widget toolkit, no Electron, no browser engine.

![Median XL launcher screenshot](docs/screenshot.png)

## Features

* **Guided setup wizard** — creates a wine prefix (with the Windows-version
  tweak Median XL needs), locates your Diablo II install via the prefix
  registry or a folder picker, and installs the mod
* **Install / update from official channels** — stable and beta release
  channels with per-file SHA-1 verification; a **beta opt-in** checkbox in
  settings moves the install between channels
* **Mirror selection** — auto fan-out across the official mirrors or pin one
  as preferred, with automatic fallback
* **Optional unofficial HD graphics driver** ([d2gl-mxl 1.0.5]) installed
  transactionally: staged extraction, capped sizes, SHA-256 verification of
  the pinned release, stock files backed up, full rollback on failure — plus
  one-click restore
* **News feed** from the Median XL API
* **Runs anywhere** — HiDPI-native rendering under X11 and Wayland (including
  tiling compositors), custom cursors, window icon by app-id; optional native
  Wayland mode bypasses XWayland for the game itself

[d2gl-mxl 1.0.5]: https://github.com/GavinK88/d2gl-mxl-1.0/releases/tag/1.0.5

## Installation

Grab the latest `mxl-launcher-*-x86_64.AppImage` from releases, `chmod +x`
it, and run. The AppImage bundles its SDL3 stack; only **wine** is expected
on the system (plus Diablo II).

Requirements:

* Linux x86-64, glibc-based
* `wine` 11.10 or newer on `$PATH`
* A Diablo II install (classic + Lord of Destruction)

## Building from source

```sh
# Build the launcher binary (assets are embedded):
go build -o mxl-launcher ./cmd/mxl-launcher

# Run tests:
go test ./...

# Build an AppImage (needs build/linuxdeploy-appimage deps preinstalled;
# bundles SDL3/SDL3_ttf/SDL3_image automatically):
./build-appimage.sh
```

Building the binary requires Go 1.26+. Because SDL3 is loaded at runtime
via purego's dlopen (no cgo), compiling needs no SDL headers — but running
a locally built binary does need `libSDL3.so.0`, `libSDL3_ttf.so.0` and
`libSDL3_image.so.0` on the system. The AppImage takes care of that for end
users by bundling them.

## Repository layout

| Path | What |
|------|------|
| `cmd/mxl-launcher` | entry point |
| `internal/launcher` | domain logic: config, wine prefix management, manifest fetching/validation, installs, news |
| `internal/wizard` | setup wizard steps + dialogs |
| `internal/ui` | scene composition for this launcher |
| `pkg/uui` | reusable SDL3 widget toolkit package, importable outside this repo (`pkg/uui`) |
| `assets/` | embedded fonts/art; per-directory `SOURCE.md` documents provenance and licensing |

Text follows the window scale. The launcher renders glyphs at the current
pixel size after a resize, without stretching cached text.

## Licenses and attributions

Code is licensed under the [Apache License, Version 2.0](LICENSE).
Bundled third-party material keeps its own license — see [NOTICE](NOTICE)
and the provenance notes under [`assets/`](assets/SOURCE.md):

* **Font Awesome 6 Free** icons/fonts © Font Awesome — CC BY 4.0
* **Roboto Condensed** — Apache License 2.0 · **Metamorphous** (Sorkin Type Co) — SIL Open Font License 1.1
* **purego-sdl3** — public domain · **purego** — Apache License 2.0
* **Cursor artwork** — see `assets/cursors/SOURCE.md`
* **Median XL launcher assets** are used and redistributed with the written
  permission of the Median XL team.

Diablo, Diablo II and Diablo II: Resurrected are trademarks of Blizzard
Entertainment. This project is not affiliated with or endorsed by Blizzard
Entertainment or the Median XL team.
