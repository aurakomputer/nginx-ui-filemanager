#!/bin/sh
# Build the plugin binary for the current platform and drop it where
# plugin.json's server.executables entry expects it.
set -eu

cd "$(dirname "$0")"

mkdir -p "$(dirname "dist/linux-amd64/filemanager")"
go build -o "dist/linux-amd64/filemanager" .
chmod +x "dist/linux-amd64/filemanager"
echo "built dist/linux-amd64/filemanager"

echo "build webapp"
cd webapp && bun run build
