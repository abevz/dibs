#!/usr/bin/env bash
# Simulated agent for the demo: repeatedly take the top ready task through
# `dibs issue run --require-complete`, and report what happened.
set -euo pipefail
name=$1
here=$(cd "$(dirname "$0")" && pwd)
unset DIBS_LEASE_TOKEN DIBS_LEASE_TOKEN_FILE

green=$'\e[32m' red=$'\e[31m' yellow=$'\e[33m' dim=$'\e[2m' bold=$'\e[1m' off=$'\e[0m'

top() { dibs --json issue ready --project demo | jq -r '.[0] | select(.) | "\(.short_id)\t\(.title)"'; }

# Only work.sh's planned failure may release its own retained lease.
# Each invocation has a fresh evidence root. Never search another run's files.
handoff() {
	local metadata token generation
	local files=("$DIBS_EVIDENCE_DIR"/recovery/run-*/recovery.json)
	[[ $id == demo-3 && -s $DEMO_DIR/demo-3.tried && ${#files[@]} == 1 ]] || return 1
	metadata=${files[0]}
	token=${metadata%/*}/lease-token
	[[ -s $token && -f $metadata ]] || return 1
	generation=$(jq -er --arg token "$token" --arg id "$id" '
		select(.issue_id == $id and .token_file == $token) | .lease_generation | select(type == "number" and . > 0)' "$metadata") || return 1
	dibs --json issue get "$id" | jq -e --arg name "$name" --argjson gen "$generation" \
		--arg attempt "$(cat "$DEMO_DIR/demo-3.tried")" '
		.lease.holder == $name and .lease.lease_generation == $gen and .lease.attempt_id == $attempt
		and .issue.last_handoff.author == $name
		and (.issue.last_handoff.body | startswith("HANDOFF: issue run command failed (exit 42)"))' >/dev/null || return 1

	printf '  %s↩ %s failed, lease retained%s\n' "$yellow" "$id" "$off"
	sleep 2
	DIBS_LEASE_TOKEN_FILE="$token" dibs issue handoff "$id" --lease-generation "$generation" \
		--note 'HANDOFF: Simulated login test failed once. Retry the test.' >/dev/null || return 1
	rm -f -- "$token" || return 1
	printf '  %s✓ issue handoff %s → lease released%s\n' "$green" "$id" "$off"
}

printf '%swaiting for the queue…%s\n' "$dim" "$off"
next=$(top)
while [ ! -e "$DEMO_DIR/go" ]; do sleep 0.05; done

while :; do
	[ -n "$next" ] || next=$(top)
	# Ready can be empty while the failed attempt still owns demo-3.
	# Stop only on completion, a coordinator error or a bounded wait.
	deadline=$((SECONDS + 15))
	while [[ -z $next ]]; do
		unfinished=$(dibs --json issue list --project demo | jq -r '[.[] | select(.status != "done")] | length')
		if [[ $unfinished == 0 ]]; then
			printf '%sall tasks done, stopping%s\n' "$dim" "$off"
			exit 0
		fi
		if ((SECONDS >= deadline)); then
			printf '%stimeout waiting for unfinished work%s\n' "$red" "$off" >&2
			exit 1
		fi
		sleep 0.25
		next=$(top)
	done
	id=${next%%$'\t'*} title=${next#*$'\t'}
	next=
	printf '%s→ claim %s%s  %s\n' "$bold" "$id" "$off" "$title"
	DIBS_EVIDENCE_DIR=$(mktemp -d "$DEMO_DIR/attempt.XXXXXX")
	export DIBS_EVIDENCE_DIR
	log="$DIBS_EVIDENCE_DIR/run.log"
	status=0
	dibs issue run "$id" --actor "$name" --require-complete -- "$here/work.sh" "$id" >"$log" 2>&1 || status=$?
	case $status in
	0)
		printf '  %s✓ %s done, closed%s\n' "$green" "$id" "$off"
		continue
		;;
	3)
		# A child can also exit 3. Only display an actual lease_held response.
		msg=$(sed -n 's/^error: lease_held: //p' "$log" | sed -E 's/ until [^ ]+//')
		if [[ -n $msg ]]; then
			printf '  %s✗ %s%s\n' "$red" "$msg" "$off"
			continue
		fi
		;;
	42)
		if handoff; then
			# Leave the retry to the other worker.
			break
		fi
		;;
	esac
	printf '  %s✗ %s stopped (exit %d), no confirmed handoff%s\n' "$red" "$id" "$status" "$off"
	exit "$status"
done
