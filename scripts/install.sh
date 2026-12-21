#!/bin/bash

# LocalEmbed Installer for Linux and macOS
# v1.2.0-dev

set -e

echo "------------------------------------------------"
echo " LocalEmbed Installer"
echo "------------------------------------------------"

OS="$(uname -s)"
ARCH="$(uname -m)"

install_linux() {
    echo "Detected Linux ($ARCH)..."
    if [ -f "/etc/redhat-release" ] || [ -f "/etc/almalinux-release" ]; then
        echo "RPM-based system detected. Building and installing RPM..."
        if command -v task >/dev/null 2>&1; then
            task rpm
            sudo dnf install -y build/rpmbuild/RPMS/x86_64/localembed-*.rpm
            echo "Installation complete via RPM."
            echo "Use 'sudo systemctl start localembed' to start the service."
        else
            echo "Error: 'task' command not found. Please install Taskfile first."
            exit 1
        fi
    else
        echo "Non-RPM Linux detected. Manual installation required."
        # Placeholder for other linux distros if needed
    fi
}

install_macos() {
    echo "Detected macOS ($ARCH)..."

    # Ensure Homebrew tools (go, task) are on PATH even under sudo
    export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"

    REPO_DIR="$(cd "$(dirname "$0")/.." && pwd)"
    cd "$REPO_DIR"

    REAL_USER="${SUDO_USER:-$USER}"
    REAL_HOME="$(dscl . -read "/Users/$REAL_USER" NFSHomeDirectory 2>/dev/null | awk '{print $2}')"
    if [ -z "$REAL_HOME" ]; then
        REAL_HOME="$HOME"
    fi
    REAL_UID="$(id -u "$REAL_USER")"

    run_as_user() {
        if [ "$(id -u)" -eq 0 ] && [ "$REAL_USER" != "root" ]; then
            sudo -u "$REAL_USER" env PATH="$PATH" HOME="$REAL_HOME" "$@"
        else
            "$@"
        fi
    }

    run_root() {
        if [ "$(id -u)" -eq 0 ]; then
            "$@"
        else
            sudo "$@"
        fi
    }

    BIN_DIR="/usr/local/bin"
    LIB_DIR="/usr/local/lib"
    ETC_DIR="/usr/local/etc/localembed"
    VAR_DIR="/usr/local/var/localembed"
    LOG_DIR="/usr/local/var/log"
    PLIST_DIR="$REAL_HOME/Library/LaunchAgents"
    PLIST_PATH="$PLIST_DIR/com.localembed.server.plist"

    if [ ! -f "$REPO_DIR/libtokenizers.a" ]; then
        echo "Error: libtokenizers.a not found in $REPO_DIR."
        echo "Please run 'task download-tokenizers' first."
        exit 1
    fi

    echo "Building binaries..."
    mkdir -p "$REPO_DIR/bin"
    run_as_user env GOWORK=off CGO_ENABLED=1 CGO_LDFLAGS="-L$REPO_DIR" go build -o "$REPO_DIR/bin/mlcembedder" ./cmd/server/main.go
    run_as_user env GOWORK=off CGO_ENABLED=1 CGO_LDFLAGS="-L$REPO_DIR" go build -o "$REPO_DIR/bin/cli" ./cmd/cli/main.go
    run_as_user env GOWORK=off CGO_ENABLED=1 CGO_LDFLAGS="-L$REPO_DIR" go build -o "$REPO_DIR/bin/preloader" ./cmd/preloader/main.go

    echo "Installing binaries to $BIN_DIR..."
    run_root mkdir -p "$BIN_DIR" "$LIB_DIR" "$ETC_DIR" "$VAR_DIR/mlcembed" "$LOG_DIR"
    run_root rm -f "$BIN_DIR/mlcembedder" "$BIN_DIR/localembed-cli" "$BIN_DIR/localembed-preloader"
    run_root install -m 755 "$REPO_DIR/bin/mlcembedder" "$BIN_DIR/mlcembedder"
    run_root install -m 755 "$REPO_DIR/bin/cli" "$BIN_DIR/localembed-cli"
    run_root install -m 755 "$REPO_DIR/bin/preloader" "$BIN_DIR/localembed-preloader"

    echo "Installing ONNX Runtime..."
    if [ ! -f "$REPO_DIR/libonnxruntime.dylib" ]; then
        run_as_user task download-onnx
    fi
    # Remove old dylib first to avoid Apple Silicon AMFI stale-inode SIGKILL
    run_root rm -f "$LIB_DIR/libonnxruntime.dylib"
    run_root cp "$REPO_DIR/libonnxruntime.dylib" "$LIB_DIR/libonnxruntime.dylib"

    if [ ! -f "$ETC_DIR/config.yaml" ]; then
        echo "Installing default config to $ETC_DIR/config.yaml..."
        run_root cp "$REPO_DIR/config.yaml" "$ETC_DIR/config.yaml"
    else
        echo "Existing config kept at $ETC_DIR/config.yaml (compare with $REPO_DIR/config.yaml for new models)."
    fi

    # Ensure LaunchAgent user can write models and logs
    run_root chown -R "$REAL_USER" "$VAR_DIR"
    run_root touch "$LOG_DIR/localembed.log"
    run_root chown "$REAL_USER" "$LOG_DIR/localembed.log"

    echo "Configuring LaunchAgent in $PLIST_PATH..."
    run_as_user mkdir -p "$PLIST_DIR"
    run_as_user cp "$REPO_DIR/packaging/macos/com.localembed.server.plist" "$PLIST_PATH"

    echo "Loading service for user $REAL_USER (uid $REAL_UID)..."
    run_as_user launchctl bootout "gui/$REAL_UID" "$PLIST_PATH" 2>/dev/null || true
    run_as_user launchctl bootstrap "gui/$REAL_UID" "$PLIST_PATH"

    echo "Installation complete."
    echo "Config: $ETC_DIR/config.yaml"
    echo "Models: $VAR_DIR/mlcembed"
    echo "Logs:   $LOG_DIR/localembed.log"
}

case "$OS" in
    Linux)
        install_linux
        ;;
    Darwin)
        install_macos
        ;;
    *)
        echo "Unsupported OS: $OS"
        exit 1
        ;;
esac

echo "------------------------------------------------"
echo " Setup finished!"
echo " Next step: Run 'localembed-preloader' to download models."
echo "------------------------------------------------"
