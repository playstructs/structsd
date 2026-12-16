#!/usr/bin/env bash
# Build the off-chain detector without changing the system Hermes installation.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
build=$(cd "$here/../.." && pwd)/build/hermes
mkdir -p "$build"
work=$(mktemp -d "$build/source.XXXXXXXX")
version=1.13.3
digest=df845011d36120bc28d03c7acd9654aab9f9c2d1a056ef2481f6f0562887339a
archive=${HERMES_ARCHIVE:-"$build/hermes-$version.tar.gz"}
if [[ ! -f "$archive" ]]; then
    if [[ -n "${HERMES_ARCHIVE:-}" ]]; then
        echo "HERMES_ARCHIVE does not exist" >&2
        exit 1
    fi
    curl --fail --location --silent --show-error --retry 3 \
        "https://codeload.github.com/informalsystems/hermes/tar.gz/refs/tags/v$version" \
        --output "$work/download.tar.gz"
    archive="$work/download.tar.gz"
fi
echo "$digest  $archive" | shasum -a 256 -c -
tar -xzf "$archive" -C "$work"
if [[ "$archive" == "$work/download.tar.gz" ]]; then
    cp "$archive" "$build/hermes-$version.tar.gz"
fi
cd "$work/hermes-$version"
# Do not label the Hermes binary with the enclosing structsd commit.
export GIT_CEILING_DIRECTORIES="$work"
test -s "$here/hermes-v$version.patch"
patch -p1 -F 0 < "$here/hermes-v$version.patch"
grep -q 'mod committed_header;' crates/relayer/src/chain/cosmos/query.rs
cp "$here/committed_header.rs" "$here/update.hex" crates/relayer/src/chain/cosmos/query/
export RUSTUP_TOOLCHAIN=${RUSTUP_TOOLCHAIN:-stable}
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-"$build/target"}
export CARGO_PROFILE_DEV_DEBUG=0
"${PROTOC:-protoc}" --version
cargo test --locked -p ibc-relayer --lib
cargo build --locked -p ibc-relayer-cli
cp "$CARGO_TARGET_DIR/debug/hermes" "$work/hermes"
"$work/hermes" version | grep -F -- '-structs.1'
mv "$work/hermes" "$build/hermes"
shasum -a 256 "$build/hermes"
