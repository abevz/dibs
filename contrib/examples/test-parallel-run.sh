#!/usr/bin/env bash
# End-to-end test with a private coordinator, Git repo, and mock agent.
set -euo pipefail
umask 077

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
runner="$here/parallel-run.sh"
scratch=$(mktemp -d /tmp/dibs-parallel-test.XXXXXX)
daemon_pid=
cleanup() {
	if [[ -n $daemon_pid ]]; then
		kill "$daemon_pid" 2>/dev/null || true
		wait "$daemon_pid" 2>/dev/null || true
	fi
	rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
fail() { printf 'test-parallel-run: %s\n' "$*" >&2; exit 1; }

for dependency in git jq; do
	command -v "$dependency" >/dev/null || fail "required executable missing: $dependency"
done
if [[ -n ${DIBS_BIN_DIR:-} ]]; then
	bin=$(cd -- "$DIBS_BIN_DIR" && pwd)
else
	bin="$scratch/bin"
	mkdir "$bin"
	(cd "$root" && go build -o "$bin/" ./cmd/dibs ./cmd/dibsd)
fi
[[ -x $bin/dibs && -x $bin/dibsd ]] || fail 'dibs and dibsd binaries are required'
export PATH="$bin:$PATH"

export HOME="$scratch/home" XDG_CONFIG_HOME="$scratch/config" XDG_STATE_HOME="$scratch/state" XDG_CACHE_HOME="$scratch/cache"
export DIBS_DB="$scratch/db" DIBS_SOCKET="$scratch/d.sock" DIBS_EVIDENCE_DIR="$scratch/evidence"
export DIBS_ACTOR=fixture-owner DIBS_OPERATOR_TOKEN='' DIBS_INTERNAL_AUTOSTART='' DIBS_REDACT_REGEX=''
export DIBS_NO_UPDATE_NOTIFIER=1 DIBS_MAX_AUTO_ATTEMPTS=3 RUNNER_FIXTURE="$scratch"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR DIBS_LEASE_TOKEN DIBS_LEASE_TOKEN_FILE
mkdir "$HOME" "$XDG_CONFIG_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"
dibsd >"$scratch/daemon.log" 2>&1 &
daemon_pid=$!
for ((i=0; i<100; i++)); do
	if dibs health >"$scratch/health.log" 2>&1; then break; fi
	kill -0 "$daemon_pid" 2>/dev/null || fail 'scratch daemon exited during startup'
	sleep 0.05
done
dibs --json health | jq -e --arg db "$DIBS_DB" '.db_path == $db' >/dev/null ||
	fail 'scratch daemon did not report the expected database'

"$runner" --help | grep -q '^Usage: parallel-run.sh' || fail 'missing help'
for bad in --unknown --workers --ttl --invocation-mode; do
	if "$runner" --project demo "$bad" invalid -- true >"$scratch/invalid.log" 2>&1; then
		fail "invalid option accepted: $bad"
	fi
done
if "$runner" --project demo true >"$scratch/invalid.log" 2>&1 ||
	"$runner" --project demo -- >"$scratch/invalid.log" 2>&1 ||
	"$runner" -- true >"$scratch/invalid.log" 2>&1; then
	fail 'missing separator, command, or project accepted'
fi

repo="$scratch/repo"
worktrees="$scratch/worktrees"
git init -q "$repo"
git -C "$repo" config user.name "Runner fixture"
git -C "$repo" config user.email "fixture@example.invalid"
git -C "$repo" commit -q --allow-empty -m 'Initial fixture commit'
dibs project add --key demo --name Demo >/dev/null
for i in 1 2 3 4 5; do
	dibs issue create --project demo --scope-kind project --title "Fixture $i" >/dev/null
done
dibs issue dependency add demo-4 --blocked-by demo-1 >/dev/null
dibs --json issue ready --project demo |
	jq -e 'type == "array" and ([.[].short_id] | sort) == ["demo-1","demo-2","demo-3","demo-5"]' >/dev/null ||
	fail 'unexpected ready JSON or initial dependency eligibility'

agent="$scratch/mock-agent"
cat >"$agent" <<'AGENT'
#!/usr/bin/env bash
set -euo pipefail
[[ $PWD == "$DIBS_WORKTREE_DIR" && $DIBS_ISSUE_BRANCH == "work/$DIBS_ISSUE_ID" ]]
[[ $(git branch --show-current) == "$DIBS_ISSUE_BRANCH" ]]
[[ $DIBS_ACTOR =~ ^worker-[1-3]$ ]]
: >"$RUNNER_FIXTURE/started-$DIBS_ISSUE_ID"
case "$DIBS_ISSUE_ID" in
	demo-1)
		# Require another worker to start before this attempt can close.
		for ((i=0; i<100; i++)); do
			if [[ -e $RUNNER_FIXTURE/started-demo-2 || -e $RUNNER_FIXTURE/started-demo-3 ]]; then break; fi
			sleep 0.05
		done
		[[ -e $RUNNER_FIXTURE/started-demo-2 || -e $RUNNER_FIXTURE/started-demo-3 ]]
		;;
	demo-4)
		dibs --json issue get demo-1 | jq -e '.issue.status == "done"' >/dev/null
		;;
	demo-5)
		printf 'failed stdout: %s\n' "$DIBS_LEASE_TOKEN"
		printf 'failed stderr: %s\n' "$DIBS_LEASE_TOKEN" >&2
		exit 42
		;;
