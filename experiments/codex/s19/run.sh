#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY CODEX_APPLY_GIT_CFG
lab=$(mktemp -d)
trap 'rm -rf -- "$lab"' EXIT
cp "$(dirname "$0")/probe.rs" "$lab/"
cd "$lab"
ref=${HELPER_COMMIT:-1009efd55b938f3e7c7e04d2ca19e4e54b2d389d}
[[ $ref =~ ^[0-9a-f]{40}$ ]]
base=https://raw.githubusercontent.com/openai/codex/$ref/codex-rs
curl -fsSLo apply.rs "$base/git-utils/src/apply.rs"
curl -fsSLo lib.rs "$base/git-utils/src/lib.rs"
curl -fsSLo env.rs "$base/protocol/src/shell_environment.rs"
if [[ $ref == 1009efd55b938f3e7c7e04d2ca19e4e54b2d389d ]]; then
sha256sum -c <<'HASHES'
564320065db5d3551d2ecff92cbfcbe83768cd565a6c9024bde037d963326fbe  apply.rs
5c9adc5648e7bda2e4c79cb6cc6d03414d49e5d2ff42914376067216619ab13d  env.rs
379f6b85f6ea19aab5d4c014819232e4e84aec62105923a40f5d5c511ec4ce2c  lib.rs
HASHES
else
  sha256sum apply.rs env.rs lib.rs
fi
grep '^pub const SAFE_BARE_REPOSITORY_CONFIG:' lib.rs > config.rs
sed -n '4,72p' env.rs > shell_environment.rs
cat > Cargo.toml <<'TOML'
[package]
name = "s19"
version = "0.1.0"
edition = "2024"
[[bin]]
name = "s19"
path = "probe.rs"
[dependencies]
regex = "1"
once_cell = "1"
tempfile = "3"
TOML
CARGO_PROFILE_DEV_DEBUG=0 cargo build -q --target-dir target
git init -q --template= repo
cd repo
printf 'old\n' > a.txt
git add a.txt
git -c user.name=Lab -c user.email=lab@example.invalid commit -qm base
printf 'after\n' > a.txt
git diff --full-index > ../change.patch
printf 'staged\n' > a.txt
git add a.txt
printf 'local\n' > a.txt
capture() {
    git show :a.txt > "../$1.index"
    git diff --cached > "../$1.cached"
    git diff > "../$1.unstaged"
    cp a.txt "../$1.work"
    git status --short
}
capture before
cp .git/index ../control.index
GIT_INDEX_FILE="$lab/control.index" ../target/debug/s19
capture control
for part in index cached unstaged work; do cmp "../before.$part" "../control.$part"; done
../target/debug/s19
capture after
cmp ../before.work ../after.work
if cmp -s ../before.index ../after.index; then
    cmp ../before.cached ../after.cached
    cmp ../before.unstaged ../after.unstaged
    echo 'PASS: staged and unstaged changes survived'
else
    cmp ../before.work ../after.index
    test ! -s ../after.unstaged
    if cmp -s ../before.cached ../after.cached; then exit 2; fi
    echo 'FAIL: staged became local, the working file stayed local'
    exit 1
fi
