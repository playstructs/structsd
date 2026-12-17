# Structs genesis tooling

Use the offline commands to inventory an SDK export, preview exclusions, compare Alpha allocations and prepare a deterministic **rehearsal candidate**. The first three commands only print reports. `build` writes a genesis file and an audit to a new directory after two in-memory app imports. No command connects to a node, signs transactions or modifies the source export.

## Inventory

Use an unmodified, height-preserving `structsd export` with `app_state`. Keep the source and reports in separate files under the ignored `build/` directory. Reports contain the complete player and account index.

```sh
mkdir -p build/genesis
go build -mod=readonly -o build/genesis/review ./tools/genesis
build/genesis/review analyze build/genesis/export.json
build/genesis/review analyze --json build/genesis/export.json > build/genesis/inventory.json
```

`Height` is the export's `initial_height`. Record the actual cutoff block and block hash separately. `SHA256` covers the exact input bytes. Both commands accept `--sha256` with a lowercase hex digest from a trusted copy. A mismatch aborts the review. Use the same binary and export for independent comparisons.

Malformed inputs, ambiguous ownership and duplicate IDs in the indexed records cause a nonzero exit. An analysis can succeed with outstanding `Findings`. Review these even when supply reconciles. This projection reads selected fields and assumes a genuine SDK export. Full SDK genesis validation, module invariants and a launch rehearsal remain separate requirements.

## Preview proposed exclusions

Supply a nonempty JSON array of unique, canonical player IDs. The example below uses a placeholder ID. Replace it with a real ID from the inventory. Only an explicit list triggers a preview.

```sh
printf '%s\n' '["1-123"]' > build/genesis/players.json
digest=$(jq -r .SHA256 build/genesis/inventory.json)
build/genesis/review exclusions --players build/genesis/players.json \
  --sha256 "$digest" --json build/genesis/export.json > build/genesis/preview.json
jq '.Exclusions, .Plan' build/genesis/preview.json
```

`Exclusions` reports the proposed set as a whole. Follow individual IDs into `Players` and each key or vault into `Accounts`. `Objects` and `OtherPlayers` list reasons to review shared relationships. The tool follows ownership, delegation, infusion, guild, depot, provider, contract and power links, including downstream substations. It stops at other players. Permission and rank references are listed separately. A shared reactor can connect many players even if their individual capacity ultimately remains unchanged. This is a conservative review list. No other player or shared fund is automatically excluded.

`Plan` recomputes retained Ore, fleet resets, missing fleets and Command Ships for this scenario. All financial totals outside `Exclusions` remain the original inventory. A proposed exclusion never decides where its balances, stake or shared responsibilities go.

## Reading the report

- `BankTotals` sums all bank rows per denomination, including invalid addresses. Compare with `Supply`. `Custody` partitions those same balances. `Players[id].Bank` counts primary and secondary keys and the player's provisioned vault once. Guild and depot vaults, guild backing, provider collateral and earnings, and module accounts remain separate. `unattributed` means a valid address outside these recognized classes. These accounts are normal holdings. The inventory reports their count under `UnassociatedAddresses` and preserves their balances at the original addresses by default. They require no settlement or player registration.
- `ValidatorTokens` includes bonded and unbonded validators. The tool compares validator shares to delegations and balances to both staking pools. `Accounts[address].Delegations` keeps the exact shares. `FloorTokens` is the integer floor of shares times validator tokens divided by validator shares. `Exclusions.Stake` sums those estimates. Rounding can leave a remainder. Use original shares for migration. Pending unbondings use current balances. Redelegations are references because destination shares are already counted. These positions are backed by bank pools. Never add them to supply. Pending rewards and commissions still need separate settlement analysis.
- `AllocationPowerMW` is source power. A contract allocation without its agreement needs investigation. Provider and recovery pools must be reconciled even when there are no live agreements. Use [provider preflight](../provider_preflight/) for provider solvency checks.
- `Rules` records the planned treatment. Player-held Ore survives. Generator fuel is historical and lost, with no refund or second debit. The fleet plan uses canonical IDs and the current Command Ship catalog. A reset fleet starts without a planet. Ship activation waits for a rebuilt grid with enough capacity after valid allocations. Current testnet loads cannot determine the launch count.
- `Pending` lists outstanding inputs. Select the cutoff, exclusions, validator mapping and owed Alpha distributions before the build stage. No vesting is planned. Review any existing vesting accounts explicitly. Resolve invalid addresses separately without assuming a recipient.

