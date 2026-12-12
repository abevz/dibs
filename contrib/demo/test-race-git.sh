#!/usr/bin/env bash
# Exercise the real init and commit without starting a daemon or tmux.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d /tmp/dibs-git-test.XXXXXXXX)
trap 'rm -rf -- "$scratch"' EXIT
mkdir "$scratch"/{home,bin,objects}
cat >"$scratch/bin/dibs" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $1 == init ]]
# The private repository must have its own index, objects and commit.
[[ -f .git/index ]]
env -i PATH="$PATH" HOME="$HOME" GIT_CONFIG_NOSYSTEM=1 git cat-file -e 'HEAD^{tree}'
[[ -z ${GIT_CONFIG_COUNT+x} ]]
exit 73
STUB
chmod +x "$scratch/bin/dibs"
ln -s dibs "$scratch/bin/dibsd"
rc=0
env -i PATH="$PATH" HOME="$scratch/home" TMPDIR="$scratch" DIBS_BIN_DIR="$scratch/bin" \
	GIT_INDEX_FILE="$scratch/index" GIT_OBJECT_DIRECTORY="$scratch/objects" \
	GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=demo.inherited GIT_CONFIG_VALUE_0=yes \
	"$here/race.sh" || rc=$?
if [[ -e $scratch/index || -n $(ls -A "$scratch/objects") ]]; then
	echo 'FAIL: Git wrote outside the demo repository' >&2
	exit 1
fi
[[ $rc == 73 ]]
echo 'PASS: private Git index, object store and configuration'
