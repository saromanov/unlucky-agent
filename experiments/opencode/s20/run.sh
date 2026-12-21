#!/usr/bin/env bash
set -euo pipefail
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
lab=$(mktemp -d)
trap 'rm -rf -- "$lab"' EXIT
cp "$(dirname "$0")/probe.ts" "$lab/"
cd "$lab"
ref=${HELPER_COMMIT:-refs/tags/v2.6.1}
[[ $ref == refs/tags/v2.6.1 || $ref =~ ^[0-9a-f]{40}$ ]]
mkdir source
curl -fsSL --retry 3 "https://codeload.github.com/anomalyco/opencode/tar.gz/$ref" |
  tar xz -C source --strip-components=1 --wildcards '*/package.json' '*/packages/core/*' '*/packages/util/*' '*/packages/schema/*'
if [[ $ref == refs/tags/v2.6.1 ]]; then
  echo 'e035ac911b22f7c7bff0778328ca37b8baf98b737da52d3f3136539e33bdc5e4  source/packages/core/src/git.ts' | sha256sum -c
else
  sha256sum source/packages/core/src/git.ts
fi
mkdir deps
echo '{"private":true}' > deps/package.json
npm install --prefix "$lab/deps" --ignore-scripts --no-audit --no-fund   effect@4.1.0 @effect/platform-node@4.1.0 @effect/platform-node-shared@4.1.0   diff@8.0.4 glob@13.0.5 minimatch@10.2.5 which@6.0.1 mime-types@3.0.2   cross-spawn@7.1.2 tsx@4.20.6
cd source
ln -s ../deps/node_modules node_modules
mkdir -p node_modules/@opencode
ln -s "$PWD/packages/util" "$PWD/packages/schema" node_modules/@opencode/
cp ../probe.ts .
node --import tsx probe.ts
