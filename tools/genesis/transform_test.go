package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	cmted "github.com/cometbft/cometbft/crypto/ed25519"
	cmt "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	auth "github.com/cosmos/cosmos-sdk/x/auth/types"
	bank "github.com/cosmos/cosmos-sdk/x/bank/types"
	genutil "github.com/cosmos/cosmos-sdk/x/genutil/types"
	staking "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/types"
)

func encode(t *testing.T, x any) []byte {
	t.Helper()
	b, err := json.Marshal(x)
	require.NoError(t, err)
	return b
}

// One staker, one unpowered player. Deliberately stale load/capacity, old
// ship, fleet, planet and generator must have no effect on the new ships.
func appFixture(t *testing.T) ([]byte, plan) {
	t.Helper()
	b, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, options(t.TempDir()), baseapp.SetChainID("testnet"))
	require.NoError(t, err)
	defer b.Close()
	pub := cmted.GenPrivKeyFromSecret([]byte("test-only")).PubKey()
	val := cmt.NewValidator(pub, 1)
	primary := sdk.AccAddress(bytes.Repeat([]byte{7}, 20))
	other := sdk.AccAddress(bytes.Repeat([]byte{8}, 20))
	unassociated := sdk.AccAddress(bytes.Repeat([]byte{9}, 20))
	backing := auth.NewModuleAddress(types.GuildBankCollateralPool + "0-1")
	pool := auth.NewEmptyModuleAccount(staking.BondedPoolName, auth.Burner, auth.Staking)
	require.NoError(t, pool.SetAccountNumber(2))
	state, err := sim.GenesisStateWithValSet(b.AppCodec(), b.DefaultGenesis(), cmt.NewValidatorSet([]*cmt.Validator{val}),
		[]auth.GenesisAccount{auth.NewBaseAccount(primary, nil, 0, 0), auth.NewBaseAccount(other, nil, 1, 0), pool, auth.NewBaseAccount(unassociated, nil, 3, 0)},
		bank.Balance{Address: unassociated.String(), Coins: sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 42))},
		bank.Balance{Address: other.String(), Coins: sdk.NewCoins(sdk.NewInt64Coin("uguild.0-1", 123))},
		bank.Balance{Address: backing.String(), Coins: sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 20))},
		bank.Balance{Address: primary.String(), Coins: sdk.NewCoins(sdk.NewInt64Coin(sdk.DefaultBondDenom, 100))})
	require.NoError(t, err)
	// Exported staking skips creation hooks. Fresh-validator hooks create
	// players of their own before the Structs module loads.
	var st staking.GenesisState
	b.AppCodec().MustUnmarshalJSON(state["staking"], &st)
	st.Exported = true
	st.LastValidatorPowers = []staking.LastValidatorPower{{Address: sdk.ValAddress(val.Address).String(), Power: 1}}
	st.LastTotalPower = math.OneInt()
	state["staking"] = b.AppCodec().MustMarshalJSON(&st)
	g := types.DefaultGenesis()
	g.GuildList = []types.Guild{{Id: "0-1", Index: 1, Owner: "1-1", EntryRank: 1, BankConvertInFee: math.LegacyZeroDec(), BankConvertOutFee: math.LegacyZeroDec()}}
	g.PlayerList = []types.Player{{Id: "1-2", Index: 2, PrimaryAddress: other.String()}, {Id: "1-1", Index: 1, PrimaryAddress: primary.String(), PlanetId: "2-1", FleetId: "9-1"}}
	g.PlayerCount = 4
	g.AddressList = []*types.AddressRecord{{Address: primary.String(), PlayerIndex: 1}, {Address: other.String(), PlayerIndex: 2}}
	g.AddressNonceList = []*types.AddressNonceRecord{{Address: other.String(), Nonce: 8}}
	g.PermissionList = []*types.PermissionRecord{{PermissionId: "1-1@1-2", Value: 4}, {PermissionId: "5-1@1-1", Value: 1}}
	g.FleetList = []types.Fleet{{Id: "9-1", Owner: "1-1", CommandStruct: "5-1", LocationId: "2-1"}}
	g.PlanetList = []types.Planet{{Id: "2-1", Owner: "1-1"}}
	g.StructList = []types.Struct{{Id: "5-1", Index: 1, Owner: "1-1", Type: 1}}
	g.StructCount = 70
	g.ReactorList = []types.Reactor{{Id: "3-1", RawAddress: val.Address, Validator: sdk.ValAddress(val.Address).String(), DefaultCommission: math.LegacyZeroDec()}}
	g.InfusionList = []types.Infusion{{DestinationType: types.ObjectType_struct, DestinationId: "5-1", Address: other.String(), Fuel: 500, PlayerId: "1-2", Commission: math.LegacyZeroDec()}}
	g.GridList = []*types.GridRecord{{AttributeId: "0-1-1", Value: 19}, {AttributeId: "0-2-1", Value: 5}, {AttributeId: "2-1-2", Value: 9000000}, {AttributeId: "4-1-1", Value: 999999999}}
	state["structs"] = b.AppCodec().MustMarshalJSON(g)
	raw := bytes.ReplaceAll(encode(t, state), []byte(`"stake"`), []byte(`"ualpha"`))
	doc := genutil.AppGenesis{ChainID: "testnet", GenesisTime: time.Unix(10000, 0).UTC(), InitialHeight: 15, AppState: raw,
		Consensus: &genutil.ConsensusGenesis{Params: cmt.DefaultConsensusParams(), Validators: []cmt.GenesisValidator{{Address: val.Address, PubKey: pub, Power: 1}}}}
	data := encode(t, doc)
	return data, plan{Source: digestOf(data), Chain: "candidate-1", Time: "2027-01-01T00:00:00Z", Limit: "50", Distributions: []distribution{{"owed", "mint", "50", []recipient{{"1-1", "1"}}}}}
}