## Model a distribution

Start with [the example plan](plan.example.json). It authorizes zero minting and no removals. Check the source digest independently. Choose a new rehearsal chain ID and an explicit UTC time. Every plan is tied to the exact bytes of one export. Every report identifies its source and plan by SHA-256.

```sh
jq --arg digest "$(jq -r .SHA256 build/genesis/inventory.json)" \
  '.source_sha256 = $digest' tools/genesis/plan.example.json > build/genesis/base.json
build/genesis/review model --plan build/genesis/base.json build/genesis/export.json \
  > build/genesis/base-model.json
jq '.Economy, .SourceAgreements, .Findings' build/genesis/base-model.json
```

Try a separate scenario. These example IDs must exist in the source. This example models 1 Alpha in new supply, split by weight, with no vesting. A single recipient of weight `"1"` receives the entire amount for a fixed obligation.

```sh
jq '.mint_limit_ualpha = "1000000" | .distributions = [
  {"id":"example-grant","from":"mint","amount_ualpha":"1000000",
   "recipients":[{"to":"1-1","weight":"2"},{"to":"0-1","weight":"1"}]}
]' build/genesis/base.json > build/genesis/scenario.json
build/genesis/review model --plan build/genesis/scenario.json build/genesis/export.json \
  > build/genesis/scenario-model.json
jq -s 'map({PlanSHA256, totals:.Economy.After, minted:.Economy.Minted,
             burned:.Economy.Burned, unsettled:.Economy.Unsettled})' \
  build/genesis/{base,scenario}-model.json
```

- All amounts and weights are canonical integer **strings**. One Alpha is 1,000,000 `ualpha`. No fractional base units, floating-point arithmetic or implicit mint allowance. The limit applies to gross issuance, even if a separate record burns Alpha.
- `from` may be `mint`, a retained player or guild ID for its vault, or a signing address. `to` accepts an owner ID or an ordinary `structs` address, including one new to the export. Verify control of all addresses independently. Never enter a vault address as a signing key. A transfer uses the source's original balance. Credits cannot fund another entry in the same plan.
- Use unique IDs across all distributions and settlements. The tool rounds exact proportional shares down, then assigns the remaining units by descending fractional remainder, breaking ties by ascending resolved address. An award that rounds to zero, a duplicate recipient within a group, an overdraft or a self-payment rejects the plan.
- `Economy.Entries` contains resolved debits and credits. `Changed` gives closing balances at affected addresses. `Before` and `After` include every denomination, including balances at valid unassociated addresses. The model independently checks the closing supply against opening supply plus issuance less burns. Staking, generator fuel and Ore never add to this figure.
- `exclude_players` uses the same ID array as the exclusions command. `drop_allocations` explicitly lists allocation IDs to retire. Inspect dependencies first. A model previews personal balances and fleet counts before the full application and allocation checks run.

### Preserve guild banks

`Economy.GuildReserves` reports each guild's token supply, collateral address and Alpha backing in base units. Both the supply of every guild token and the complete balance of each collateral account must survive unchanged. The guild treasury and the guild bank collateral address are separate accounts.

Player keys retain their guild tokens even if a plan excludes the player. Removing the association leaves the original signing address in control. A funded player vault needs its owner, so excluding a player whose vault holds guild tokens blocks the build. Retain that player or resolve vault custody before taking the export. Exclusion settlements cannot redirect personal guild tokens.

### Return provider balances automatically

Both `model` and `build` transfer every remaining denomination in the collateral and earnings pools to the vault of the player or guild recorded as owner at cutoff. For a deleted provider the recovery record supplies the owner. The tool adds to existing vault balances and creates missing vaults during the build. Only actual bank balances move. Pending earnings already come from the collateral pool. Guild tokens stay in their original denomination and the guild bank keeps its backing.

