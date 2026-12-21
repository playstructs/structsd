package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Synthetic export. The validator has lost value, the player has two keys,
// and tokens are in transit. Shared custody is deliberately nonzero.
func fixture(t *testing.T) string {
	t.Helper()
	addr := func(raw []byte) string {
		a, err := bech32.ConvertAndEncode("structs", raw)
		require.NoError(t, err)
		return a
	}
	vault := func(id string) string {
		a, err := types.VaultAddress(id)
		require.NoError(t, err)
		return addr(a)
	}
	return strings.NewReplacer(
		"$primary", addr(bytes.Repeat([]byte{1}, 20)),
		"$secondary", addr(bytes.Repeat([]byte{2}, 20)),
		"$other", addr(bytes.Repeat([]byte{3}, 20)),
		"$personal", vault("1-1"),
		"$guild", vault("0-1"),
		"$collateral", addr(authtypes.NewModuleAddress(types.GuildBankCollateralPool+"0-1")),
		"$provider", addr(keeper.GetProviderCollateralPoolLocation("10-1")),
		"$bonded", addr(authtypes.NewModuleAddress("bonded_tokens_pool")),
		"$unbonded", addr(authtypes.NewModuleAddress("not_bonded_tokens_pool")),
	).Replace(`{
 "chain_id":"test","initial_height":"55","app_state":{
 "auth":{"accounts":[
  {"@type":"/cosmos.auth.v1beta1.ModuleAccount","name":"bonded_tokens_pool","base_account":{"address":"$bonded"}},
  {"@type":"/cosmos.auth.v1beta1.ModuleAccount","name":"not_bonded_tokens_pool","base_account":{"address":"$unbonded"}}
 ]},
 "bank":{"balances":[
  {"address":"$primary","coins":[{"denom":"ualpha","amount":"100000000000000000000"}]},
  {"address":"$secondary","coins":[{"denom":"ualpha","amount":"5"},{"denom":"uguild.0-1","amount":"4"}]},
  {"address":"$personal","coins":[{"denom":"ualpha","amount":"7"}]},
  {"address":"$guild","coins":[{"denom":"ualpha","amount":"10"}]},
  {"address":"$collateral","coins":[{"denom":"ualpha","amount":"9"}]},
  {"address":"$provider","coins":[{"denom":"ualpha","amount":"6"}]},
  {"address":"$bonded","coins":[{"denom":"ualpha","amount":"10"}]},
  {"address":"$unbonded","coins":[{"denom":"ualpha","amount":"2"}]}
 ],"supply":[{"denom":"ualpha","amount":"100000000000000000049"},{"denom":"uguild.0-1","amount":"4"}]},
 "staking":{"params":{"bond_denom":"ualpha"},
  "validators":[{"operator_address":"val","tokens":"10","delegator_shares":"12.000000000000000000","status":"BOND_STATUS_BONDED"}],
  "delegations":[{"delegator_address":"$secondary","validator_address":"val","shares":"4.000000000000000000"},{"delegator_address":"$other","validator_address":"val","shares":"8"}],
  "unbonding_delegations":[{"delegator_address":"$primary","validator_address":"val","entries":[{"balance":"2","initial_balance":"3"}]}],
  "redelegations":[{"delegator_address":"$primary","validator_src_address":"src","validator_dst_address":"val"}]},
 "structs":{
  "playerList":[{"id":"1-1","index":"1","primaryAddress":"$primary","fleetId":"9-1","guildId":"0-1"},
   {"id":"1-2","index":"2","primaryAddress":"$other","substationId":"4-2","guildId":"0-1"}],
  "addressList":[{"address":"$secondary","playerIndex":"1"},{"address":"$primary","playerIndex":"1"},{"address":"$other","playerIndex":"2"}],
  "vaultOwnerList":["1-1","0-1","12-1"],
  "fleetList":[{"id":"9-1","owner":"1-1","status":"away"}],"structList":[{"id":"5-1","owner":"1-1"}],"planetList":[{"id":"2-1"}],
  "gridList":[{"attributeId":"0-1-1","value":"4"},{"attributeId":"0-1-2","value":"9"},{"attributeId":"0-2-1","value":"900"},{"attributeId":"5-6-1","value":"50"}],
  "permissionList":[{"permissionId":"8-$secondary@0","value":"7"},{"permissionId":"1-2@1-1","value":"4"},{"permissionId":"1-1@1-2","value":"2"}],
  "guildRankPermissionList":[{"objectId":"4-1","guildId":"0-1","rank":"1","permissions":"8"}],
  "guildList":[{"id":"0-1","owner":"1-1","entrySubstationId":"4-1","primaryReactorId":"3-1"}],
  "fleetDepotList":[{"id":"12-1","listings":[{"stock":"5"}]}],
  "substationList":[{"id":"4-1","owner":"1-1"},{"id":"4-2","owner":"1-2"}],
  "reactorList":[{"id":"3-1","validator":"val","owner":"1-1"}],
  "infusionList":[{"playerId":"1-1","address":"$primary","destinationId":"5-1","fuel":"400"},
   {"ownerId":"0-1","address":"$guild","destinationId":"5-1","fuel":"100"},
   {"playerId":"1-1","address":"$secondary","destinationId":"3-1","fuel":"3"}],
  "allocationList":[{"id":"6-1","sourceObjectId":"4-1","destinationId":"4-2","type":"static","controller":"1-1"},
  {"id":"6-2","sourceObjectId":"4-2","destinationId":"4-1","type":"providerAgreement","controller":"1-2"}],
  "providerList":[{"id":"10-1","owner":"1-1","substationId":"4-2"}],
  "agreementList":[{"id":"11-2","allocationId":"6-2","providerId":"10-1","owner":"1-2"}]
 }}}`)
}