func TestRealAppBuild(t *testing.T) {
	raw, p := appFixture(t)
	dir := t.TempDir()
	source, planPath := filepath.Join(dir, "export.json"), filepath.Join(dir, "plan.json")
	require.NoError(t, os.WriteFile(source, raw, 0600))
	build := func(name string) ([]byte, audit) {
		target := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(planPath, encode(t, p), 0600))
		args := []string{"build", "--plan", planPath, "--out", target, source}
		require.NoError(t, run(args, io.Discard))
		require.ErrorContains(t, run(args, io.Discard), "unused output")
		data, err := os.ReadFile(filepath.Join(target, "genesis.json"))
		require.NoError(t, err)
		report, err := os.ReadFile(filepath.Join(target, "audit.json"))
		require.NoError(t, err)
		var a audit
		require.NoError(t, json.Unmarshal(report, &a))
		require.Equal(t, digestOf(data), a.GenesisSHA256)
		return data, a
	}
	first, a := build("a")
	second, b := build("b")
	require.Equal(t, first, second)
	require.Equal(t, a, b)
	require.Equal(t, 1, a.ShipsOnline, "%+v", a.Ships)
	require.Equal(t, 1, a.ShipsOffline)
	require.Equal(t, "50", a.Economy.Minted)
	require.Empty(t, a.Findings)
	require.Empty(t, a.Economy.Unsettled)
	require.Equal(t, []string{"5-1@1-1"}, a.RemovedGrants)
	var result export
	require.NoError(t, json.Unmarshal(first, &result))
	r, err := analyze(&result, nil)
	require.NoError(t, err)
	require.Equal(t, "19", r.Plan.Ore)
	require.Equal(t, "0", r.GeneratorFuel)
	require.Equal(t, 0, r.Planets)
	require.Len(t, r.Players, 2)
	require.Equal(t, 1, r.UnassociatedAddresses)
	require.Equal(t, "42", r.Custody["unattributed"]["ualpha"])
	wallet := r.Accounts[sdk.AccAddress(bytes.Repeat([]byte{9}, 20)).String()]
	require.Empty(t, wallet.Owner)
	require.Equal(t, "42", wallet.Bank["ualpha"])
	require.Equal(t, "150", r.Players["1-1"].Bank["ualpha"])
	require.Equal(t, "123", r.Players["1-2"].Bank["uguild.0-1"])
	require.Equal(t, "20", r.Custody["guild_collateral"]["ualpha"])
	require.Equal(t, "1000000", r.ValidatorTokens)
	require.Equal(t, []string{"1-1@1-2"}, keys(r.Permissions))
	var doc struct {
		State modules `json:"app_state"`
	}
	require.NoError(t, json.Unmarshal(first, &doc))
	var pre struct {
		State modules `json:"app_state"`
	}
	require.NoError(t, json.Unmarshal(raw, &pre))
	for name, module := range pre.State {
		if name != "auth" && name != "bank" && name != "structs" {
			require.JSONEq(t, string(module), string(doc.State[name]))
		}
	}
	var g struct {
		StructCount      string
		FleetList        []struct{ ID, CommandStruct, LocationID string }
		AddressNonceList []struct{ Nonce string }
	}
	require.NoError(t, json.Unmarshal(doc.State["structs"], &g))
	require.Equal(t, "72", g.StructCount)
	require.Equal(t, "5-70", g.FleetList[0].CommandStruct)
	require.Empty(t, g.FleetList[0].LocationID)
	require.Equal(t, "8", g.AddressNonceList[0].Nonce)
	p.Exclude = []string{"1-2"}
	excluded, x := build("excluded")
	var after export
	require.NoError(t, json.Unmarshal(excluded, &after))
	review, err := analyze(&after, nil)
	require.NoError(t, err)
	require.NotContains(t, review.Players, "1-2")
	require.Equal(t, "123", review.Accounts[r.Players["1-2"].PrimaryAddress].Bank["uguild.0-1"])
	require.Equal(t, a.Economy.GuildReserves, x.Economy.GuildReserves)
	require.Equal(t, "123", x.Economy.GuildReserves["0-1"].Supply)
	require.Equal(t, "20", x.Economy.GuildReserves["0-1"].CollateralUalpha)
	require.Equal(t, 1, x.Plan.Ships)
	require.ElementsMatch(t, []string{"1-1@1-2", "5-1@1-1"}, x.RemovedGrants)
	old, err := os.ReadFile(source)
	require.NoError(t, err)
	require.Equal(t, raw, old)
}

