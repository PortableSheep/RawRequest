#!/bin/bash
# RawRequest Installation Script (macOS and Linux)
# 
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.sh | bash
#
# Or with a specific version:
#   curl -fsSL https://raw.githubusercontent.com/portablesheep/RawRequest/main/scripts/install.sh | bash -s -- v1.0.0

set -e

REPO="portablesheep/RawRequest"
VERSION="${1:-latest}"
INSTALL_DIR="/Applications"
BIN_DIR="${RAWREQUEST_BIN_DIR:-}"

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

trap 'echo -e "\n${RED}Error: Installation failed at line $LINENO. Run with \"bash -x\" for details.${NC}" >&2' ERR

echo -e "${GREEN}Installing RawRequest...${NC}"

# Linux: the tarball holds one binary, a menu entry and an icon. Everything
# goes under the home folder, so no sudo is needed.
install_linux() {
    local arch
    case "$(uname -m)" in
        x86_64|amd64) arch="amd64" ;;
        aarch64|arm64) arch="arm64" ;;
        *)
            echo -e "${RED}Error: there is no Linux build for $(uname -m).${NC}"
            echo "Build from source: https://github.com/${REPO}#development"
            exit 1
            ;;
    esac

    local base="${RAWREQUEST_DOWNLOAD_BASE:-https://github.com/${REPO}/releases}"
    if [ "$VERSION" = "latest" ]; then
        VERSION=$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | grep '"tag_name"' | sed -E 's/.*"([^"]+)".*/\1/')
        if [ -z "$VERSION" ]; then
            echo -e "${RED}Error: Could not determine latest version.${NC}"
            exit 1
        fi
    fi
    VERSION="v${VERSION#v}"
    echo "Version: $VERSION"

    local name="RawRequest-${VERSION}-linux-${arch}"
    local tmp
    tmp=$(mktemp -d)
    trap "rm -rf '$tmp'" EXIT

    echo "Downloading ${name}.tar.gz..."
    if ! curl -fsSL "${base}/download/${VERSION}/${name}.tar.gz" -o "$tmp/${name}.tar.gz"; then
        echo -e "${RED}Error: ${VERSION} has no Linux download for ${arch}.${NC}"
        echo "Releases: https://github.com/${REPO}/releases (build from source: https://github.com/${REPO}#development)"
        exit 1
    fi

    # Check the download against the release's checksum list.
    if curl -fsSL "${base}/download/${VERSION}/SHA256SUMS.txt" -o "$tmp/SHA256SUMS.txt" 2>/dev/null && command -v sha256sum >/dev/null 2>&1; then
        local want got
        want=$(awk -v f="${name}.tar.gz" '{ n = $2; sub(/^\*/, "", n); sub(/^\.\//, "", n); if (n == f) { print $1; exit } }' "$tmp/SHA256SUMS.txt")
        got=$(sha256sum "$tmp/${name}.tar.gz" | cut -d' ' -f1)
        if [ -z "$want" ]; then
            echo -e "${YELLOW}Warning: the checksum list does not mention this download; not verified.${NC}"
        elif [ "$want" != "$got" ]; then
            echo -e "${RED}Error: the download does not match its published checksum.${NC}"
            exit 1
        else
            echo "Checksum verified."
        fi
    else
        echo -e "${YELLOW}Warning: could not check the download (no checksum list or no sha256sum).${NC}"
    fi

    tar -xzf "$tmp/${name}.tar.gz" -C "$tmp"
    local src="$tmp/${name}"
    if [ ! -f "$src/rawrequest" ]; then
        echo -e "${RED}Error: the download does not contain the rawrequest binary.${NC}"
        exit 1
    fi

    local bin_dir="${BIN_DIR:-$HOME/.local/bin}"
    local data_dir="${XDG_DATA_HOME:-$HOME/.local/share}"
    mkdir -p "$bin_dir" "$data_dir/applications" "$data_dir/icons/hicolor/512x512/apps"
    install -m 0755 "$src/rawrequest" "$bin_dir/rawrequest"
    install -m 0644 "$src/rawrequest.png" "$data_dir/icons/hicolor/512x512/apps/rawrequest.png"
    sed -e "s|^Exec=rawrequest|Exec=$bin_dir/rawrequest|" "$src/rawrequest.desktop" > "$data_dir/applications/rawrequest.desktop"
    chmod 0644 "$data_dir/applications/rawrequest.desktop"
    command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$data_dir/applications" >/dev/null 2>&1 || true

    echo -e "${GREEN}RawRequest ${VERSION} installed to $bin_dir/rawrequest${NC}"
    if command -v ldconfig >/dev/null 2>&1 && ! ldconfig -p 2>/dev/null | grep -q 'libwebkit2gtk-4\.1'; then
        echo -e "${YELLOW}RawRequest needs GTK 3 and WebKitGTK 4.1, which do not seem to be installed:${NC}"
        echo "  Debian/Ubuntu:  sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0"
        echo "  Fedora:         sudo dnf install gtk3 webkit2gtk4.1"
        echo "  Arch:           sudo pacman -S gtk3 webkit2gtk-4.1"
    fi
    if [[ ":$PATH:" != *":$bin_dir:"* ]]; then
        echo -e "${YELLOW}$bin_dir is not on your PATH. Add this to your shell profile:${NC}"
        echo "  export PATH=\"$bin_dir:\$PATH\""
    fi
    echo "Run 'rawrequest' to open the app, or 'rawrequest help' for the command line."
}

