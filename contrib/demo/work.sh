#!/usr/bin/env bash
# Simulated work. Only a passing attempt signals completion.
set -eu
id=$1
case $id in
demo-1) sleep 6 ;;
demo-2) sleep 4 ;;
demo-3)
	if [ ! -e "$DEMO_DIR/demo-3.tried" ]; then
		sleep 3
		# Bind the planned failure to this attempt, even if a later child exits 42.
		printf '%s\n' "$DIBS_ATTEMPT_ID" >"$DEMO_DIR/demo-3.tried"
		exit 42
	fi
	sleep 3
	;;
demo-4) sleep 5 ;; # Pace the board for viewers. The worker also handles an earlier finish.
esac
dibs hooks complete