func TestRejectUnsafeCandidates(t *testing.T) {
	raw, base := appFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*plan)
		want   string
	}{
		{"missing clock", func(p *plan) { p.Time = "" }, "genesis_time"},
		{"same chain", func(p *plan) { p.Chain = "testnet" }, "chain_id"},
		{"unknown allocation", func(p *plan) { p.Drop = []string{"6-3"} }, "drop_allocations"},
		{"stake", func(p *plan) {
			p.Distributions = nil
			p.Exclude = []string{"1-1"}
			p.Settlements = []settlement{{"excluded", sdk.AccAddress(bytes.Repeat([]byte{7}, 20)).String(), "1-2", "ualpha", "100"}}
		}, "staking positions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d export
			require.NoError(t, json.Unmarshal(raw, &d))
			p := base
			tc.change(&p)
			r, err := analyze(&d, p.Exclude)
			require.NoError(t, err)
			e, err := model(r, p)
			require.NoError(t, err)
			out, err := buildCandidate(raw, p, r, &audit{Economy: e, Plan: r.Plan})
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, out)
		})
	}
}

func TestBuildRefusesUnreviewedState(t *testing.T) {
	raw, p := appFixture(t)
	for _, tc := range []struct {
		name  string
		alter func(map[string]any, map[string]any)
		want  string
	}{
		{"fresh-staking", func(_ map[string]any, s map[string]any) { s["staking"].(map[string]any)["exported"] = false }, "exported staking"},
		{"wrong-powers", func(d, _ map[string]any) {
			d["consensus"].(map[string]any)["validators"].([]any)[0].(map[string]any)["power"] = "2"
		}, "consensus and staking disagree"},
		{"ibc", func(_ map[string]any, s map[string]any) {
			s["ibc"].(map[string]any)["client_genesis"] = map[string]any{"clients": []any{"peer"}}
		}, "existing IBC"},
		{"vesting", func(_ map[string]any, s map[string]any) {
			s["auth"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["@type"] = "/cosmos.vesting.v1beta1.PeriodicVestingAccount"
		}, "unsupported auth"},
		{"staking-shares", func(_ map[string]any, s map[string]any) {
			s["staking"].(map[string]any)["delegations"].([]any)[0].(map[string]any)["shares"] = "0.5"
		}, "staking reconciliation"},
		{"transactions", func(_ map[string]any, s map[string]any) { s["genutil"] = map[string]any{"gen_txs": []any{"gentx"}} }, "genesis transactions"},
		{"agreements", func(_ map[string]any, s map[string]any) {
			s["structs"].(map[string]any)["agreementList"] = []any{map[string]any{"id": "11-1", "owner": "1-1"}}
		}, "settle active agreements"},
		{"overloaded", func(_ map[string]any, s map[string]any) {
			g := s["structs"].(map[string]any)
			g["allocationList"] = []any{map[string]any{"id": "6-1", "index": "1", "type": "dynamic", "sourceObjectId": "1-2", "controller": "1-2"}}
			g["gridList"] = append(g["gridList"].([]any), map[string]any{"attributeId": "5-6-1", "value": "500000"})
		}, "overloaded source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d map[string]any
			require.NoError(t, json.Unmarshal(raw, &d))
			tc.alter(d, d["app_state"].(map[string]any))
			data := encode(t, d)
			var src export
			require.NoError(t, json.Unmarshal(data, &src))
			r, err := analyze(&src, nil)
			require.NoError(t, err)
			e, err := model(r, p)
			require.NoError(t, err)
			out, err := buildCandidate(data, p, r, &audit{Economy: e, Plan: r.Plan})
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, out)
		})
	}
}