# Check OS
if [[ "$OSTYPE" == "linux"* ]]; then
    install_linux
    exit 0
fi
if [[ "$OSTYPE" != "darwin"* ]]; then
    echo -e "${RED}Error: This installer supports macOS and Linux.${NC}"
    echo "For Windows, use the PowerShell installer:"
    echo "  irm https://raw.githubusercontent.com/${REPO}/main/scripts/install.ps1 | iex"
    exit 1
fi

if [ -z "$BIN_DIR" ]; then
    for candidate in /usr/local/bin /opt/homebrew/bin "$HOME/.local/bin"; do
        if [[ ":$PATH:" == *":$candidate:"* ]]; then
            BIN_DIR="$candidate"
            break
        fi
    done
fi

if [ -z "$BIN_DIR" ]; then
    BIN_DIR="/usr/local/bin"
fi

USE_SUDO=1
if [[ "$BIN_DIR" == "$HOME/"* ]]; then
    USE_SUDO=0
fi

run_install_cmd() {
    if [ "$USE_SUDO" -eq 1 ]; then
        sudo "$@"
    else
        "$@"
    fi
}

# Get latest version if not specified
if [ "$VERSION" = "latest" ]; then
    VERSION=$(curl -s "https://api.github.com/repos/${REPO}/releases/latest" | grep '"tag_name"' | sed -E 's/.*"([^"]+)".*/\1/')
    if [ -z "$VERSION" ]; then
        echo -e "${RED}Error: Could not determine latest version.${NC}"
        exit 1
    fi
fi

echo "Version: $VERSION"

# Create temp directory
TMP_DIR=$(mktemp -d)
trap "rm -rf $TMP_DIR" EXIT

# Download
TARBALL_URL="https://github.com/${REPO}/releases/download/${VERSION}/RawRequest-${VERSION}-macos-universal.tar.gz"
echo "Downloading from: $TARBALL_URL"
curl -fsSL "$TARBALL_URL" -o "$TMP_DIR/rawrequest.tar.gz"

# Extract
echo "Extracting..."
tar -xzf "$TMP_DIR/rawrequest.tar.gz" -C "$TMP_DIR"

# Find the app
APP_PATH=$(find "$TMP_DIR" -name "RawRequest.app" -type d | head -1)
if [ -z "$APP_PATH" ]; then
    echo -e "${RED}Error: RawRequest.app not found in archive.${NC}"
    exit 1
fi

# Install
echo "Installing to $INSTALL_DIR..."
if [ -d "$INSTALL_DIR/RawRequest.app" ]; then
    echo -e "${YELLOW}Removing existing installation...${NC}"
    rm -rf "$INSTALL_DIR/RawRequest.app"
fi

cp -R "$APP_PATH" "$INSTALL_DIR/"

# Remove quarantine attribute
xattr -dr com.apple.quarantine "$INSTALL_DIR/RawRequest.app" 2>/dev/null || true

# Install the standalone CLI binary as a real file (not a symlink into
# the app bundle). Symlinking into the bundle causes macOS LaunchServices
# to register the CLI/MCP child as the bundle's running instance, which
# in turn prevents the GUI from launching while the MCP is alive
# (e.g. when Claude is running). See internal/migrations/m0001_cli_real_file_darwin.go.
run_install_cmd mkdir -p "$BIN_DIR"
CLI_DEST="$BIN_DIR/rawrequest"

# Prefer the standalone CLI binary shipped at the top level of the
# tarball. Fall back to the binary inside the app bundle for older
# tarballs or dev installs that didn't include the standalone copy.
STANDALONE_CLI="$(find "$TMP_DIR" -maxdepth 3 -type f -name "rawrequest" ! -path "*RawRequest.app*" | head -1)"
if [ -z "$STANDALONE_CLI" ] || [ ! -f "$STANDALONE_CLI" ]; then
    STANDALONE_CLI="$INSTALL_DIR/RawRequest.app/Contents/MacOS/RawRequest"
    echo -e "${YELLOW}Standalone CLI not found in tarball; copying from app bundle.${NC}"
