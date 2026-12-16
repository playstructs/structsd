# Hermes detector for Structs v0.24.0

The [source patch](hermes-v1.13.3.patch) targets the
[Hermes v1.13.3 source tag](https://github.com/informalsystems/hermes/tree/v1.13.3).
Its CLI crate declares 1.13.2. This build reports `1.13.2-structs.1`.
The change runs entirely in the relayer. It adds no chain events, transactions
or consensus rules to Structs.

## Build and qualify

From the Structs checkout, use a recent stable Rust toolchain, Cargo, a
working `protoc`, curl, tar, shasum and patch. The local rehearsal also
requires Go and Python 3.11+. Run both commands after changing the patch,
Hermes version, SDK, IBC-Go or CometBFT.

```sh
make build-hermes
make test-ibc-recovery
```

[build.sh](build.sh) downloads the source tarball or reads the file named
by `HERMES_ARCHIVE`, verifies its pinned SHA-256, applies the patch to a
fresh extraction and uses upstream's Cargo.lock. Set `PROTOC` to an absolute
path if required. It builds a development binary in `build/hermes/hermes`
for testing and leaves the system installation alone. Retain the version,
binary digest and [rehearsal report](../../tests/README.md#native-two-chain-recovery-with-hermes)
for each candidate. Qualify the actual operator binary again before deployment.
A replacement must demonstrate the same checks on both chains.

## What is checked

The stock worker could stop on IBC-Go v10.7.0 update events lacking a header.
For those events, startup and live processing look up the host's indexed
transaction by client and consensus height. [The decoder](committed_header.rs)
requires a single successful match, matching transaction hash, one message
index and a matching top-level Tendermint client update. [The test vector](update.hex)
contains a public MsgUpdateClient from the disposable rehearsal.

Hermes keeps headers already supplied by the event. It checks source chain,
client and height before passing the update to its existing Tendermint
detector and evidence path. A missing header is never filled from a peer
block. That block is the independent comparison. Witness errors propagate
to the retry queue and cannot produce a successful check. The transaction hash is a
consistency check against the host RPC response. Use a trusted host with
transaction indexing enabled and retain historical transactions, blocks and
validator sets throughout the trusting period. Nested messages and ambiguous
matches require investigation.

## Monitor the worker

Enable client misbehaviour detection and preserve the daemon's JSON logs.
Use a separate log for each daemon and protect it against untrusted writes.

```sh
RUST_LOG=ibc_relayer=info build/hermes/hermes --config "$HERMES_CONFIG" \
  --json start --full-scan >>"$HERMES_JSON_LOG" 2>&1
```

Follow the [monitoring procedure](../../docs/upgrades/v0.24.0.md#monitor-both-ends-of-every-channel)
for each client. Use an independently operated witness in a public deployment.
The detector logs `ibc_header_verified` only after its check returns without
evidence. The worker emits `ibc_detector_heartbeat` every ten seconds when
responsive. A healthy heartbeat alone cannot cover an unverified height.

- `ibc_verification_error` means the worker could not finish a check.
  Check indexing, peer identity, history retention and RPC availability.
  Startup scans retry after 15 seconds. Failed live updates are retried
  individually after 15 seconds, including during quiet periods.
- `ibc_detector_backlog_full` means the 32-entry live retry queue filled.
  New live checks continue with a degraded heartbeat. Restore historical
  access, audit the missed heights and restart the worker.
- `ibc_history_boundary` marks an unindexed height with no older active
  state, as seen at client creation and recovery. Confirm the anchor against
  the reviewed checkpoint. Hermes cannot establish its provenance from
  the absence of a transaction. A gap above another active state is an error.
- `ibc_history_time_limit` marks a truncated startup scan. Audit older
  states separately. The existing 120-second scan budget limits coverage.
- On a mismatch or evidence report, preserve the logs and headers, verify
  against independent sources and escalate. Frozen clients remain ineligible
  for the expired-client recovery procedure.
