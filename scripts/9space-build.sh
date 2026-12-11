#!/bin/bash
# scripts/9space-build.sh: keen for 9space. Writes go.work, which adds
# 9front-mcp (MCP_DIR of dist/paths.env: its rcexec and plan9guide, which the
# plan9 build imports), then builds keenfs and Keen with 9space's Go (GO_DIR)
# for GOOS=plan9 GOARCH=$objtype into out/$objtype/.
# usage: [objtype=amd64|arm64|386|riscv64] scripts/9space-build.sh
set -e
TOP=$(cd "$(dirname "$0")/.." && pwd)
. "$TOP/scripts/9space-paths.sh"
objtype=${objtype:-amd64}
GO=${GO:-$GO_DIR/go/bin/go}
cd "$TOP"
cat > go.work <<WORK
go 1.26.0

use (
	.
	$MCP_DIR
)
WORK
mkdir -p "out/$objtype"
for p in keenfs Keen; do
	[ -d "cmd/$p" ] || continue
	# -s -w: without Go's symbol table and DWARF, as 9front-mcp on the CD
	GOOS=plan9 GOARCH=$objtype CGO_ENABLED=0 "$GO" build -trimpath "-ldflags=-s -w" -o "out/$objtype/$p" "./cmd/$p"
	echo "out/$objtype/$p"
done