func source(t *testing.T) *export {
	t.Helper()
	d := new(export)
	require.NoError(t, json.Unmarshal([]byte(fixture(t)), d))
	return d
}

func TestInventory(t *testing.T) {
	d := source(t)
	r, err := analyze(d, nil)
	require.NoError(t, err)
	require.Equal(t, r.Supply, r.BankTotals)
	require.Equal(t, amounts{"ualpha": "100000000000000000012", "uguild.0-1": "4"}, r.Players["1-1"].Bank)
	require.Equal(t, "10", r.Custody["guild_vault"]["ualpha"])
	require.Equal(t, "9", r.Custody["guild_collateral"]["ualpha"])
	require.Equal(t, "6", r.Custody["provider_collateral"]["ualpha"])
	require.Equal(t, "10", r.ValidatorTokens)
	require.Equal(t, "2", r.Unbonding)
	require.Equal(t, []string{"10-1 provider payout blocked: settle active agreements"}, r.Findings)
	require.Equal(t, "500", r.GeneratorFuel)
	require.Equal(t, uint64(5), r.DepotUnits)
	require.Equal(t, "13", r.Plan.Ore)
	require.Equal(t, 1, r.Plan.ResetFleets)
	require.Equal(t, 1, r.Plan.CreateFleets)
	require.Equal(t, 2, r.Plan.Ships)
	require.Equal(t, uint64(6), r.Plan.Health)
	require.Equal(t, uint64(50000), r.Plan.Draw)
	require.Equal(t, "9-2", r.Players["1-2"].LaunchFleet)
	require.Equal(t, "50", r.AllocationPowerMW["6-1"])
	require.Nil(t, r.Exclusions)
}

func TestPreview(t *testing.T) {
	d := source(t)
	r, err := analyze(d, []string{"1-1"})
	require.NoError(t, err)
	x := r.Exclusions
	require.Len(t, x.Addresses, 3)
	require.Equal(t, r.Players["1-1"].Bank, x.Bank)
	require.Equal(t, "3", x.Stake)
	require.Equal(t, "2", x.Unbonding)
	require.Equal(t, "4", x.Ore)
	require.Equal(t, "9", r.Plan.Ore)
	require.Equal(t, 1, r.Plan.Ships)
	require.Equal(t, 1, r.Plan.CreateFleets)
	require.Equal(t, 0, r.Plan.ResetFleets)
	require.Len(t, x.Permissions, 3)
	require.Len(t, x.RankGrants, 1)
	require.Len(t, x.Infusions, 3)
	require.ElementsMatch(t, []string{"0-1", "9-1", "3-1", "4-1", "4-2", "5-1", "6-1", "6-2", "10-1", "11-2", "12-1"}, keys(x.Objects))
	require.Equal(t, []string{"1-2"}, keys(x.OtherPlayers))
	require.Contains(t, x.OtherPlayers["1-2"], "4-2 connected player")
	require.Contains(t, x.OtherPlayers["1-2"], "11-2 consumer")
	require.Equal(t, []string{"src -> val"}, r.Accounts[r.Players["1-1"].PrimaryAddress].Redelegations)
	require.Equal(t, r.Supply, r.BankTotals)
	r, err = analyze(d, []string{"1-2", "1-1"})
	require.NoError(t, err)
	require.Empty(t, r.Exclusions.OtherPlayers)
	require.Equal(t, "9", r.Exclusions.Stake) // floor per position, never mint the remainder
	require.Equal(t, "0", r.Plan.Ore)
	require.Zero(t, r.Plan.Ships)
}

func TestHistoricalFindings(t *testing.T) {
	d := source(t)
	d.State.Structs.VaultOwnerList = nil
	d.State.Structs.FleetDepotList = nil
	d.State.Structs.AgreementList = []agreement{}
	d.State.Bank.Balances[2].Address = ""
	d.State.Bank.Supply[1].Amount = "5"
	d.State.Staking.Validators[0].Tokens = "9"
	d.State.Staking.Delegations[0].Shares = "3"
	d.State.Auth.Accounts = append(d.State.Auth.Accounts, d.State.Auth.Accounts[0])
	d.State.Auth.Accounts[0].Type = "/cosmos.vesting.v1beta1.DelayedVestingAccount"
	r, err := analyze(d, nil)
	require.NoError(t, err)
	require.Equal(t, "7", r.Custody["invalid"]["ualpha"])
	require.Equal(t, "10", r.Custody["unattributed"]["ualpha"])
	for _, s := range []string{"invalid account address", "supply mismatch", "shares do not reconcile", "bonded_tokens_pool holds", "without matching agreement", "vesting", "verify infusion ownership"} {
		require.Contains(t, strings.Join(r.Findings, "\n"), s)
	}
}

func TestLinksAndSettlement(t *testing.T) {
	d := source(t)
	g := &d.State.Structs
	g.PermissionList[1].PermissionID = "0-1@2-243"
	g.GuildList[0].EntrySubstationID = "4-99"
	g.GuildList[0].PrimaryReactorID = "3-99"
	g.SubstationList[0].Deleting = true
	g.AllocationList[0].Controller = "1-99"
	g.ProviderRecoveries = append(g.ProviderRecoveries, struct{ ProviderID, OwnerID string }{"10-2", "1-2"})
	r, err := analyze(d, []string{"1-2"})
	require.NoError(t, err)
	for _, s := range []string{"0-1@2-243", "4-99", "3-99", "deletion pending", "unknown controller"} {
		require.Contains(t, strings.Join(r.Findings, "\n"), s)
	}
	require.Contains(t, r.Exclusions.Objects, "10-2")
	require.Contains(t, r.Exclusions.OtherPlayers["1-1"], "10-1 provider owner")
	require.Empty(t, r.Exclusions.Bank)
}
