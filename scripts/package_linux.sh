#!/usr/bin/env bash
# Packages a Linux build as a tarball and a .deb.
#
#   scripts/package_linux.sh <version> [arch]     e.g. 1.4.0 amd64
#
# Expects build/bin/RawRequest from:
#   wails build -platform linux/<arch> -tags webkit2_41
# Writes to dist/releases:
#   RawRequest-v<version>-linux-<arch>.tar.gz
#   rawrequest_<version>_<arch>.deb        (only where dpkg-deb is installed)
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <version> [arch]" >&2
  exit 1
fi

VERSION="${1#v}"
ARCH="${2:-amd64}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BINARY="${RAWREQUEST_LINUX_BINARY:-$ROOT/build/bin/RawRequest}"
OUT="$ROOT/dist/releases"
NAME="RawRequest-v$VERSION-linux-$ARCH"

if [[ ! "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+~][0-9A-Za-z.+~-]+)?$ ]]; then
  echo "Not a version: $1" >&2
  exit 1
fi
if [[ ! -f "$BINARY" ]]; then
  echo "Missing $BINARY. Run 'wails build -platform linux/$ARCH -tags webkit2_41' first." >&2
  exit 1
fi

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$OUT"

desktop_entry() { # $1 = what Exec and Icon point at
  cat <<DESKTOP
[Desktop Entry]
Type=Application
Name=RawRequest
GenericName=HTTP Client
Comment=Code-first HTTP client for .http files
Exec=$1
Icon=$2
Terminal=false
Categories=Development;WebDevelopment;
StartupWMClass=RawRequest
DESKTOP
}

# ---- tarball: unpack anywhere, or let scripts/install.sh place the files ----
TAR_DIR="$WORK/$NAME"
mkdir -p "$TAR_DIR"
install -m 0755 "$BINARY" "$TAR_DIR/rawrequest"
install -m 0644 "$ROOT/build/appicon.png" "$TAR_DIR/rawrequest.png"
install -m 0644 "$ROOT/LICENSE" "$TAR_DIR/LICENSE"
desktop_entry rawrequest rawrequest > "$TAR_DIR/rawrequest.desktop"
cat > "$TAR_DIR/README.txt" <<README
RawRequest $VERSION for Linux ($ARCH)

  ./rawrequest                    open the app
  ./rawrequest run api.http       run requests from a terminal
  ./rawrequest help               everything else

The app window needs GTK 3 and WebKitGTK 4.1:
  Debian/Ubuntu:  sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0
  Fedora:         sudo dnf install gtk3 webkit2gtk4.1
  Arch:           sudo pacman -S gtk3 webkit2gtk-4.1
Both are needed for the command line too: the binary links against them.

To install for your user (binary, menu entry and icon):
  curl -fsSL https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.sh | bash
README
tar -C "$WORK" -czf "$OUT/$NAME.tar.gz" --owner=0 --group=0 --numeric-owner "$NAME" 2>/dev/null \
  || tar -C "$WORK" -czf "$OUT/$NAME.tar.gz" "$NAME" # bsdtar has no --owner
echo "Wrote $OUT/$NAME.tar.gz"

# ---- .deb ----
if ! command -v dpkg-deb >/dev/null 2>&1; then
  echo "dpkg-deb is not installed; skipping the .deb" >&2
  exit 0
fi

DEB="$WORK/deb"
mkdir -p "$DEB/DEBIAN" "$DEB/usr/bin" "$DEB/usr/share/applications" \
  "$DEB/usr/share/icons/hicolor/512x512/apps" "$DEB/usr/share/doc/rawrequest"
install -m 0755 "$BINARY" "$DEB/usr/bin/rawrequest"
install -m 0644 "$ROOT/build/appicon.png" "$DEB/usr/share/icons/hicolor/512x512/apps/rawrequest.png"
install -m 0644 "$ROOT/LICENSE" "$DEB/usr/share/doc/rawrequest/copyright"
desktop_entry /usr/bin/rawrequest rawrequest > "$DEB/usr/share/applications/rawrequest.desktop"
chmod 0644 "$DEB/usr/share/applications/rawrequest.desktop"

SIZE_KB="$(du -sk "$DEB/usr" | cut -f1)"
cat > "$DEB/DEBIAN/control" <<CONTROL
Package: rawrequest
Version: $VERSION
Section: devel
Priority: optional
Architecture: $ARCH
Depends: libc6, libgtk-3-0 | libgtk-3-0t64, libwebkit2gtk-4.1-0
Installed-Size: $SIZE_KB
Maintainer: RawRequest <contact@rawrequest.dev>
Homepage: https://rawrequest.dev
Description: Code-first HTTP client for .http files
 Write requests in .http files and run them from a desktop app, a terminal
 or an AI assistant. Includes a mock server, load testing and importers for
 Postman, Insomnia, Bruno and OpenAPI.
CONTROL

DEB_FILE="$OUT/rawrequest_${VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group --build "$DEB" "$DEB_FILE" >/dev/null
echo "Wrote $DEB_FILE"
