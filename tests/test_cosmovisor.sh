#!/usr/bin/env bash
# Upstream's process fixtures copy directory modes, create symlinks and run
# shell scripts. The module cache is read-only and strips executable bits.
set -euo pipefail
cd "$(dirname "$0")/../tools/cosmovisor"
export GOWORK=off
go mod tidy -diff
go mod verify
module=cosmossdk.io/tools/cosmovisor
source_dir=$(go list -mod=readonly -m -f '{{.Dir}}' "$module")
mkdir -p ../../build/cosmovisor
work=$(mktemp -d "$PWD/../../build/cosmovisor/test.XXXXXXXX")
go test -mod=readonly -c -o "$work/visor.test" "$module"
cp -R "$source_dir/testdata" "$work/"
cd "$work"
chmod -R u+w testdata
find testdata -type f -name dummyd -exec chmod u+x {} +
./visor.test -test.v -test.timeout=2m \
    -test.run '^Test(ParseUpgradeInfoFile|PlanDisableRecase|LaunchProcess|PlanShutdownGrace|SkipUpgrade|UpgradeSkipHeights)$'
