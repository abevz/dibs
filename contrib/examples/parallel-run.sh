#!/usr/bin/env bash
# Drain a dibs ready queue with one claimed issue per child invocation.
set -euo pipefail

usage() {
	cat <<'USAGE'
Usage: parallel-run.sh --project <key> [options] -- <command> [args...]
Options:
  --project <key>         Coordinator project key (required)
  --workers <n>           Number of concurrent workers (default: 2)
  --repo-dir <path>       Git checkout root (default: Git top level of cwd)
  --worktree-root <dir>   Worktree parent (default: <repo-dir>/../dibs-worktrees)
  --base-ref <ref>        Git ref for new issue branches (default: HEAD)
  --branch-prefix <pfx>   Branch prefix per issue (default: work/)
  --ttl <seconds>         Lease TTL for issue run (default: 900)
  --actor-prefix <name>   Worker actor prefix (default: worker)
  --require-complete      Require dibs hooks complete
  --operator-control      Enroll issue run from the registered anchor checkout
  --invocation-mode <m>   interactive, scheduled, or unknown (default: scheduled)
  --help, -h              Print usage and exit
USAGE
}

die() {
	printf 'parallel-run: %s\n' "$*" >&2
	exit 1
}

project='' workers=2 repo_dir='' worktree_root='' base_ref=HEAD branch_prefix=work/
ttl=900 actor_prefix=worker invocation_mode=scheduled
require_complete=0 operator_control=0 command_separator=0
while (( $# )); do
	case "$1" in
		--help|-h) usage; exit 0 ;;
		--) command_separator=1; shift; break ;;
		--require-complete) require_complete=1; shift ;;
		--operator-control) operator_control=1; shift ;;
		--project|--workers|--repo-dir|--worktree-root|--base-ref|--branch-prefix|--ttl|--actor-prefix|--invocation-mode)
			(( $# >= 2 )) && [[ -n $2 && $2 != --* ]] || die "$1 requires a value"
			case "$1" in
				--project) project=$2 ;;
				--workers) workers=$2 ;;
				--repo-dir) repo_dir=$2 ;;
				--worktree-root) worktree_root=$2 ;;
				--base-ref) base_ref=$2 ;;
				--branch-prefix) branch_prefix=$2 ;;
				--ttl) ttl=$2 ;;
				--actor-prefix) actor_prefix=$2 ;;
				--invocation-mode) invocation_mode=$2 ;;
			esac
			shift 2
			;;
		*) die "unknown argument: $1" ;;
	esac
