#!/usr/bin/env bash
# Regression test for the README workers, using a disposable coordinator.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "${DIBS_BIN_DIR:?set DIBS_BIN_DIR to the directory containing dibs and dibsd}" && pwd)
[[ -x $bin/dibs && -x $bin/dibsd ]]
scratch=$(mktemp -d /tmp/dibs-race-test.XXXXXXXX)
pid=
cleanup() {
	if [[ -n $pid ]]; then
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	fi
	rm -rf -- "$scratch"
}
trap cleanup EXIT
export PATH="$bin:$PATH" HOME="$scratch/home" DEMO_DIR="$scratch"
export DIBS_SOCKET="$scratch/d.sock" DIBS_DB="$scratch/test.db" DIBS_EVIDENCE_DIR="$scratch/evidence"
export XDG_CONFIG_HOME="$scratch/config" XDG_STATE_HOME="$scratch/state" XDG_DATA_HOME="$scratch/data"
export XDG_CACHE_HOME="$scratch/cache" XDG_RUNTIME_DIR="$scratch/run" DIBS_ACTOR=demo
export DIBS_NO_UPDATE_NOTIFIER=1 DIBS_MAX_AUTO_ATTEMPTS=3 GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR DIBS_LEASE_TOKEN DIBS_LEASE_TOKEN_FILE DIBS_OPERATOR_TOKEN
cd "$scratch"
mkdir home config state data cache run
dibsd >daemon.log 2>&1 &
pid=$!
for ((i=0; i<100; i++)); do
	if dibs health >/dev/null 2>&1; then break; fi
	sleep 0.05
done
dibs --json health | jq -e --arg db "$DIBS_DB" '.db_path == $db' >/dev/null
dibs project add --key demo --name Demo >/dev/null
i=0
for priority in 1 2 2 3; do
	i=$((i + 1))
	dibs issue create --project demo --scope-kind project --title "Task $i" --priority "$priority" >/dev/null
done
dibs issue dependency add demo-4 --blocked-by demo-2 >/dev/null

# Hold the real handoff until the peer has actually read an empty queue.
# The result of that read stays empty even if handoff wins the next race.
mkdir delayed
export DIBS_BIN_DIR="$bin"
cat >delayed/dibs <<'DELAY'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
'--json issue ready '*)
	rows=$("$DIBS_BIN_DIR/dibs" "$@")
	if jq -e 'length == 0' <<<"$rows" >/dev/null; then touch "$DEMO_DIR/empty"; fi
	printf '%s\n' "$rows"
	exit 0 ;;
'issue handoff demo-3 '*)
	deadline=$((SECONDS + 12))
	until [[ -e $DEMO_DIR/empty ]]; do
		((SECONDS < deadline)) || exit 98
		sleep 0.1
	done
	touch "$DEMO_DIR/delayed-handoff" ;;
esac
exec "$DIBS_BIN_DIR/dibs" "$@"
DELAY
chmod +x delayed/dibs
PATH="$scratch/delayed:$PATH" "$here/agent.sh" claude >claude.txt &
a=$!
PATH="$scratch/delayed:$PATH" "$here/agent.sh" codex >codex.txt &
b=$!
sleep 1
touch go
wait "$a"
wait "$b"
cat claude.txt codex.txt
[[ -e delayed-handoff ]]
echo "Confirmed: empty queue observed before handoff"
grep -q 'demo-1 is already leased by' claude.txt codex.txt
dibs --json issue events list demo-1 | jq -e '[.[] | select(.event_type=="issue_claimed")] | length==1'
dibs --json issue events list demo-3 | jq -e '
	sort_by(.sequence) | map(select(.event_type != "issue_created")) |
	(map(.event_type) == ["issue_claimed","note_added","note_added","issue_released","issue_claimed","issue_closed"])
	and (.[0].actor == .[3].actor and .[3].actor != .[4].actor and .[4].actor == .[5].actor)'
grep -q 'issue handoff demo-3 → lease released' claude.txt codex.txt
dibs --json issue list --project demo | jq -e 'length == 4 and all(.status=="done")'
dibs --json health | jq -e '.safety.active_leases == 0 and .safety.durable_claim_conflicts == 1'
echo 'PASS: one contested owner, recovery note, deliberate handoff, peer retry, all done'

# Simulate errors that are hard to time against the daemon. A stale attempt
# from the same actor must not authorize recovery, even with matching generation.
mkdir mock
cat >mock/dibs <<'MOCK'
#!/usr/bin/env bash
set -eu
case "$*" in
'--json issue list --project demo')
	[[ $scenario == stalled ]]
	echo '[{"status":"in_progress"}]' ;;
'--json issue ready '*)
	if [[ $scenario == stalled ]]; then echo '[]'; exit 0; fi
	[[ ! -e called ]] || exit 99
	echo '[{"short_id":"demo-3","title":"test"}]' ;;
'issue run '*)
	touch called
	[[ $scenario != unrelated ]] || exit 1
	[[ $scenario != child3 ]] || exit 3
	dir="$DIBS_EVIDENCE_DIR/recovery/run-test"
	mkdir -p "$dir"
	echo dummy >"$dir/lease-token"
	jq -n --arg file "$dir/lease-token" '{issue_id:"demo-3",lease_generation:1,token_file:$file}' >"$dir/recovery.json"
	echo original >demo-3.tried
	exit 42 ;;
'--json issue get demo-3')
	attempt=original
	[[ $scenario != stale ]] || attempt=replacement
	jq -n --arg attempt "$attempt" '{lease:{holder:"test",lease_generation:1,attempt_id:$attempt},
		issue:{last_handoff:{author:"test",body:"HANDOFF: issue run command failed (exit 42)"}}}' ;;
'issue handoff '*)
	[[ -z ${DIBS_LEASE_TOKEN:-} && -s $DIBS_LEASE_TOKEN_FILE && $* != *--lease-token* ]]
	touch attempted
	exit 4 ;;
*) exit 99 ;;
esac
MOCK
chmod +x mock/dibs
for scenario in unrelated child3 stale rejected; do
	rm -f called attempted
	rc=0
	PATH="$scratch/mock:$PATH" scenario="$scenario" "$here/agent.sh" test >output || rc=$?
	[[ $rc != 0 && -e called ]]
	grep -q 'no confirmed handoff' output
	if grep -Eq 'requeued|lease released|already leased|done, closed' output; then exit 1; fi
	if [[ $scenario == rejected ]]; then
		[[ -e attempted ]]
	else
		[[ ! -e attempted ]]
	fi
	echo "PASS: $scenario stopped without claiming success"
done

rc=0
PATH="$scratch/mock:$PATH" scenario=stalled "$here/agent.sh" test >output 2>&1 || rc=$?
[[ $rc == 1 ]]
grep -q 'timeout waiting for unfinished work' output
echo 'PASS: unfinished work with no release times out'
