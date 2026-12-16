#!/usr/bin/env bash
# Build the off-chain detector without changing the system Hermes installation.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
build=$(cd "$here/../.." && pwd)/build/hermes
mkdir -p "$build"
work=$(mktemp -d "$build/source.XXXXXXXX")
version=1.13.3
digest=df845011d36120bc28d03c7acd9654aab9f9c2d1a056ef2481f6f0562887339a
# Cache only archives that pass the pinned digest. Never patch a Cargo registry checkout.
extract() {
    local archive=$1 url=$2 expected=$3 dest=$4
    if [[ ! -f "$archive" ]]; then
        if [[ "$archive" != "$build/"* ]]; then
            echo "Missing archive: $archive" >&2
            exit 1
        fi
        curl --fail --location --silent --show-error --retry 3 "$url" --output "$work/download"
        echo "$expected  $work/download" | shasum -a 256 -c -
        mv "$work/download" "$archive"
    fi
    echo "$expected  $archive" | shasum -a 256 -c -
    tar -xzf "$archive" -C "$dest"
}
extract "${HERMES_ARCHIVE:-$build/hermes-$version.tar.gz}" \
    "https://codeload.github.com/informalsystems/hermes/tar.gz/refs/tags/v$version" \
    "$digest" "$work"
rpc=tendermint-rpc-0.40.4
extract "${TENDERMINT_RPC_ARCHIVE:-$build/$rpc.crate}" \
    "https://static.crates.io/crates/tendermint-rpc/$rpc.crate" \
    35e0569a4b4cc42ff00df5a665be2858a39ff79df4790b176f1cd0e169bc0fc2 "$work/hermes-$version"
cd "$work/hermes-$version"
# Do not label the Hermes binary with the enclosing structsd commit.
export GIT_CEILING_DIRECTORIES="$work"
test -s "$here/hermes-v$version.patch"
patch -p1 -F 0 < "$here/hermes-v$version.patch"
patch -p1 -F 0 < "$here/operator-v$version.patch"
cp "$here/Cargo.lock" Cargo.lock
grep -q 'mod committed_header;' crates/relayer/src/chain/cosmos/query.rs
cp "$here/committed_header.rs" "$here/update.hex" crates/relayer/src/chain/cosmos/query/
export RUSTUP_TOOLCHAIN=${RUSTUP_TOOLCHAIN:-stable}
# curve25519-dalek 4.1.3 can select the affected AVX-512 backend on nightly.
case "$(rustc --version)" in
    *nightly*|*dev*) echo "Use stable Rust for the operator relayer" >&2; exit 1 ;;
esac
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-"$build/target"}
export CARGO_PROFILE_DEV_DEBUG=0
"${PROTOC:-protoc}" --version
cargo tree --locked -p ibc-relayer-cli -e normal --prefix none > "$work/dependencies.txt"
python3 "$here/check_dependencies.py" "$work/dependencies.txt"
# TelemetryState::new sets a process-global meter provider. Concurrent
# telemetry fixtures can attach counters to another test's registry.
cargo test --locked --workspace --lib --bins -- --test-threads=1
cargo build --release --locked -p ibc-relayer-cli
cp "$CARGO_TARGET_DIR/release/hermes" "$work/hermes"
"$work/hermes" version | grep -F -- '-structs.2'
mv "$work/hermes" "$build/hermes"
shasum -a 256 "$build/hermes"