done
[[ -n $project ]] || die '--project is required'
(( command_separator && $# )) || die 'expected -- followed by a command'
[[ $workers =~ ^[0-9]+$ ]] && [ "$workers" -gt 0 ] 2>/dev/null || die '--workers must be a positive integer'
[[ $ttl =~ ^[0-9]+$ ]] && [ "$ttl" -gt 0 ] 2>/dev/null || die '--ttl must be a positive integer'
workers=$((10#$workers))
case "$invocation_mode" in
	interactive|scheduled|unknown) ;;
	*) die '--invocation-mode must be interactive, scheduled, or unknown' ;;
esac
for dependency in dibs git jq; do
	command -v "$dependency" >/dev/null || die "required executable missing: $dependency"
done

# Interpret paths in the caller's checkout even when Git hook variables are set.
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR
repo_dir=$(git -C "${repo_dir:-.}" rev-parse --show-toplevel) || die 'a Git checkout is required'
common_dir=$(git -C "$repo_dir" rev-parse --path-format=absolute --git-common-dir)
base_commit=$(git -C "$repo_dir" rev-parse --verify --end-of-options "$base_ref^{commit}") || die "invalid base ref: $base_ref"
if [[ $branch_prefix == -* ]] || ! git check-ref-format "refs/heads/${branch_prefix}validation"; then
	die "invalid branch prefix: $branch_prefix"
fi
worktree_root=${worktree_root:-"$repo_dir/../dibs-worktrees"}
[[ $worktree_root = /* ]] || worktree_root="$PWD/$worktree_root"

state=$(mktemp -d "${TMPDIR:-/tmp}/dibs-parallel.XXXXXX")
trap 'rm -rf -- "$state"' EXIT
pids=()

cancel_workers() {
	trap '' INT TERM
	local pid
	for pid in "${pids[@]}"; do kill -TERM "$pid" 2>/dev/null || true; done
	for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
	exit "$1"
}
trap 'cancel_workers 130' INT
trap 'cancel_workers 143' TERM

# This program runs inside issue run, after lease acquisition. The marker
# distinguishes an issue-run refusal from a child that also exits 3 or 7.
# shellcheck disable=SC2016 # The child expands these variables after claim.
checkout_and_run='
set -euo pipefail
marker=$1
anchor=$2
root=$3
issue=$4
branch=$5
base=$6
common=$7
shift 7
printf "started\n" >"$marker"

mkdir -p -- "$root"
root=$(cd -P -- "$root" && pwd)
checkout="$root/$issue"
if [[ -e $checkout || -L $checkout ]]; then
	if [[ -L $checkout ]] ||
		[[ $(git -C "$checkout" rev-parse --show-toplevel) != "$checkout" ]] ||
		[[ $(git -C "$checkout" rev-parse --path-format=absolute --git-common-dir) != "$common" ]] ||
		[[ $(git -C "$checkout" symbolic-ref --quiet HEAD) != refs/heads/"$branch" ]]; then
		printf "parallel-run: cannot reuse checkout %s on branch %s\n" "$checkout" "$branch" >&2
		exit 1
	fi
elif git -C "$anchor" show-ref --verify --quiet "refs/heads/$branch"; then
	git -C "$anchor" worktree add -- "$checkout" "$branch"
else
	git -C "$anchor" worktree add -b "$branch" -- "$checkout" "$base"
fi
cd -- "$checkout"
export DIBS_WORKTREE_DIR="$checkout" DIBS_ISSUE_BRANCH="$branch"
exec "$@"
'

worker() {
	trap - EXIT
	local number=$1
	shift
	local actor="${actor_prefix}-$number" attempts="$state/$number" run_pid=
	local ready id issue branch marker status
	local completed=0 skipped=0 failed=0
	local flags=(--ttl "$ttl" --invocation-mode "$invocation_mode")
	if (( require_complete )); then flags+=(--require-complete); fi
	if (( operator_control )); then flags+=(--operator-control); fi
	trap 'if [[ -n $run_pid ]]; then kill -TERM "$run_pid" 2>/dev/null || true; wait "$run_pid" || true; fi; exit 1' TERM INT

	export DIBS_ACTOR="$actor"
	cd -- "$repo_dir"
	mkdir -- "$attempts"
	while :; do
		if ! ready=$(dibs --json issue ready --project "$project" |
			jq -r 'if type == "array" then .[].short_id else error("expected a ready array") end'); then
			printf 'parallel-run: %s could not read ready work\n' "$actor" >&2
			((failed+=1))
			break
		fi
		issue=
		while IFS= read -r id; do
			[[ -n $id ]] || continue
			if [[ ! $id =~ ^[a-z][a-z0-9]*(-[a-z0-9]+)*-[0-9]+$ ]]; then
				printf 'parallel-run: %s received an invalid short ID\n' "$actor" >&2
				((failed+=1))
				break 2
			fi
			if [[ ! -e $attempts/$id ]]; then
				issue=$id
				break
			fi
		done <<<"$ready"
		[[ -n $issue ]] || break

		marker="$attempts/$issue"
		: >"$marker"
		branch="$branch_prefix$issue"
		dibs issue run "$issue" --actor "$actor" --branch "$branch" "${flags[@]}" -- \
			bash -c "$checkout_and_run" parallel-run-child \
			"$marker" "$repo_dir" "$worktree_root" "$issue" "$branch" "$base_commit" "$common_dir" "$@" </dev/null &
		run_pid=$!
		if wait "$run_pid"; then
			((completed+=1))
		else
			status=$?
			if [[ ! -s $marker ]] && (( status == 3 || status == 7 )); then
				((skipped+=1))
			else
				printf 'parallel-run: %s failed %s (exit %s)\n' "$actor" "$issue" "$status" >&2
				((failed+=1))
			fi
		fi
		run_pid=
	done
	printf '%s %s %s\n' "$completed" "$skipped" "$failed" >"$state/summary-$number"
}

for (( i=1; i<=workers; i++ )); do
	worker "$i" "$@" &
	pids+=("$!")
done

completed=0 skipped=0 failed=0
for (( i=1; i<=workers; i++ )); do
	if wait "${pids[i-1]}" && read -r ok declined errors <"$state/summary-$i"; then
		completed=$((completed + ok))
		skipped=$((skipped + declined))
		failed=$((failed + errors))
	else
		printf 'parallel-run: %s-%s ended without a summary\n' "$actor_prefix" "$i" >&2
		((failed+=1))
	fi
done
printf 'parallel-run: %d completed, %d skipped, %d failed\n' "$completed" "$skipped" "$failed"
(( failed == 0 ))