Review the payouts and any holds before building.

```sh
jq '.Economy | {payouts: [.Entries[]? | select(.ProviderID)], ProviderHolds, Unsettled}' \
  build/genesis/base-model.json
```

Each funded pool has one automatic entry ID such as `provider-10-1-collateral`, with one row per denomination. Each row identifies the provider, pool, owner, source and destination. `Recovery: true` identifies a recovery record. Remove any provider transfers from old `settlements` lists. The tool rejects manual pool transfers, including duplicates to the correct owner.

An agreement, nonzero agreement load, collateral reserve or legacy reserve flag blocks both pools for that provider. A funded pool also requires a known, retained owner. `Economy.ProviderHolds` explains each block and `Economy.Unsettled` shows the affected balances. The model can still preview unrelated payouts. The build requires all holds to be resolved. Settle obligations before the cutoff and pin the resulting export, or revise the exclusion list if it removes a funded pool's owner.

### Resolve outstanding balances

`Economy.Unsettled` also lists excluded and invalid balances requiring an explicit disposition. Only these accounts can be manual settlement sources. Use the exact address from the report, a recipient accepted by `to`, a denomination, a positive base-unit amount and a unique ID. An example row in `settlements` follows.

```json
{"id":"reviewed-credit","from":"REPLACE_WITH_EXCLUDED_ADDRESS","to":"1-123","denom":"ualpha","amount":"500000"}
```

Invalid bank addresses require the literal prefix `invalid:` followed by the original address, including the empty string if applicable. Only `ualpha` can have an explicit `burn` recipient. The example plan contains no such instruction. Ordinary balances outside indexed wallets stay at their original addresses. No automatic historical compensation is applied.

## Build a rehearsal candidate

```sh
build/genesis/review build --plan build/genesis/scenario.json \
  --out build/genesis/candidate-a build/genesis/export.json
structsd genesis validate build/genesis/candidate-a/genesis.json
build/genesis/review build --plan build/genesis/scenario.json \
  --out build/genesis/candidate-b build/genesis/export.json
cmp build/genesis/candidate-{a,b}/genesis.json
cmp build/genesis/candidate-{a,b}/audit.json
```

The output directory must be new. Retain the source, plan, binary revision, `genesis.json` and `audit.json` together. The audit gives each player's new ship ID, online status, primary capacity, connected power and allocation load, plus removed grants and allocations. The final checksum includes the trailing newline.

The tool preserves the export height, validator set, delegations, unbondings and SDK module state outside the explicit auth, bank and Structs changes. It creates new base accounts for new funded addresses and preserves existing account and replay data. It uses release-default Structs parameters, retains players and registered keys, valid grants, guilds, substations and approved allocations, and preserves ID counters. It removes old planets, structs, generator positions, production work and provider records. Each guild receives an empty disconnected depot. The first app import rebuilds the grid from staking and the retained allocations. The normal fleet cache creates a fresh Command Ship per retained player in numeric player order. A second import verifies the serialized candidate, consensus powers, bank rows and supply, player Ore, ship ownership, load and availability, and registered Structs invariants.

A build stops on unresolved balances, active agreements, exclusions involving live stake or surviving ownership, unresolved allocation links, overloaded sources, existing vesting, non-exported staking, genesis transactions, or external IBC state that requires a migration policy. End agreements before the cutoff or agree a settlement procedure first. The model remains useful for comparing budgets while those decisions are outstanding.

**Mainnet still needs a separate launch review.** A rehearsal intentionally retains the source validator keys and SDK clocks. It does not reset the chain to height one, choose validators, reassign stake, settle pending rewards or authorize distributions. Review SDK parameters, authorities, signing history, external assets and remaining findings against the approved cutoff. Run a separate multi-node boot and restore rehearsal with the final launch settings before signing a genesis.

## Tests

```sh
go test -mod=readonly -count=1 -cover ./tools/genesis
```

The synthetic export exercises amounts above 64 bits, fractional staking exposure, multiple keys, vaults and shared pools, permission links, cyclic grid dependencies, missing fleets, active contracts, legacy records, invalid data and repeatable JSON output.
