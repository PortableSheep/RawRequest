#!/usr/bin/env bash
# Writes the Windows package-manager manifests for a release.
#
#   scripts/package_manifests.sh <version> <artifacts-dir> [out-dir]
#
# Reads, from <artifacts-dir>:
#   RawRequest-<version>-windows-portable.zip    -> Scoop
#   RawRequest-<version>-windows-setup.exe       -> winget
# Writes to [out-dir] (default: <artifacts-dir>):
#   rawrequest.json                               Scoop manifest
#   winget-manifests-<version>.zip                three files for microsoft/winget-pkgs
# A missing input only skips its manifest.
set -euo pipefail

if [[ $# -lt 2 ]]; then
  echo "Usage: $0 <version> <artifacts-dir> [out-dir]" >&2
  exit 1
fi

VERSION="${1#v}"
ARTIFACTS="$(cd "$2" && pwd)"
OUT="${3:-$ARTIFACTS}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

REPO_URL="https://github.com/portablesheep/RawRequest"
DOWNLOAD="$REPO_URL/releases/download/v$VERSION"
DESCRIPTION="Code-first HTTP client for .http files: desktop app, CLI and MCP server"

if [[ ! "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]]; then
  echo "Not a version: $1" >&2
  exit 1
fi

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

# ---- Scoop ----
ZIP="RawRequest-$VERSION-windows-portable.zip"
if [[ -f "$ARTIFACTS/$ZIP" ]]; then
  HASH="$(sha256 "$ARTIFACTS/$ZIP")"
  cat > "$OUT/rawrequest.json" <<JSON
{
    "version": "$VERSION",
    "description": "$DESCRIPTION",
    "homepage": "https://rawrequest.dev",
    "license": "MIT",
    "notes": "The app window uses the Microsoft Edge WebView2 Runtime, which Windows 11 includes.",
    "architecture": {
        "64bit": {
            "url": "$DOWNLOAD/$ZIP",
            "hash": "$HASH"
        }
    },
    "bin": [
        [
            "RawRequest.exe",
            "rawrequest"
        ]
    ],
    "shortcuts": [
        [
            "RawRequest.exe",
            "RawRequest"
        ]
    ],
    "checkver": {
        "github": "$REPO_URL"
    },
    "autoupdate": {
        "architecture": {
            "64bit": {
                "url": "$REPO_URL/releases/download/v\$version/RawRequest-\$version-windows-portable.zip"
            }
        },
        "hash": {
            "url": "\$baseurl/SHA256SUMS.txt"
        }
    }
}
JSON
  echo "Wrote $OUT/rawrequest.json"
else
  echo "No $ZIP; skipping the Scoop manifest" >&2
fi

# ---- winget ----
SETUP="RawRequest-$VERSION-windows-setup.exe"
if [[ -f "$ARTIFACTS/$SETUP" ]]; then
  HASH="$(sha256 "$ARTIFACTS/$SETUP" | tr '[:lower:]' '[:upper:]')"
  ID="PortableSheep.RawRequest"
  SCHEMA="1.6.0"
  WORK="$(mktemp -d)"
  trap 'rm -rf "$WORK"' EXIT
  DIR="$WORK/manifests/p/PortableSheep/RawRequest/$VERSION"
  mkdir -p "$DIR"

  cat > "$DIR/$ID.yaml" <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.version.$SCHEMA.schema.json
PackageIdentifier: $ID
PackageVersion: $VERSION
DefaultLocale: en-US
ManifestType: version
ManifestVersion: $SCHEMA
YAML

  cat > "$DIR/$ID.installer.yaml" <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.installer.$SCHEMA.schema.json
PackageIdentifier: $ID
PackageVersion: $VERSION
InstallerType: nullsoft
Scope: machine
InstallModes:
- interactive
- silent
UpgradeBehavior: install
Commands:
- rawrequest
Installers:
- Architecture: x64
  InstallerUrl: $DOWNLOAD/$SETUP
  InstallerSha256: $HASH
ManifestType: installer
ManifestVersion: $SCHEMA
YAML

  cat > "$DIR/$ID.locale.en-US.yaml" <<YAML
# yaml-language-server: \$schema=https://aka.ms/winget-manifest.defaultLocale.$SCHEMA.schema.json
PackageIdentifier: $ID
PackageVersion: $VERSION
PackageLocale: en-US
Publisher: PortableSheep
PublisherUrl: https://github.com/portablesheep
PublisherSupportUrl: $REPO_URL/issues
PackageName: RawRequest
PackageUrl: https://rawrequest.dev
License: MIT
LicenseUrl: $REPO_URL/blob/main/LICENSE
ShortDescription: $DESCRIPTION
Moniker: rawrequest
Tags:
- api
- cli
- developer-tools
- http
- http-client
- mcp
- rest
ReleaseNotesUrl: $REPO_URL/releases/tag/v$VERSION
ManifestType: defaultLocale
ManifestVersion: $SCHEMA
YAML

  rm -f "$OUT/winget-manifests-$VERSION.zip"
  (cd "$WORK" && zip -qr "$OUT/winget-manifests-$VERSION.zip" manifests)
  echo "Wrote $OUT/winget-manifests-$VERSION.zip"
else
  echo "No $SETUP; skipping the winget manifests" >&2
fi