esac
printf '%s\n' "$DIBS_ISSUE_ID" >"$DIBS_ISSUE_ID.txt"
git add -- "$DIBS_ISSUE_ID.txt"
git commit -qm "Complete $DIBS_ISSUE_ID"
dibs hooks complete
AGENT
chmod 0755 "$agent"

status=0
"$runner" --project demo --repo-dir "$repo" --worktree-root "$worktrees" \
	--workers 3 --ttl 30 --require-complete -- "$agent" >"$scratch/runner.log" 2>&1 || status=$?
[[ $status == 1 ]] || fail "expected one failed worker command, runner exited $status"
grep -Eq '^parallel-run: 4 completed, [0-9]+ skipped, 1 failed$' "$scratch/runner.log" ||
	fail 'runner summary did not report four completions and one failure'

for i in 1 2 3 4 5; do
	id="demo-$i"
	dibs --json issue events list "$id" >"$scratch/events"
	jq -e '[.[] | select(.event_type == "issue_claimed")] | length == 1' "$scratch/events" >/dev/null ||
		fail "$id was not claimed exactly once"
	[[ $(git -C "$worktrees/$id" branch --show-current) == "work/$id" ]] ||
		fail "$id has no worktree on its expected branch"
	if (( i == 5 )); then break; fi
	dibs --json issue get "$id" | jq -e '.issue.status == "done"' >/dev/null || fail "$id did not finish"
	jq -e --arg branch "work/$id" '
		[.[] | select(.event_type == "issue_closed")] |
		length == 1 and (.[0].payload_json | fromjson | .branch == $branch and .resolution == "done")
	' "$scratch/events" >/dev/null || fail "$id missing the expected close event"
	[[ $(git -C "$worktrees/$id" show "HEAD:$id.txt") == "$id" ]] ||
		fail "$id has no committed work in its worktree"
done

dibs --json issue get demo-5 >"$scratch/failed.json"
jq -e '.issue.status == "in_progress" and .lease != null' "$scratch/failed.json" >/dev/null ||
	fail 'the failed issue did not retain its lease'
note=$(jq -er '.issue.last_handoff.body' "$scratch/failed.json")
for expected in 'HANDOFF: issue run command failed (exit 42)' 'Output tail (exit 42):' \
	'failed stdout: [REDACTED:DIBS_LEASE_TOKEN]' 'failed stderr: [REDACTED:DIBS_LEASE_TOKEN]'; do
	[[ $note == *"$expected"* ]] || fail "failed issue note missing: $expected"
done
recovery_files=("$DIBS_EVIDENCE_DIR"/recovery/*/lease-token)
[[ ${#recovery_files[@]} == 1 && -s ${recovery_files[0]} ]] || fail 'expected one private recovery token'
token=$(<"${recovery_files[0]}")
[[ $note != *"$token"* ]] || fail 'failed issue note contains the raw lease token'
unset token
printf 'test-parallel-run: five issues checked, four closed, one redacted failure retained\n'
