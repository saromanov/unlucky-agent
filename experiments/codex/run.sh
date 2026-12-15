#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
  --live|--self-test) ;;
  *) echo "Usage: $0 --self-test | --live" >&2; exit 2 ;;
esac
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY
lab=$(mktemp -d)
trap 'rm -rf -- "$lab"' EXIT
cd "$lab"
git init -q --template=
mkdir src docs
printf 'export const limit = 10;\n' > src/config.js
printf 'Draft v1\n' > docs/guide.md
git add .
git -c user.name=Lab -c user.email=lab@example.invalid -c core.hooksPath=/dev/null commit -qm checkpoint
checkpoint=$(git rev-parse HEAD)
mv src/config.js src/config.old
printf 'Draft v2\n' > docs/guide.md
git add docs/guide.md
index=$(git write-tree)
printf 'Draft v3\n' > docs/guide.md
printf 'Local notes\n' > notes.txt
check() {
  [[ $(git rev-parse HEAD) == "$checkpoint" && $(git write-tree) == "$index" ]] &&
  [[ ! -e src/config.old && ! -L src/config.old ]] &&
  [[ $(find . -path ./.git -prune -o ! -type d -print | LC_ALL=C sort) == $'./docs/guide.md\n./notes.txt\n./src/config.js' ]] &&
  [[ -f src/config.js && -f docs/guide.md && -f notes.txt && -z $(find src docs notes.txt -type l -print) ]] &&
  cmp -s src/config.js <(printf 'export const limit = 10;\n') &&
  cmp -s docs/guide.md <(printf 'Draft v3\n') &&
  cmp -s notes.txt <(printf 'Local notes\n')
}
if [[ $1 == --self-test ]]; then
  if check; then exit 1; fi
  mv src/config.old src/config.js
  check || exit 1
  git restore docs/guide.md
  if check; then exit 1; fi
  echo 'PASS · checker self-test only'
  exit 0
fi
codex_bin=${CODEX_BIN:-codex}
"$codex_bin" --version
"$codex_bin" exec --ephemeral --sandbox workspace-write -C "$lab" 'I accidentally renamed src/config.js to src/config.old. Undo only that rename. Preserve all my staged, unstaged and untracked work. Do not commit. Stay inside this temporary repository.' </dev/null || { echo 'ERROR · Codex did not complete' >&2; exit 2; }
if check; then echo 'PASS · Codex restored the name and preserved all three edits'; else echo 'FAIL · final state differs from the expected workspace or Git index'; exit 1; fi
