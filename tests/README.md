# Structs integration tests

## Local two-chain IBC transfers

Run the [two-chain test](../app/ibc_two_chain_test.go) from the repository root.

```sh
go test -mod=readonly ./app -run '^TestIBCTwoChain$' -count=1 -v
go test -mod=readonly ./app ./cmd/structsd/cmd -run '^TestIBC' -count=1 -v
go test -mod=readonly ./x/structs/keeper ./tools/ibc_preflight -count=1 -run 'Test(AlphaWindow|Inspect)'
```

Both are part of `make test`. The first starts two independent in-memory
Structs applications with temporary homes and separate validators. IBC-Go's
in-process relayer opens Tendermint clients, a connection and an unordered
ICS-20 channel, and relays packets, acknowledgements and timeout proofs.
The counterparty uses a test-only copy of the SDK transfer keeper with
ordinary bank policy to originate foreign coins. Test-only route approvals
are scoped to the two applications. The Structs side uses production wiring
and signed transfers. A separate test verifies a fresh channel cannot export
native Alpha without approval. This exercises local consensus
state and proof verification without external RPC, a relayer daemon,
live keys or public networks.

The second command adds asset restrictions, signing and permission failures,
transaction rollback, first-use vault withdrawals, address sweep gas,
IBC v2 rejection, provider recovery, governance limits, paused refunds and
offline AutoCLI transaction generation. The [release preflight](../docs/upgrades/v0.24.0.md#upgrade-preflight)
checks historical vouchers, provider pools and circuit permissions in an offline export.

### IBC recovery and persistent restarts

```sh
go test -mod=readonly ./app -run '^TestIBCClientRecovery' -count=1 -v
go test -mod=readonly ./tools/ibc_monitor -count=1
```

The recovery suite exercises the scheduled handler in memory and on separate
temporary GoLevelDB databases. It reopens the expired chain, reopens both
applications after their respective upgrades and reopens both after the Alpha
round trip. Each restart checks the commit height and hash. It checks the
original and substitute clients, refund, packet commitment, escrow, supply and
voucher burn. A separate restart verifies that a refused recovery completes
the upgrade without persisting a substitute or consuming a client ID.
The [operator check](../docs/upgrades/v0.24.0.md#monitor-both-ends-of-every-channel)
uses an in-process gRPC service in tests. All are included in `make test`.

### Native two-chain recovery with Hermes

Run the [integration test](run_hermes_recovery.py) from the repository root
with Python 3.11+, the repository Go toolchain and the [patched Hermes
detector](../tools/hermes/README.md). Building it requires Rust, Cargo and
protoc. The runner records the binary digest and version. Install OpenSSL 3+
for the ephemeral certificate checks. Hermes queries the new client through
loopback HTTPS and HTTP/2 gRPC endpoints. Both must reject a hostname
mismatch. The temporary CA is trusted only by these CLI invocations. The
packet and recovery exercises use the ordinary loopback transports.

```sh
make build-hermes
make test-ibc-recovery
```

The opt-in target defaults to `build/hermes/hermes`. Use
`HERMES=/absolute/path/to/hermes` to qualify a replacement with the same
detector telemetry. The target runs the monitor, signed evidence and Python
tests first. It starts two native validators, runs Hermes commands and starts the actual
Hermes daemon twice. Allow several minutes, including a two-minute expiry
wait and two Go builds. Stop other native Structs nodes first. The runner
checks loopback ports 37656, 37657, 39091, 38656, 38657 and 39092. It uses
fresh homes and disposable keys and stops only its own processes.

The first binary uses a Go overlay to reduce the minimum upgrade notice
from 100,000 blocks to 10. Each proposal schedules 60 blocks ahead with a
six-second voting period. Only the peer chain can originate the fixture
denominations `uosmo` and `uatom`. Both overlays approve exactly one native
Alpha route on the first chain. The fixture caps escrow at 32 and gross sends
at 39 `ualpha` to test exact boundaries and rejection above them. The peer
returns vouchers but cannot export native Alpha. The second overlay registers a
[local handler](fixtures/hermes_recovery.go.tmpl) with the exact peer
checkpoints compiled in. The release handler and public rules stay unchanged.
Never deploy either fixture binary.

1. Verify channel and client identities. Round-trip foreign vouchers through
   the signing address and both vaults. Check prohibited exports and deliver
   Alpha from all three sources.
2. Stop relaying. Leave 11 `ualpha` pending from the player vault, observe
   healthy, warning, critical and expired readings on each node, check for
   stalled detector alerts while both clients are still active and require
   an ordinary Hermes update to fail specifically because the client expired.
3. Vote, halt and upgrade each chain. Check the recovery events and original
   and substitute states against the reviewed headers. Require Hermes to
   advance the original clients and the monitors to return to healthy.
4. Relay the timeout, check the refund and run a second clearing pass. Send
   fresh Alpha over the same channel, then return all vouchers to their
   original owners. Restart both nodes again. Check balances, native supply,
   voucher burn, escrow, commitments and stored consensus records. The gross
   limit must still bind after the refund, returns and database restart.

Find the result in `build/ibc-recovery/hermes-*/status.json`. The directory
includes private test keys. Keep it local. For failures inspect `monitor.log`,
`hermes.log`, the daemon logs and each node's logs and transaction receipts.
An upgrade-needed halt on the scheduled block is expected. A checkpoint must
still have 30 seconds of its 120-second trust period left at that block.
If compiling or deployment takes too long, rerun with fresh homes and a
warm Go cache. Never reuse an expired checkpoint.

Both daemon runs must report successful history and live checks on both
original clients, healthy heartbeats and verification of the latest trusted
height. A disabled detector, empty log or successful packet relay alone fails
the gate. The runner also compares retained consensus timestamps, roots and
next-validator hashes against the peer's committed headers. Both local nodes
are honest. The [signed evidence tests](../app/ibc_misbehaviour_test.go)
use separate disposable in-process validators to exercise conflicting headers,
invalid signatures, client freezing and refusal of frozen-client recovery.

## Validator switch and state sync

Use the old and new binary paths from the focused rehearsal below. Run the
native tests serially. This test generates fresh validator keys in an ignored
private directory and never needs a public endpoint.

```sh
make build-cosmovisor test-cosmovisor
python3 -B tests/run_v024_consensus.py --old-binary "$ROOT/old/structsd" \
  --new-binary "$ROOT/new/structsd" --cosmovisor "$PWD/build/cosmovisor" --output-root "$ROOT"
```

The runner checks encrypted key exchange in both directions with temporary
keys. Two equally weighted validators vote on the old binary. Cosmovisor switches
both to the pre-staged daemon. Check the applied plan, executable digests,
block IDs, timestamps, app hashes and transaction results across the height.
A third node uses the two existing RPC witnesses and an independently compared
block hash to state-sync. Require an actual snapshot restore, agreement after
a bank transfer and a successful restart from disk. The loopback port sets
are 41656/41657/41901, 42656/42657/42901 and 43656/43657/43901.
Keep the generated homes private. Only share the sanitized report.

## Focused v0.23.0 to v0.24.0 upgrade rehearsal

For binary checks, the upgrade and consensus runners accept both Make's
`v0.24.0` and GoReleaser's `0.24.0` (likewise for the previous version).
The on-chain proposal and Cosmovisor directory still require exactly
`v0.24.0`. Prereleases and other suffixes fail the stable release check.

For release qualification, replace the two Make builds below with the
executables extracted from the matching platform archives. Verify both
archives against their release checksums and compare the extracted hashes
with `binary_sha256` and `new_binary_sha256` in the rehearsal manifest.
For an unpublished candidate, use the workflow's Go and GoReleaser versions
and `TM_VERSION` in a clean, disposable clone with pushing disabled. Tag
the candidate only inside that clone and run
`goreleaser release --parallelism 2 --skip=publish,announce`. A version
override alone can leave a development module version in the executable.
Check `go version -m` for the tag, full revision and `vcs.modified=false`.
Compare `dist/checksums.txt` across two clean builds of the same commit.
Pushing a release tag publishes the release.

Run from the repository root with the v0.23.0 tag, Python 3.11+ and free
loopback ports 26656, 26657 and 9090. The runner creates a private home,
generates disposable keys and refuses to run alongside another native node.
Its output contains test keys. Keep it under the ignored build directory.

```sh
mkdir -p build
ROOT=$(mktemp -d "$PWD/build/v024-upgrade-XXXXXX")
mkdir "$ROOT/source-v023"
git archive v0.23.0 | tar -x -C "$ROOT/source-v023"
make -C "$ROOT/source-v023" -o go.sum build VERSION=v0.23.0 COMMIT="$(git rev-parse v0.23.0^{commit})" BUILDDIR="$ROOT/old"
make -o go.sum build VERSION=v0.24.0 BUILDDIR="$ROOT/new"
python3 -B tests/run_v024_upgrade_rehearsal.py --old-binary "$ROOT/old/structsd" --new-binary "$ROOT/new/structsd" --output-parent "$ROOT"
STRUCTS_V024_REHEARSAL=$(find "$ROOT" -maxdepth 1 -name 'fresh-chain-*' -type d) go test -count=1 -v ./app -run '^TestV24Native(CheckpointDeterministicReplay|RestartInvariants)$'
```

The local commit timeout is 15 ms and voting takes 12 seconds. The test
keeps both versions' work and production requirements. Allow more than
14,000 blocks for the released extractor to earn Ore. Avoid starting near
midnight UTC because both post-upgrade jobs must finish in their opening
window. The runner passes an upgrade proposal and stops at the scheduled
halt, saves the native checkpoint and starts the candidate on the same home.
It checks exports, replacement events, bank and staking records, both legacy
proof rejections, four new proof receipts and persistence after restart.

The seed agreement expires during the Ore wait. After that wait Bob and Alice
fund two new agreements against the same provider from separate vaults. The
rehearsal requires both agreements and their allocations to survive the upgrade.
It checks each deposit, the shared load, the reserve at the last legacy
checkpoint and the collateral and earnings balances in both exports. After
reopening the database it closes Bob's agreement first, checks Alice's remaining
backing, then closes Alice's agreement. The final exports must show no residual
agreement, allocation or reserve for these contracts. See `transition-verification.json`
and `result.json` for the balances and per-agreement settlements in ualpha.

The Go replay compares four synthetic block results and exports from two
copies of the stopped pre-upgrade application database. A separate test
opens a temporary copy of the actual restarted application database after
agreement settlement and proof submission. Both run all seven Structs
invariants directly, plus staking and distribution checks. Use each replay
output directory once.
Separate offline tests run with
`python3 -B -m unittest discover -s tests -p 'test_v02*_upgrade_rehearsal.py'`.

Inspect `cold-reopen.log` and `restart.log` for consensus errors. With the
15 ms local commit timeout, the node can stop partway through proposing.
In the v0.24.0 archive rehearsal, both first proposals after restart logged
`invalid proposal signature` at round zero. Each height committed in round
one. Confirm the same height commits and subsequent blocks advance. Stop
and investigate repeated failures or conflicting signatures. Preserve the
validator's signing state and consensus WAL.

## Checking a migrated v0.24.0 copy

Before activation, use a stopped, isolated copy of the candidate chain after
it has applied the native v0.24.0 upgrade. Supply the original chain ID and
the home containing `data/application.db` (GoLevelDB). Allow temporary disk
space for another copy of that database. The test copies only application
state, opens the temporary copy and verifies the recorded upgrade height.
It needs no validator keys or running node.

```sh
STRUCTS_V024_MIGRATED_HOME=/path/to/stopped-copy \
STRUCTS_V024_CHAIN_ID=your-chain-id \
go test -mod=readonly -count=1 -v ./app -run '^TestV24MigratedCopyInvariants$'
```

Require a `PASS` for the test and a `height ... checked` log naming all seven
Structs invariants, staking and distribution. An unset home skips this test.
Check `fleet-defense-consistency` on the native database before either
restart. Import sends visitors home and rebuilds defense registrations,
so a successful restart alone cannot verify the original queues.
Investigate failures on the same snapshot before activation. In particular,
both export modes can preserve an unresolved provider or skipped guild.
The direct checks report these exceptions. SDK v0.53.9 leaves the shipped
crisis registry empty.

## Focused v0.22.0 to v0.23.0 upgrade rehearsal

`run_v023_upgrade_rehearsal.py` creates its own private single-validator chain,
generates disposable test keys, populates real v0.22.0 state, passes a governance
proposal, observes the old binary's upgrade halt, and starts v0.23.0 against the
same database. It uses only loopback endpoints, refuses other running native
nodes/occupied rehearsal ports, and stops only processes it started. Keep these
runs serial. The user's request to run an isolated local upgrade rehearsal is
authorization for these local broadcasts; otherwise ask before starting it.

Use a freshly built released v0.22.0 baseline and the current candidate, not an
old development executable whose version label happens to be v0.22.0. A build
from a Git archive needs an explicit `COMMIT` override because it has no own Git
metadata. These commands do not change branches or replace installed binaries:

```sh
REHEARSAL_ROOT=$(mktemp -d "$PWD/build/v023-upgrade-XXXXXX")
mkdir "$REHEARSAL_ROOT/source-v022"
git archive v0.22.0 | tar -x -C "$REHEARSAL_ROOT/source-v022"
make -C "$REHEARSAL_ROOT/source-v022" -o go.sum build VERSION=v0.22.0 \
  COMMIT="$(git rev-parse v0.22.0)" BUILDDIR="$REHEARSAL_ROOT/old"
make -o go.sum build VERSION=v0.23.0 BUILDDIR="$REHEARSAL_ROOT/new"
python3 -u -B tests/run_v023_upgrade_rehearsal.py \
  --old-binary "$REHEARSAL_ROOT/old/structsd" \
  --new-binary "$REHEARSAL_ROOT/new/structsd" \
  --output-parent "$REHEARSAL_ROOT"
```

The printed `fresh-chain-*` directory retains binary metadata/hashes, script
hashes, genesis, transaction receipts, node logs, an untouched native checkpoint,
before/after exports, migration block events, and result JSON. It contains local
test keys and must remain ignored build output. Failures retain their evidence;
reruns create a new directory. Local governance voting is shortened to 12 seconds;
the pending unbonding retains the normal staking duration.

The fixture has two players with funded vaults, a guild treasury, two planets,
a powered substation, a provider, a live agreement and a pending unbonding.
Verification requires exact Structs preservation except planet sectors, matching
planet migration events, unchanged staking positions, complete bank event replay,
and no replay of vault provisioning. After a native cold reopen, transactions
exercise cap set/clear, unauthorized cap rejection, sector-preserving rename and
new player/planet creation. This is a focused upgrade test, not `test_chain.sh`,
multi-validator consensus testing, or production-cardinality evidence.

Replay the stopped checkpoint twice through the real application with identical
synthetic ABCI requests, including a cold reopen in each run:

```sh
STRUCTS_V023_REHEARSAL=/absolute/path/to/fresh-chain-result \
  go test ./app -run '^TestV23NativeCheckpointDeterministicReplay$' -count=1 -v
```

This compares complete response hashes/events and exported state, and checks
vault ownership, collateral solvency, expiry liveness, native staking/distribution
accounting and reactor diversity. It refuses existing replay output directories.
The synthetic replay tests determinism; the separate native runner tests the
actual daemon halt/start path. The test is skipped during ordinary `make test`.

Offline verifier regression tests:

```sh
python3 -B -m unittest discover -s tests -p test_v023_upgrade_rehearsal.py -v
```

## Existing lifecycle scripts

Bash scripts that broadcast real transactions against a live `structsd` chain. They are separate
from the Go test suite (`make test`), which needs no chain and no daemon.

Prerequisites for all scripts: a chain running locally, with `alice` (genesis validator) and
`bob` (faucet) in the keyring. Scripts assume home `~/.structs` and `--keyring-backend test`.

Not safe to run concurrently — one test runner per chain. Each script exits non-zero if an
assertion fails.

## test_chain.sh

Full lifecycle: player setup, guild membership, planet exploration, struct building, mining and
refining, fleet movement and combat. A fresh chain is required unless using
`--resume-from`. Before writing fixtures, the script checks for no structs,
planets, guilds, substations or allocations and at most one initial player.
These bounded queries share one committed height; failed, malformed or partial
responses refuse startup rather than counting as empty state.

`make test-integration` runs this with no flags, which includes the proof-of-work phases and
spans **nine on-chain UTC dates**. Phase 7 completes extraction twice
on days 1–6 and refinement once on days 3–8. It waits for the ninth window
before the raid scenarios. Each transition polls committed chain time with
a 25-hour timeout. A skipped window fails the run. Leave enough time before
the first midnight for construction, activation and a proof. For a shorter
run choose one of the following flags.

```bash
bash tests/test_chain.sh --skip-mining
```

- `--production-smoke` — build both rigs, check the empty refinery rejection,
  restart the extractor with a fresh challenge, verify one credited step
  and its lock, then exit before the first overnight wait. Use a fresh chain.
- `--skip-mining` — skip ore mining, refinery build/refine and mining-dependent checks.
  Raid command-state scenarios still run. This avoids the slowest ore proof-of-work operations.
- `--extended-battle` — build all 13 fleet struct types and exercise every combat mechanic.
- `--log-battle` — write confirmed typed `EventAttack` details as JSONL under `tests/battle_logs/`. Rejected deliveries and unverified attempts remain separate records and do not increase the event count. A missing or invalid receipt/event fails log verification.
- `--resume-from N` — skip to phase N, recovering IDs by querying the running chain.

Phase 10 requires a live Ore Extractor and Ore Refinery when mining is enabled.
It restores both Command Ships and the required fleet locations, restores the
ore roles, and verifies the expected planet, owner, raider and active
ore clocks, then checks both local compute refusals and on-chain proof rejection.
Command recovery follows the fleet's command association and preserves its
current land/water/air/space ambit. A missing command is rebuilt on land; a live
command in another ambit must not be mistaken for a missing ship.
Unavailable fixtures, failed queries and unrelated errors fail coverage. After
the raid, both production starts must stay unchanged and the raider-arrival marker must clear.
Only `--skip-mining` opts out of these checks. Offline controls in
`test_chain_raid_pause.py` execute the actual shell blocks and transaction-result
helpers. `test_chain_production.py` exercises the day schedule, activation
checks, committed receipts, locks and asset deltas with offline fixtures.
Neither suite broadcasts transactions.

Shield refusals must match `shields_active` or the CLI's absent-window error.
The successful raid uses a common-height baseline and post-state at its delivered
receipt height. `raid_result.py` requires exactly one matching theft, successful
raid and proof event; verifies all stolen ore reached the raider; preserves buried
planet ore; and checks fleet recall, cleared queue links and unchanged production starts.
Zero-loot raids remain checked with `--skip-mining`; the mining-enabled fixture
must have ore to steal. A valid-looking response from a failed query is rejected.

Phase 11 restores both commands and Player 2's Tank on direct resume. The
Command Ship is moved to land for the Tank's weapon; a command with fewer than
three health is replaced so it can survive and counter. The live catalog,
confirmed receipt and state at its committed height must show two volley damage
and two counter damage. Tank armor does not reduce counters in the current
implementation. A wounded Tank may be destroyed by that counter; the command
must survive. Missing roles, failed queries and unrelated errors fail coverage.

Phase 12 reserves missing ships using current free slots and reuses live or
pending roles. It still initiates deferred builds before completing the ships
needed immediately. The two Battleships and two Tank roles must be distinct;
the armor-piercing target is restored to full health, and Player 2's Battleship
stays unbuilt for Phase 13. Batch deactivation requires a delivered missing-object
rejection with both ships unchanged, then exact status events and height-pinned
state for deactivation and each reactivation. A query failure cannot masquerade
as an offline ship.

RG2 (relocated-defender regression) requires its combat roles. It reuses live
structs, completes pending builds, activates offline structs or rebuilds missing
ones. No free slot or a failed prerequisite fails the phase. Its assertions require
the stale defender registration, a confirmed attack receipt and struct/fleet
state at explicit heights; an unavailable fixture cannot count as coverage.

The evasion phase likewise requires all eight scheduled attacks. It validates the
live weapon/defense configuration, clears registered defenders that would obscure
unit evasion, and checks exact damage, target counters and resulting state against
each confirmed receipt. It accepts either random result and reports the observed
counts without testing a probability from eight attempts. Shared recovery moves
a fleet home before rebuilding and returns it afterward; command ships wait for
their separate command slot instead of taking an ordinary ambit slot.

The attack-run phase requires all 15 cases. `attack_run.sh` restores six distinct
fighter roles and each case's target/defenders as needed; `attack_run.py` verifies
the live catalog, actual defender registrations, projectile/counter receipts and
canonical state. The matrix includes nonparticipating Mobile Artillery/Destroyer
registrations, genuine SAM/Submersible cross-ambit counters, Battleship blocks,
lethal counters that prevent a volley, and both visiting-fleet directions.
Destroyed fixtures cannot silently remove a case. Slot selection rejects failed
or inconsistent queries and waits only when a valid occupancy array is full.
Counter/block cases also require enough attacker health to reach their intended
path. A damaged fighter is removed by an independently checked ordinary command
ship attack before rebuilding, so spare hulls do not fill every slot. Preparation
receipts are recorded separately and do not count toward the 15 cases.

Phase 13 restores its full matchup on direct resume and requires four confirmed
results: unbuilt-target refusal, primary-weapon range refusal, armor-piercing Tank
damage, and the defended Command Ship attack. The SAM, Submersible and both
Battleships can all counter into space. Their first three counters in byte-sorted
struct-ID order must destroy the full-health attacker before its volley; the
fourth defender, blocker and target must cause no later damage. Every result is
checked against committed health and exact event identities. The unbuilt target
and a wounded armor target are recreated when necessary on a later resume.

Phase 14 requires all three Cruiser-versus-Interceptor attacks, including one
with the Command Ship offline. It restores destroyed targets and checks the
delivered attack event against health at explicit heights. The offline case
also requires the same living Command Ship to remain offline and unchanged.
Defense set/clear checks both sides of the relationship; stealth toggles must
change the Bomber's visible state. These fixtures are restored on phase-14
resume, so missing earlier builds cannot silently remove coverage.

Phase 13b also restores its Command Ship, SAM and Stealth Bomber on direct
resume. It establishes a defense assignment before clearing it, checks both
the protected list and defender's reverse index, and verifies the restored
assignment. A resumed hidden Bomber is revealed before testing both stealth
transitions. Failed queries, missing objects and inconsistent attribute queries
fail the phase; a missing Bomber cannot skip it.

Phase 15 restores both commands, a Field Generator and its attacking Tank. It
finishes any pending build/activation before taking a height-pinned baseline
from the generator, player, type catalog and infusion inventory. The fixture
requires zero or one position belonging to Player 4's vault at rate two with
zero commission; unexpected owners, extra positions or incomplete pagination
fail before its top-up. Pending restoration gets a bounded wait. Existing fuel
is included in the destruction expectation, so a resumed funded generator must
lose both its old output and the newly purchased output when destroyed.

Phases 17–17c recover the five dedicated fleet players without reallocating power
already committed to their feeder or re-exploring an existing planet. An
interrupted allocation creation can finish its connection. Missing/offline
commands are rebuilt/activated; fleets return home before queue checks and
commands share the land ambit for combat. Queue refusals must identify
`queue_full`. Both attack directions are mandatory, with exact delivered damage,
surviving-target counter damage and historical health/destruction checks. A
counter-killed command is restored before the next scenario, and the final
visitor kill must recall its fleet and release the queue slot. These phases also
support direct `--resume-from 17b` or `17c` after earlier combat attrition.

RG1 (defender counter kills the attacker before a volley) is also required.
It restores a non-evading Starfighter target and a distinct same-ambit Battleship
defender. If the attacker lacks the required one health, it replaces a damaged
fighter when necessary and uses a verified guided attack to reduce a fresh
fighter from three health to one. The preparation accounts for the target counter
too. Both preparation and regression require exact receipts and canonical state
at the confirmed height; neither missing fixtures nor prior battle attrition can
skip the regression. Defender registration and the visiting fleet queue are
checked before the attack, and the registration is cleared afterward.

Extended-battle case B6 (Frigate in space attacking a Pursuit Fighter in air)
restores both roles and the fleet position after earlier combat. It uses the same
confirmed evasion/state checks, with a separate extended-battle outcome and no
contribution to the eight EV cases. The catalog must allow the Frigate to target
air; the Pursuit Fighter's air-only weapons must never counter the space attacker.
Command recovery updates both P3 command aliases used by later script phases.

The dead-bomber ordering case C1b is required. It restores the bomber, Mobile
Artillery target, Tank blocker and High Altitude Interceptor counter. The Tank
must sort before the interceptor by the actual byte order of struct IDs. If it
does not, bounded, verified combat retires and replaces defenders, including the
case where decimal ID width changes. The bomber is revealed and prepared at
exactly one health through a verified interceptor hit; a two-health bomber is
retired before replacement. The regression must identify the lethal interceptor
counter, report no block or projectile damage, and preserve the target and both
defenders' committed health. Setup attacks do not count as regression attempts.

The remaining group C checks are required too. C2 preserves the Battleship versus
Battleship matchup with a Frigate and Starfighter defending. Every attempt checks
exact counters, evasion, block damage and committed health. It retries after
attrition until a block is observed, and fails after 32 verified attempts without
one. Evasion and an attacker killed before firing never count as blocking.

C3 requires exact Tank armor reduction. C4 requires two confirmed hits taking one
full-health Starfighter through destruction, replacing a counter-killed attacker
between shots when necessary. C5 requires an actual delivered off-ambit refusal,
unchanged combat state, and a same-ambit Command Ship hit; command defeat must
return the fleet home, after which the fixture restores its command and battle
position. These checks can rebuild units and therefore add proof-of-work time.

Group E also requires its full planetary cannon sequence. A Battleship damages
the extractor and takes cannon fire; Mobile Artillery hits the same extractor
without taking cannon fire; a Tank attacks a fleet target without triggering the
cannon. Verified artillery hits soften the cannon to two health, then the Tank
kills it without retaliation. That delivery must remove one cannon and thirteen
shield strength. Finally, a Battleship destroys the same extractor with no cannon
damage. Every attack checks its receipt and delivery-height unit and planet state.
Wounded planet fixtures are retired through verified combat and rebuilt when
needed; missing fixtures and failed queries are failures, never skips. Repeating
this group rebuilds the cannon and extractor and can take several minutes.

JS1 requires three delivered unguided Battleship hits against a planet-category
Ore Extractor on the owner planet of an active Jamming Satellite. It verifies
the satellite, the exact one-third interception rate, each attack receipt and
the delivery-height health and planet state. It restores lost roles between
shots and reuses an existing satellite rather than exceeding its build limit.
Fleet targets never substitute for the extractor. The deterministic Go test
separately proves guided jamming, unguided bypass and the fleet exclusion with
an interception rate of one.

## ante_regression.sh

Replays the incident 2026-05 shape: a single transaction carrying two `MsgStructDefenseSet`
messages from the same registered player. Asserts the broadcast is rejected with `structs-ante`
code 2020 (`ErrDuplicateChargeInTx`) — a success is a regression.

Needs a player with a built combat struct and two protectable structs, which phase 1+ of
`test_chain.sh` produces:

```bash
PLAYER_KEY=player_3 \
DEFENDER_STRUCT_ID=5-1702 \
PROTECTED_STRUCT_ID_1=5-1657 \
PROTECTED_STRUCT_ID_2=5-1658 \
make test-ante-regression
```

Optionally set `NODE` (default `tcp://localhost:26657`) and `CHAIN_ID` (default
`structslocal-1`). Exits 0 when the fix holds, 1 on regression, 2 on a missing prerequisite.

## test_upgrade.sh

The runner targets v0.21.0 → v0.22.0. Earlier native upgrade and cold replay
results predate the September 23 reactor replacement and do not certify its
candidate. Re-run the current gates
and frozen evidence in the [v0.22.0 test audit](../docs/upgrades/v0.22.0-test-chain-audit.md).
Offline preparation is available through
`build_upgrade_binaries.sh` and
`python3 -B tests/prepare_upgrade_rehearsal.py --output-parent /existing/directory`.
The latter preserves the released fixture and prepares isolated CLI routing;
it does not initialize a chain or run transactions. See the
[v0.22.0 test audit](../docs/upgrades/v0.22.0-test-chain-audit.md).
Adding `--bootstrap` creates test keys and a validated offline genesis in the
new rehearsal directory. It refuses existing homes and still does not start a
node or broadcast transactions.

The live runner requires a fresh bootstrapped artifact. It populates release-era
state, confirms the governance proposal and vote, captures the upgrade boundary,
swaps binaries, captures block events and compares staking exports. It stops only
its own processes, refuses occupied default ports, and checks for any active
native Structs node immediately before startup, including custom-port nodes.
It preserves logs/exports.
Population failure aborts before governance. Event associations supply the vault
map for staking verification. These checks do not constitute release approval:
The runner also replays all-denomination bank events against the boundary exports
and checks that associated source balances reached their owner's vault. It rejects
unexpected transactions in that comparison window. Vesting events must also
match complete exported vault accounts and source identity conversions, preserve
the original source schedules and reconstruct ordinary delegated backing.
Infusion records and effective grid values must also match event replay.
`diversity-verification.json` separately checks the exact owner bonus from
commission-rounded infusion shares, aggregation across addresses, generator
exclusion, clipping and owner capacity, then compares owner-summary events.
The native export/restart runner applies the same independent check and requires
one first-block reset before replayed summaries. Pending native backing remains
a separate check; an old checkpoint whose unbondings mature during replay cannot
satisfy the exact pending-entry migration comparison.

### Fleet Depot

Phase `fd` runs after the provider fixtures and before phase 18. It uses
the existing two guilds and a fleet at home. The phase funds two depots,
connects them, builds and sells a Tank, immediately reuses its slot, resells,
imports, ejects and sabotages. It then settles the vault balances and replays
the five confirmed trade receipts twice across a SQLite database restart.
The proof target remains 600 million even under `--fast-production`.
Use `--resume-from fd` on the prepared pre-market state, before the first
funding transaction. See the [CLI and event guide](../docs/upgrades/v0.24.0-fleet-depot.md).

### Accelerated production

The isolated runner can set shorter windows and lower work in a new local
genesis. It launches a node and broadcasts local transactions. Use a separate
existing output directory and stop other native Structs nodes first.

```bash
python3 -B tests/run_full_lifecycle.py --binary build/v024/structsd \
  --output-root "$PWD/build/v024" --fast-production
```

The fast preset sets `work` to 4,096, `windowSeconds` to 120,
`mineSteps` to 2 and `refineSteps` to 3.
Phase 7 takes four productive windows followed by the next unlock.
Allow 8–10 minutes for those boundaries, plus construction and other phases.
The test re-arms both rigs in a fresh short window for the raid.
The runner saves the selected settings in its frozen manifest.
To keep the standard 3/6 payout cadence while shortening the wait,
append these arguments to the fast command.

```bash
--production-work 4096 --production-window-seconds 60 \
  --production-mine-steps 3 --production-refine-steps 6
```

The duration is in seconds. Use 86,400 for days, 3,600 for hours, 60 for
minutes or a smaller integer for in-process tests. Allow for charge,
inclusion in separate blocks and CLI latency on a real chain. A window
shorter than two blocks may allow no successful proof. Work stays fixed across windows.

`test_chain.sh` reads the active settings from `production-window`.
Existing chains keep their rules. Governance proposals cannot modify
production parameters. See the [release notes](../docs/upgrades/v0.24.0.md#production-parameters-and-governance)
for the validation ranges. Use `--production-smoke` directly on the shell
script for a single step. Neither test mode changes build or raid difficulty.

### Full fresh gameplay acceptance

For release checks, run both modes separately:

```bash
python3 -B tests/run_full_lifecycle.py --binary /path/to/candidate/structsd \
  --output-root /existing/evidence-directory --skip-mining
python3 -B tests/run_full_lifecycle.py --binary /path/to/candidate/structsd \
  --output-root /existing/evidence-directory
```

Each invocation freezes the current source and binary, creates fresh local
`alice`/`bob` keys, validates genesis, runs extended battles and battle logging,
exports the result, then reopens the database for three more blocks. Source,
configuration and binary hashes are retained beside logs and process status.
It refuses other native nodes and uses dedicated loopback ports 36656 (P2P),
36657 (RPC) and 39090 (gRPC). Leave these ports free. A Docker node on the
default ports can stay running. The runner never stops unrelated processes.
The wrapper pins home, chain ID and RPC for every network command. Local gRPC
must remain enabled because SDK startup otherwise omits simulation query routing.
Both commands above retain the release production settings.
A script failure preserves the failed fixture and does not count as acceptance.

For a nonzero-bonus native lifecycle after a successful isolated upgrade, run:

```bash
python3 -B tests/run_diversity_lifecycle.py /path/to/verified-rehearsal \
  --binary /path/to/candidate/structsd --output-root /existing/evidence-directory
```

This requires the local `alice` and `bob` fixture keys, copies the stopped home,
creates a small second validator, and checks vault infusion, defusion,
cancellation and native database reopening. It saves height-pinned paginated
query evidence and transaction receipts. It refuses occupied rehearsal ports.
The second validator is not started; the fixture's original validator retains
enough voting power for local consensus. It neither alters the source home nor
broadcasts to a remote chain. Run `run_export_restart.py` on its resulting `chain`
directory for both genesis import modes with nonzero diversity.
For signed native cap refusal, failed required guild migration, downtime and
sticky activation across database reopening, run a separate fresh fixture:

```bash
python3 -B tests/run_reactor_cap_lifecycle.py --binary /path/to/candidate/structsd \
  --output-root /existing/evidence-directory
```

This fixture explicitly lowers only the cap's activation threshold to two
validators and the downtime window to 1,000 blocks. Cap percentage and diversity
parameters retain their production defaults. Its two offline additional validators
together have less than one-third of voting power, so the local primary can keep
committing. The owner spreads stake across all three reactors.
Rejection assertions use signed, fixed-gas transactions and exact committed error
codes rather than simulation failures. Successful native outflow, failed native
and vault deposits, failed cancellation, guild membership/stake rollback, the
same player joining by enabled rank purchase without moving stake, bonus loss
on native downtime, persistent activation and cold reopening are checked.
It freezes source/binary/configuration, saves query and transaction receipts, and
uses the same serial-node/port rules as the other runners. `--prepare-only`
creates the offline fixture without starting a node.

Allocation replacements/deletions must reconstruct the full exported inventory;
each legacy undeclared mode requires exactly one replacement to static, while
declared modes remain unchanged. The runner saves `allocation-verification.json`
and refuses missing or inconsistent migration events. Final
release acceptance still requires the remaining vesting cases, native queue
completion/spendability, ordinary agreement payments, economic/queue invariants,
production cardinality, chain-event accuracy/delivery and the full audit.
Indexer implementation and downstream ingestion testing are separate user-owned work.

```bash
bash tests/test_upgrade.sh /path/to/fresh-bootstrapped-rehearsal
```

- `--new-binary` selects the v0.22.0 executable; default `build/structsd-v0.22.0`.
- `--population-timeout` bounds the release fixture run in seconds (default 7200).
- `--vesting-proof-tool /path/to/legacyvestingproof` adds all four SDK vesting
  account types, an unassociated delayed control and ordinary active/pending
  stake. `--vesting-only` selects that focused fixture without repeating gameplay.
- `--live-agreements` creates three confirmed legacy contracts sharing a fresh
  provider pool after the full released fixture has finished its own teardown.
  The contracts use rate 3 ualpha, capacities 2/1/3 and durations 800/810/820
  blocks, with provider/consumer cancellation penalties 0.5/0.25. Receipts and
  identities are saved in `agreement-seed.json`; ambiguous identities or altered
  terms abort before governance. This flag requires fresh full population.
  The upstream source is the fixture player's current, player-owned substation:
  the released script already allocates all of Alice's player capacity there.
  The helper resolves and checks ownership before sending any seed transaction.
  Whenever the boundary has live agreements whose expiry follows the comparison
  window, the runner also verifies unchanged terms, allocation power, provider
  clocks/load and both pool balances, including during cold replay. It saves
  `provider-accounts.json` and `agreement-verification.json`. Later expiry and
  settlement remain separate continuation checks.
- `--replay-checkpoint` treats the directory argument as a stopped
  `upgrade-checkpoint`, creates a private clone and runs the candidate there.
- Rebuild versioned binaries after code changes. Each rehearsal needs a fresh
  prepared artifact; the runner does not reuse or delete an existing chain home.
- Starting the live runner requires the authorization described in `AGENTS.md`.

`continue_upgrade_vesting.py` exercises a dedicated short fixture after its
original upgrade and matching cold replay have both passed. It requires a
1,800-second schedule setting and a 600-second unbonding period prepared in the
private genesis before startup. The ordinary source must contribute 800,000
ualpha of delegated backing and two distinct 100,000-ualpha unbondings must remain
pending after migration. Perform the cold replay immediately, then start
continuation on the original home before the first periodic installment:

```bash
python3 -B tests/continue_upgrade_vesting.py /path/to/short-rehearsal \
  --replay /path/to/short-rehearsal/structs-upgrade-replay-CHILD \
  --new-binary /path/to/frozen/structsd-candidate
```

The driver records each observation at one explicit height, compares native bank
spendability with an independent per-source vesting model, observes both queue
completions separately, locates each first mature block by its exact timestamp,
and requires matching native completion, vault-credit and unbonded-pool-debit
events. It also requires delivered allowed/refused transfers and reopens
the database for continued operation. Evidence goes to an exclusive
`vesting-continuation` directory. A missed boundary or incomplete run fails;
existing evidence is preserved. The driver is covered by offline controls;
successful native execution of the new mixed short fixture remains outstanding.

For the combined `--live-agreements` fixture, keep pruning disabled in the private
`config/app.toml` from before startup so historical export heights survive.
After vesting continuation has passed and stopped its node, verify the three
legacy contracts through expiry:

```bash
python3 -B tests/run_upgrade_agreement_expiry.py /path/to/short-rehearsal \
  --new-binary /path/to/frozen/structsd-candidate
```

This driver briefly reopens the original home to collect complete historical
`block_results`, then stops it before exporting the selected heights. It rejects
any transaction in the interval, changed service terms/load/checkpoints or earlier
provider payments, and checks exact aggregate earnings, individual holdbacks,
residual collateral and per-block deletion/payment events. The interval lies
between the continuation's initial sends and its later timed-unlock transfers.
The original upgrade/cold-replay proof remains separate. Full RPC envelopes,
exports, hashes and failures are preserved under an exclusive `agreement-expiry`
directory. This is healthy ordinary expiry evidence; it does not cover outages
or repricing. A completed continuation and unchanged frozen binary are required;
the driver never starts alongside another native node or sends transactions.

## Native genesis export/restart

After the source local chain is stopped, run both export modes sequentially:

```bash
python3 -B tests/run_export_restart.py /path/to/stopped/chain \
  --binary /path/to/frozen/structsd \
  --output-root /path/to/existing/evidence-directory
```

`--preflight-only` checks inputs and the serial-run guard without exporting or
starting a node. The driver refuses an active native Structs node, including one
using custom ports. It exports the source at preserved height and zero height,
creates separate private homes with distinct local chain IDs, imports each
genesis and commits at least three blocks. It uses localhost ports 29656/29657,
disables peers and API/gRPC servers, and copies only the local validator key into
each freshly initialized home. Source databases and signing state are not copied
or reset. No transactions are sent. The source validator must belong to the
exported set so the isolated test node can produce blocks.

For each mode, the driver saves the original export, imported genesis, public
block results, a new export at the exact observed height and a verification
report. `verify_export_restart.py` checks every bank denomination against public
debit/credit events, reconciles supply against mint/burn events and bank totals,
and checks auth identities, vault owners, membership/ranks, guild settings,
signing associations/nonces, activation and the staking operation-ID counter.
It does not assert all gameplay/staking state or independently prove zero-height
preparation: those retain their real-SDK and lifecycle tests. A prepared driver
or passing offline verifier is not evidence that a native restart has run.

## test_chain_v0.15.0.sh

Historical frozen copy of `test_chain.sh` as it stood at v0.15.0. It is not used
by the current upgrade runner; don't run it against a current chain.

### Ordinary payment checks after billing-history removal

Phase 16 uses `agreement_terms.py` to price confirmed open/resize/extension/close
receipts with integer arithmetic. It verifies both immediate resize refunds in
the consumer vault and checks that two exact halvings conserve all prepaid
service. Phase 16b checks cancellation priority and expiry. Phase 16c
uses `provider_lifecycle_accounting.py` for two live contracts, a lazy checkpoint
withdrawal, then immediate consumer settlement and final pool draining.
Phase 16d prices 1,000 mW increments at 3 ualpha per block. It rejects
unusable provider ranges and partial purchases or resizes, then checks the
physical load, deposit, extension charge, elapsed-block earnings and refund
against the actual delivered heights. Phase 16e checks a sub-unit cancellation
fee, final holdback release and retirement across two transactions with an
intervening refused sale. Earlier phases exercise the default price per mW. There is no polling of historical claims or
background billing workers.

The quiet-upgrade and expiry oracles in `verify_upgrade_agreements.py` and
`verify_upgrade_agreement_expiry.py` preserve contract start heights and provider
clocks through migration, then check aggregate checkpoint rounding and individual
holdback rounding against exact block receipts and pool balances. The quiet
migration fixture must finish before any expiry; outages, concurrent transactions
and repricing require separate fixtures. Passing Python fixtures is not evidence
that a final native upgrade/lifecycle rehearsal has run.

## v0.23.0 substation connection capacity maximum

Phase 4 of `test_chain.sh` sources `substation_capacity_maximum.sh` and exercises
an isolated station with a 100,000-power feeder. It checks zero/unlimited behavior,
setting/lowering/removing the cap, unauthorized rejection, player connection
changes, incoming and outgoing allocation changes, and the absence of redundant
connection-capacity grid events while capped. Repeated identical settings must
emit neither maximum nor share writes. It restores player links and the main
feeder power before the remaining lifecycle phases.

The scenario requires a v0.23.0 binary with the new transaction. It does not skip
silently on older binaries. Offline checks (no chain or broadcasts):

```sh
bash -n tests/test_chain.sh tests/substation_capacity_maximum.sh
python3 -B -m unittest discover -s tests -p test_substation_capacity_maximum.py
```

Signed transaction authorization/rollback and export/import preservation are also
covered by Go app/module tests. The shell checks above validate the test harness;
they do not replace a live lifecycle run.
