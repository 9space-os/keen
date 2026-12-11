#!/bin/bash
# scripts/cd-files.sh DEST [OBJTYPE]: keen's files for an install CD (the tree's
# sys/src/build/host/guest/stage-dist.sh, KEEN=1; dist/bin/mkcd -keen) into DEST, its
# staged root; one line a file on stdout, its path below DEST, for stage-dist's dir.list:
#   /$objtype/bin/keenfs                  the agent as a file system (scripts/9space-build.sh)
#   /$objtype/bin/Keen                    its acme client
#   /sys/lib/keen/configs.example.json    a configuration for a llama.cpp server
#                                         ($home/.keen/configs.json; wiki Developing)
#   /sys/lib/keen/LICENSE                 keen's (MIT)
#   /sys/lib/keen/LICENSES                the licences (and NOTICE files) of Go and of
#                                         the modules linked into the programs
# Builds the programs (Go's modules from its proxy, checked against go.sum).
set -e
TOP=$(cd -P "$(dirname "$0")/.." && pwd -P)
unset DIST	# stage-dist.sh's own DIST is not paths.env's
. "$TOP/scripts/9space-paths.sh"	# GO_DIR, MCP_DIR
D=${1:?usage: scripts/cd-files.sh DEST [OBJTYPE]}
A=${2:-amd64}
GO=${GO:-$GO_DIR/go/bin/go}
objtype=$A GO=$GO bash "$TOP/scripts/9space-build.sh" >&2
mkdir -p "$D/$A/bin" "$D/sys/lib/keen"
for p in keenfs Keen; do
	install -m 775 "$TOP/out/$A/$p" "$D/$A/bin/$p"
	echo "/$A/bin/$p"
done
install -m 664 "$TOP/plan9/configs.example.json" "$D/sys/lib/keen/configs.example.json"
echo /sys/lib/keen/configs.example.json
install -m 664 "$TOP/LICENSE" "$D/sys/lib/keen/LICENSE"
echo /sys/lib/keen/LICENSE
# Go's runtime and standard library, and the modules the programs link, each
# with its licence and NOTICE files
{
printf '==== Go (runtime, standard library): LICENSE\n\n'
cat "$(dirname "$(dirname "$GO")")/LICENSE"
echo
(cd "$TOP" && GOOS=plan9 GOARCH=$A "$GO" list -deps -f '{{with .Module}}{{.Path}} {{.Version}} {{.Dir}}{{end}}' ./cmd/keenfs ./cmd/Keen) |
	sort -u | while read -r path version dir; do
		case $path in github.com/mochow13/keen-code|9front-mcp) continue ;; esac
		files=$(cd "$dir" && ls | grep -i -E '^(licen[cs]e|copying|notice)' || true)
		[ -n "$files" ] || { echo "cd-files: $path $version has no licence file" >&2; exit 1; }
		for f in $files; do
			printf '==== %s %s: %s\n\n' "$path" "$version" "$f"
			cat "$dir/$f"
			echo
		done
	done
} > "$D/sys/lib/keen/LICENSES"
chmod 664 "$D/sys/lib/keen/LICENSES"
echo /sys/lib/keen/LICENSES
