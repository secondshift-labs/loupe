#!/bin/sh
# The install notice of loupe's Claude Code plugin (specs/061-plugin-hooks, part 1). When a session starts, and again
# after a clear or a compaction drops it, it checks that `loupe` runs. Where it does not, it prints one line, for the
# human's screen and the agent's context, with the step that makes it run: the directory to put on PATH, or the
# command that installs the loupe release of the plugin's version. It downloads, installs and writes nothing.
#
# LOUPE_NO_INSTALL_HINT, set to anything, turns it off. Apart from `loupe --version`, it uses shell builtins alone.

set -u

[ -z "${LOUPE_NO_INSTALL_HINT:-}" ] || exit 0
if command -v loupe >/dev/null 2>&1 && loupe --version </dev/null >/dev/null 2>&1; then exit 0; fi

# say prints the line for the human, and the line with what to do about it for the agent, as one JSON object, and
# ends the hook. Text in the line that is not a constant goes through escaped first.
say() {
	printf '{"systemMessage":"loupe plugin: %s","hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"loupe plugin: %s %s"}}\n' \
		"$1" "$1" 'Tell the human this when a loupe skill is needed, and do not install loupe or change PATH yourself unless they ask.'
	exit 0
}

# escaped prints $1 for a JSON string: a backslash or a double quote gains a backslash, and a control character goes.
escaped() {
	rest=$1 out=
	while [ -n "$rest" ]; do
		next=${rest#?}
		char=${rest%"$next"}
		rest=$next
		case $char in
		[[:cntrl:]]) ;;
		\\ | \") out=$out\\$char ;;
		*) out=$out$char ;;
		esac
	done
	printf '%s' "$out"
}

# install.sh installs into this directory, which the PATH Claude Code starts with can lack.
dir=${LOUPE_INSTALL_DIR:-${HOME:-}/.local/bin}
if [ -x "$dir/loupe" ] && "$dir/loupe" --version </dev/null >/dev/null 2>&1; then
	dir=$(escaped "$dir")
	say "loupe is installed at $dir/loupe, but running \`loupe\` does not reach it, so the loupe skills cannot run. Put $dir on the PATH that Claude Code starts with, ahead of any other loupe, and restart Claude Code."
fi

# The plugin's release is the version in its manifest, which release-please stamps at each release.
case $0 in
*/*) manifest=${0%/*}/../.claude-plugin/plugin.json ;;
*) manifest=../.claude-plugin/plugin.json ;;
esac
version=
if [ -r "$manifest" ]; then
	while IFS= read -r field || [ -n "$field" ]; do
		case $field in
		*'"version"'*)
			version=${field#*'"version"'}
			version=${version#*'"'}
			version=${version%%'"'*}
			break
			;;
		esac
	done <"$manifest"
fi
case $version in
[0-9]*.[0-9]*.[0-9]*) ;;
*) version= ;;
esac
case $version in *[!0-9A-Za-z.-]*) version= ;; esac

script=https://secondshift-labs.github.io/loupe/install.sh
[ -z "$version" ] || say "no loupe on PATH runs, so the loupe skills cannot run. To install loupe $version, the release that matches this plugin, run: curl -fsSL $script | LOUPE_VERSION=$version LOUPE_NO_PLUGINS=1 sh"
say "no loupe on PATH runs, so the loupe skills cannot run, and the plugin's manifest names no release. To install the latest loupe, run: curl -fsSL $script | LOUPE_NO_PLUGINS=1 sh"
