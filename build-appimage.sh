#!/usr/bin/env bash
# Build a self-contained AppImage of the Median XL launcher.
#
# Bundles the launcher binary (assets are embedded in it) and its
# shared-library deps (SDL3/SDL3_ttf/SDL3_image + transitive) so it runs on
# any x86-64 Linux without installing those. wine itself is NOT bundled — the
# launcher shells out to the system `wine`, which must be installed separately.
#
# SDL3 is loaded via purego's dlopen at RUNTIME, so libSDL3*.so never appear in
# the binary's ldd output — they (and their transitive deps) are bundled
# explicitly below.
#
# We bundle libs manually (ldd + cp) rather than via linuxdeploy, because
# linuxdeploy's bundled strip chokes on modern .relr.dyn sections. appimagetool
# (cached in build/) only does the final squashfs packaging.
# Run an AppImage tool with FUSE, or extract-and-run if FUSE is unavailable.
set -euo pipefail
cd "$(dirname "$0")"

VERSION="$(git describe --tags --always 2>/dev/null || echo dev)"
APPNAME="mxl-launcher"
OUT="$APPNAME-$VERSION-x86_64.AppImage"
APPDIR=AppDir

echo "==> building binary"
mkdir -p build
go build -trimpath -ldflags "-s -w" -o "build/$APPNAME" ./cmd/mxl-launcher

echo "==> assembling AppDir"
rm -rf "$APPDIR"
mkdir -p "$APPDIR/usr/bin" "$APPDIR/usr/lib"
cp "build/$APPNAME" "$APPDIR/usr/bin/$APPNAME"
cp "packaging/mxl-launcher.desktop" "$APPDIR/$APPNAME.desktop"
cp assets/icon.png "$APPDIR/$APPNAME.png"

licenses="$APPDIR/usr/share/doc/$APPNAME"
mkdir -p "$licenses"
weld="$(go list -m -f '{{.Dir}}' github.com/metalgrid/weld)"
cp LICENSE NOTICE assets/fonts/OFL-1.1.txt "$weld/THIRD_PARTY_NOTICES.md" "$licenses/"
cp "$weld/internal/icons/LICENSE.txt" "$licenses/Font-Awesome.txt"

echo "==> bundling shared libraries (no strip)"
# Copy a .so and every dependency its own ldd names (transitive deps). purego
# dlopens the SDL3 stack at runtime, so ldd on the Go binary won't list them;
# bundle_lib chases them by running ldd on each lib directly. ldd/grep can return
# non-zero on individual libs, so every pipeline is `|| true`-guarded to avoid
# aborting the whole bundle under `set -euo pipefail`.
bundle_lib() {  # $1 = path to an installed .so
  cp -L "$1" "$APPDIR/usr/lib/$(basename "$1")" 2>/dev/null || true
  local dep
  ldd "$1" 2>/dev/null | awk '/=> \// {print $3}' | grep -vE "$GLIBC_SKIP" | sort -u \
    | while read -r dep; do cp -L "$dep" "$APPDIR/usr/lib/$(basename "$dep")" 2>/dev/null || true; done || true
}
# Never bundle the core glibc set: the host loader and libc must come from
# the host (bundling libc makes AppRun's LD_LIBRARY_PATH hand the binary a
# mismatched libc -> GLIBC_PRIVATE symbol lookup errors on launch).
GLIBC_SKIP='ld-linux|linux-vdso|libc\.so|libm\.so|libpthread|libdl\.so|librt\.so|libresolv|libnss_|libutil|libanl|libBrokenLocale|libmvec|libcrypt|libgcc_s|libstdc\+\+'
ldd "build/$APPNAME" 2>/dev/null | awk '/=> \// {print $3}' | grep -vE "$GLIBC_SKIP" | sort -u \
  | while read -r lib; do bundle_lib "$lib"; done || true

# Explicit SDL3 runtime stack (dlopened by purego, invisible to the binary's
# ldd). Resolve each soname via ldconfig, then chase its transitive deps too.
for soname in libSDL3.so.0 libSDL3_image.so.0 libSDL3_ttf.so.0; do
  p="$(ldconfig -p | awk -v n="$soname" '$1==n && !found {print $NF; found=1}')"
  if [ -z "$p" ]; then
    echo "!! $soname not found on this build host — install sdl3 / sdl3_image / sdl3_ttf" >&2
    exit 1
  fi
  bundle_lib "$p"
done

echo "==> writing AppRun"
cat > "$APPDIR/AppRun" <<'EOF'
#!/bin/sh
# AppRun: set the bundled lib dir and launch the binary. $APPDIR is set by the
# AppImage runtime to the mount point; fall back to this script's dir otherwise.
HERE="${APPDIR:-$(cd "$(dirname "$0")" && pwd)}"
export LD_LIBRARY_PATH="$HERE/usr/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
exec "$HERE/usr/bin/mxl-launcher" "$@"
EOF
chmod +x "$APPDIR/AppRun"

echo "==> fetching appimagetool (cached in build/)"
[ -f build/appimagetool ] || \
  curl -fL -o build/appimagetool https://github.com/AppImage/AppImageKit/releases/download/continuous/appimagetool-x86_64.AppImage
chmod +x build/appimagetool

echo "==> packaging AppImage"
rm -f "$OUT"
APPIMAGE_EXTRACT_AND_RUN=1 ./build/appimagetool "$APPDIR" "$OUT"

echo "==> built: $OUT ($(du -h "$OUT" | cut -f1))"