fi
if [ ! -f "$STANDALONE_CLI" ]; then
    echo -e "${RED}Error: CLI binary not found (tried tarball and app bundle).${NC}"
    exit 1
fi

echo "Installing CLI binary to $CLI_DEST..."
if [ -L "$CLI_DEST" ] || [ -e "$CLI_DEST" ]; then
    run_install_cmd rm -f "$CLI_DEST"
fi
run_install_cmd install -m 0755 "$STANDALONE_CLI" "$CLI_DEST"
# Strip any quarantine attribute that may have been inherited from the
# downloaded tarball so the binary can be exec'd without Gatekeeper friction.
run_install_cmd xattr -d com.apple.quarantine "$CLI_DEST" 2>/dev/null || true

# Re-sign the standalone CLI with a distinct ad-hoc identifier so macOS
# LaunchServices does not conflate a long-lived `rawrequest mcp` child with
# the GUI bundle (CFBundleIdentifier=dev.rawrequest.app). When the
# identifiers collide, GUI launches of RawRequest.app are routed to the
# headless child and time out. See
# internal/migrations/m0002_cli_distinct_identifier_darwin.go.
if command -v codesign >/dev/null 2>&1; then
    run_install_cmd codesign --force --sign - --identifier dev.rawrequest.cli "$CLI_DEST" >/dev/null 2>&1 || \
        echo -e "${YELLOW}Warning:${NC} ad-hoc resigning $CLI_DEST failed; the migration will retry on first GUI launch."
fi

# Verify the bundle's main executable still exists for GUI launches.
BUNDLE_BIN="$INSTALL_DIR/RawRequest.app/Contents/MacOS/RawRequest"
if [ ! -x "$BUNDLE_BIN" ]; then
    echo -e "${RED}Error: app bundle binary not found at $BUNDLE_BIN${NC}"
    echo "The app bundle may be incomplete. Try reinstalling."
    exit 1
fi

# Install a service launcher command for split architecture workflows.
SERVICE_CMD="$BIN_DIR/rawrequest-service"
SERVICE_SCRIPT="$TMP_DIR/rawrequest-service"
cat > "$SERVICE_SCRIPT" << 'EOF'
#!/bin/bash
set -euo pipefail
exec "__RAWREQUEST_CLI_DEST__" service "$@"
EOF
sed -i.bak "s|__RAWREQUEST_CLI_DEST__|$CLI_DEST|g" "$SERVICE_SCRIPT"
rm -f "$SERVICE_SCRIPT.bak"
chmod +x "$SERVICE_SCRIPT"
echo "Creating service launcher at $SERVICE_CMD..."
run_install_cmd install -m 755 "$SERVICE_SCRIPT" "$SERVICE_CMD"

echo -e "${GREEN}✓ RawRequest installed successfully!${NC}"
echo ""
echo "To open RawRequest:"
echo "  open /Applications/RawRequest.app"
echo ""
echo "CLI usage:"
echo "  rawrequest run api.http -n login"
echo "  rawrequest mcp"
echo "  rawrequest service"
echo "  rawrequest-service"

# Verify the CLI is actually discoverable in the user's default login shell.
# The install-time bash PATH may differ from the user's interactive shell.
USER_SHELL="${SHELL:-/bin/zsh}"
if ! "$USER_SHELL" -lc "command -v rawrequest" >/dev/null 2>&1; then
    echo ""
    echo -e "${YELLOW}Warning:${NC} rawrequest is not on PATH in your shell ($(basename "$USER_SHELL"))."
    echo "The CLI binary was installed at: $CLI_DEST"
    echo ""
    SHELL_NAME="$(basename "$USER_SHELL")"
    case "$SHELL_NAME" in
        zsh)
            PROFILE="$HOME/.zshrc"
            ;;
        bash)
            PROFILE="$HOME/.bash_profile"
            ;;
        fish)
            PROFILE="$HOME/.config/fish/config.fish"
            ;;
        *)
            PROFILE="your shell profile"
            ;;
    esac
    if [ "$SHELL_NAME" = "fish" ]; then
        echo "Add this to $PROFILE:"
        echo "  fish_add_path $BIN_DIR"
    else
        echo "Add this to $PROFILE:"
        echo "  export PATH=\"$BIN_DIR:\$PATH\""
    fi
    echo ""
    echo "Then restart your terminal or run:"
    if [ "$SHELL_NAME" = "fish" ]; then
        echo "  source $PROFILE"
    else
        echo "  source $PROFILE"
    fi
fi
echo ""
echo "Or find it in your Applications folder."
