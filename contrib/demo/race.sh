#!/usr/bin/env bash
# Run the README demo: two simulated agents race for one ready queue while
# `dibs watch` shows the board. All state is temporary and isolated from any
# existing dibs installation. Requires bash, git, jq, tmux, and Go (unless
# DIBS_BIN_DIR points at prebuilt dibs/dibsd binaries).
set -euo pipefail
umask 077

# Git also reads index, object, trace and config paths from the environment.
# Drop all caller Git overrides before even the optional Go build runs Git.
for var in "${!GIT_@}"; do unset "$var"; done
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)

DEMO_DIR=$(mktemp -d "${TMPDIR:-/tmp}/dibs-demo.XXXXXX")
export DEMO_DIR
unset TMUX TMUX_PANE
# Set both private socket paths before installing the cleanup trap.
export DIBS_SOCKET="$DEMO_DIR/d.sock" DIBS_DB="$DEMO_DIR/dibs.db"
board() { tmux -S "$DEMO_DIR/t.sock" -f /dev/null "$@"; }
cleanup() {
	board kill-server 2>/dev/null || true
	if [[ -S $DIBS_SOCKET ]]; then dibs daemon stop >/dev/null 2>&1 || true; fi
	rm -rf "$DEMO_DIR"
	echo "dibs demo cleaned up"
}
trap cleanup EXIT

# Build before HOME is replaced so Go keeps using the normal module cache.
if [ -n "${DIBS_BIN_DIR:-}" ]; then
	bin=$(cd "$DIBS_BIN_DIR" && pwd)
	[[ -x $bin/dibs && -x $bin/dibsd && -x $bin/dibs-tui ]] || { echo "Missing dibs, dibsd, or dibs-tui" >&2; exit 1; }
else
	bin="$DEMO_DIR/bin"
	(cd "$root" && go build -o "$bin/dibs" ./cmd/dibs && go build -o "$bin/dibsd" ./cmd/dibsd && go build -o "$bin/dibs-tui" ./cmd/dibs-tui)
fi
export PATH="$bin:$PATH"

export HOME="$DEMO_DIR/home" DIBS_ACTOR=owner DIBS_NO_UPDATE_NOTIFIER=1 DIBS_MAX_AUTO_ATTEMPTS=3
export XDG_CONFIG_HOME="$DEMO_DIR/config" XDG_STATE_HOME="$DEMO_DIR/state"
export XDG_DATA_HOME="$DEMO_DIR/data" XDG_CACHE_HOME="$DEMO_DIR/cache" XDG_RUNTIME_DIR="$DEMO_DIR/run"
export DIBS_EVIDENCE_DIR="$DEMO_DIR/evidence"
unset DIBS_LEASE_TOKEN DIBS_LEASE_TOKEN_FILE DIBS_OPERATOR_TOKEN
mkdir -p "$HOME" "$XDG_RUNTIME_DIR"

repo="$DEMO_DIR/demo"
git init -q "$repo"
git -C "$repo" -c user.name=demo -c user.email=demo@example.invalid commit -q --allow-empty -m init
cd "$repo"
dibs init --project demo >/dev/null

new() { dibs issue create --project demo --scope-kind project --priority "$1" --title "$2" >/dev/null; }
new 1 "Add retry to HTTP client"   # demo-1: both agents want this one
new 2 "Write CLI guide"            # demo-2
new 2 "Fix flaky login test"       # demo-3: first attempt fails
new 3 "Document API errors"        # demo-4: blocked by demo-2
dibs issue dependency add demo-4 --blocked-by demo-2 >/dev/null

# Agents pick their first task, then wait for this file so both claim
# demo-1 at the same moment.
(sleep "${DEMO_GO_DELAY:-3}"; touch "$DEMO_DIR/go") &

# Quitting the board (q) ends the demo; agent panes stay until then.
hold="while [ ! -e '$DEMO_DIR/done' ]; do sleep 0.2; done"
board new-session -d -s demo -x "${COLUMNS:-120}" -y "${LINES:-40}" \
	"dibs watch --project demo; touch '$DEMO_DIR/done'"
board set -g status off
board set -g pane-border-status top
board set -g pane-border-format ' #{pane_title} '
board set -g pane-border-style fg=colour240
board set -g pane-active-border-style fg=colour240
board select-pane -t demo:0.0 -T 'dibs watch'
board split-window -v -t demo:0.0 -l 11 "\"$here/agent.sh\" claude; $hold"
board select-pane -T 'agent: claude'
board split-window -h -t demo:0.1 "\"$here/agent.sh\" codex; $hold"
board select-pane -T 'agent: codex'
board select-pane -t demo:0.0
board attach -t demo
