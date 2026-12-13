#!/bin/bash
set -e
repo="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$HOME/.local/share/red-xai-installers/bin" "$HOME/.local/share/red-xai-installers/scripts" "$HOME/.local/bin"
mkdir -p "$HOME/.local/share/red-xai-installers/npm"
for part in bin lib scripts package.json README.md; do
  cp -R "$repo/npm/$part" "$HOME/.local/share/red-xai-installers/npm/"
done
cp "$repo/bin/REDXAI" "$HOME/.local/share/red-xai-installers/bin/REDXAI"
cp "$repo/scripts/install-posix.sh" "$HOME/.local/share/red-xai-installers/scripts/install-posix.sh"
chmod +x "$HOME/.local/share/red-xai-installers/bin/REDXAI"
ln -sfn "$HOME/.local/share/red-xai-installers/bin/REDXAI" "$HOME/.local/bin/REDXAI"
echo 'REDXAI installed. Add ~/.local/bin to PATH, then use REDXAI help.'