func TestSelectiveReset(t *testing.T) {
	d := source(t)
	r, err := analyze(d, nil)
	require.NoError(t, err)
	src := types.DefaultGenesis()
	src.PlayerList = []types.Player{{Id: "1-1", Index: 1}, {Id: "1-2", Index: 2}}
	src.GuildList = []types.Guild{{Id: "0-1", Index: 1, Owner: "1-1", EntryRank: 1}}
	src.SubstationList = []types.Substation{{Id: "4-1", Owner: "1-1"}}
	src.FleetDepotList = []types.FleetDepot{types.NewFleetDepot("0-1")}
	src.FleetDepotList[0].Listings[0].Stock = 50
	src.FleetDepotList[0].SubstationId = "4-1"
	src.AllocationList = []types.Allocation{
		{Id: "6-1", Index: 1, Type: types.AllocationType_static, Controller: "1-1", SourceObjectId: "1-1", DestinationId: "4-1"},
		{Id: "6-2", Index: 2, Type: types.AllocationType_providerAgreement, Controller: "1-2", SourceObjectId: "4-1"}}
	src.ProviderList = []types.Provider{{Id: "10-1", Owner: "1-1"}}
	src.GridList = []*types.GridRecord{{AttributeId: "5-6-1", Value: 11}, {AttributeId: "5-6-2", Value: 12}, {AttributeId: "15-4-1", Value: 999}, {AttributeId: "3-4-1", Value: 88}}
	src.ProductionVersion = 1
	src.ProductionOwners = []*types.ProductionOwner{{PlayerId: "1-1"}}
	src.PermissionList = []*types.PermissionRecord{{PermissionId: "10-1@1-2"}, {PermissionId: "0-1@1-1"}, {PermissionId: "6-2@1-2"}}
	_, err = resetGame(src, r, plan{}, &audit{})
	require.ErrorContains(t, err, "resolve allocation 6-2")
	a := new(audit)
	g, err := resetGame(src, r, plan{Drop: []string{"6-2"}}, a)
	require.NoError(t, err)
	require.Len(t, g.AllocationList, 1)
	require.Len(t, g.GridList, 2)
	require.Len(t, g.PermissionList, 1)
	require.Equal(t, "0-1@1-1", g.PermissionList[0].PermissionId)
	require.Equal(t, []string{"6-2"}, a.RemovedAllocations)
	require.ElementsMatch(t, []string{"10-1@1-2", "6-2@1-2"}, a.RemovedGrants)
	require.Empty(t, g.ProviderList)
	require.Empty(t, g.ProductionOwners)
	require.Zero(t, g.ProductionVersion)
	require.Empty(t, g.FleetDepotList[0].SubstationId)
	require.Zero(t, g.FleetDepotList[0].Listings[0].Stock)
	require.Equal(t, uint64(50), src.FleetDepotList[0].Listings[0].Stock)
}
