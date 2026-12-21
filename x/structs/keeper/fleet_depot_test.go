package keeper_test

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

const tankProof = "00000001838c8025d2418c320b638e1acf500cc76034b6052277bf02d635823b"

type depotFixture struct {
	k     keeper.Keeper
	m     types.MsgServer
	ctx   sdk.Context
	actor string
}

func newDepotFixture(t *testing.T) depotFixture {
	t.Helper()
	k, m, goCtx := setupMsgServer(t)
	header := make([]byte, 32)
	for i := range header {
		header[i] = byte(i)
	}
	ctx := sdk.UnwrapSDKContext(goCtx).WithBlockHeight(100).WithHeaderHash(header).WithChainID("depot-test-1").WithExecMode(sdk.ExecModeFinalize)
	actor := sdk.AccAddress([]byte("depot-owner-address1")).String()
	p := types.Player{Id: "1-42", Index: 42, Creator: actor, PrimaryAddress: actor, PlanetId: "2-42", FleetId: "9-42", GuildId: "0-1", GuildRank: 1}
	k.SetPlayer(ctx, p)
	require.NoError(t, k.SetPlayerIndexForAddress(ctx, actor, 42))
	k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(actor), types.PermAll)
	for _, st := range types.CreateStructTypeGenesis() {
		k.SetStructType(ctx, st)
	}
	k.SetPlanet(ctx, types.Planet{Id: p.PlanetId, Owner: p.Id, Status: types.PlanetStatus_active})
	f := types.CreateEmptyFleet()
	f.Id = p.FleetId
	f.Owner = p.Id
	f.LocationId = p.PlanetId
	f.LocationType = types.ObjectType_planet
	f.Status = types.FleetStatus_onStation
	f.CommandStruct = "5-122"
	f.Land = []string{"5-123", "", "", ""}
	k.SetFleet(ctx, f)
	for i, kind := range []uint64{1, 9} {
		index := uint64(122 + i)
		id := fmt.Sprintf("5-%d", index)
		k.SetStruct(ctx, types.Struct{Id: id, Index: index, Owner: p.Id, Creator: actor, Type: kind, LocationId: f.Id, LocationType: types.ObjectType_fleet, OperatingAmbit: types.Ambit_land})
		k.SetStructAttribute(ctx, "1-"+id, 7)
		k.SetStructAttribute(ctx, "0-"+id, 3)
		k.SetStructAttribute(ctx, keeper.GetStructAttributeIDByObjectIdAndSubIndex(types.StructAttributeType_typeCount, p.Id, kind), 1)
	}
	k.SetStructCount(ctx, 124)
	k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, p.Id), 2000000)
	k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_structsLoad, p.Id), 125000+types.PlayerPassiveDraw)
	for i := 1; i <= 2; i++ {
		g := types.CreateEmptyGuild()
		g.Index = uint64(i)
		g.Id = fmt.Sprintf("0-%d", i)
		g.Owner = p.Id
		k.SetGuild(ctx, g)
		st := fmt.Sprintf("4-%d", i)
		k.SetSubstation(ctx, types.Substation{Id: st, Owner: p.Id})
		k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, st), 1000000)
	}
	k.MigrateFleetDepots(ctx)
	for i := 1; i <= 2; i++ {
		d := fmt.Sprintf("12-%d", i)
		_, err := m.SubstationFleetDepotConnect(ctx, &types.MsgSubstationFleetDepotConnect{Creator: actor, DepotId: d, SubstationId: fmt.Sprintf("4-%d", i)})
		require.NoError(t, err)
		_, err = m.FleetDepotUpdateListing(ctx, &types.MsgFleetDepotUpdateListing{Creator: actor, DepotId: d, TypeId: 9, Bid: 90, Ask: 110, Maximum: 5})
		require.NoError(t, err)
	}
	for _, id := range []string{"12-1", "12-2", "1-42"} {
		address, _ := types.VaultAddress(id)
		coins := sdk.NewCoins(sdk.NewInt64Coin("uguild.0-1", 500))
		require.NoError(t, k.BankKeeper().MintCoins(ctx, types.ModuleName, coins))
		require.NoError(t, k.BankKeeper().SendCoinsFromModuleToAccount(ctx, types.ModuleName, address, coins))
	}
	_, err := k.EndBlocker(ctx)
	require.NoError(t, err)
	return depotFixture{k, m, ctx.WithBlockHeight(101).WithEventManager(sdk.NewEventManager()), actor}
}

func (f depotFixture) sale() *types.MsgFleetDepotSell {
	return &types.MsgFleetDepotSell{Creator: f.actor, StructId: "5-123", DepotId: "12-1", Denom: "uguild.0-1", MinimumTotal: 90, ReferenceHeight: 100, Nonce: "155425483", Proof: tankProof}
}

func (f depotFixture) buy() *types.MsgFleetDepotBuy {
	return &types.MsgFleetDepotBuy{Creator: f.actor, DepotId: "12-1", Denom: "uguild.0-1", MaximumTotal: 110, DeliveryMode: "fleet", TypeId: 9, Quantity: 1, OperatingAmbit: types.Ambit_land}
}

func (f depotFixture) view(t *testing.T, id string) *types.FleetDepotView {
	t.Helper()
	v, err := f.k.FleetDepot(f.ctx, &types.QueryFleetDepotRequest{DepotId: id})
	require.NoError(t, err)
	return v.View
}

func (f depotFixture) balance(id string) int64 {
	address, _ := types.VaultAddress(id)
	return f.k.BankKeeper().GetBalance(f.ctx, address, "uguild.0-1").Amount.Int64()
}

func TestFleetDepotSaleDeliveryHistory(t *testing.T) {
	for _, start := range []uint64{7, 23, 135, 151} {
		t.Run(fmt.Sprint(start), func(t *testing.T) {
			f := newDepotFixture(t)
			k, ctx := f.k, f.ctx
			k.SetStructAttribute(ctx, "1-5-123", start)
			k.SetStructDefender(ctx, "5-122", 122, "5-123")
			k.SetStructDefender(ctx, "5-123", 123, "5-122")
			k.SetStructDefender(ctx, "5-123", 123, "5-999")
			k.SetStructAttribute(ctx, "5-5-999", 888)
			ctx = ctx.WithEventManager(sdk.NewEventManager())
			result, err := f.m.FleetDepotSell(ctx, f.sale())
			require.NoError(t, err)
			require.Equal(t, uint64(90), result.Total)
			require.Equal(t, int64(410), f.balance("12-1"))
			require.Equal(t, int64(590), f.balance("1-42"))
			_, ok := k.GetStruct(ctx, "5-123")
			require.False(t, ok)
			require.Empty(t, k.GetStructDestructionQueueExport(ctx))
			require.Empty(t, k.GetAllStructDefender(ctx, "5-122"))
			require.Empty(t, k.GetAllStructDefender(ctx, "5-123"))
			require.Equal(t, uint64(888), k.GetStructAttribute(ctx, "5-5-999"))
			require.Zero(t, k.GetStructAttribute(ctx, "5-5-122"))
			require.Zero(t, k.GetStructAttribute(ctx, "1-5-123"))
			require.Equal(t, uint64(300000), f.view(t, "12-1").Draw)
			var masks []uint64
			events := map[string]int{}
			for _, event := range ctx.EventManager().Events() {
				events[event.Type]++
				if event.Type != "structs.structs.EventStructAttribute" {
					continue
				}
				for _, attr := range event.Attributes {
					if attr.Key != "structAttributeRecord" {
						continue
					}
					var r struct {
						ID    string `json:"attributeId"`
						Value uint64 `json:"value,string"`
					}
					require.NoError(t, json.Unmarshal([]byte(attr.Value), &r))
					if r.ID == "1-5-123" {
						masks = append(masks, r.Value)
					}
				}
			}
			require.Equal(t, []uint64{start&128 | 256, 0}, masks)
			for _, name := range []string{"EventStructDestroyed", "EventFleetDepotShipIn"} {
				require.Zero(t, events["structs.structs."+name])
			}
			require.Equal(t, 1, events["structs.structs.EventDelete"], "indexers drop the sold ship")
			require.Equal(t, 1, events["structs.structs.EventFleetDepotShipOut"])
			require.Equal(t, 1, events["structs.structs.EventHashSuccess"])
			_, err = f.m.FleetDepotSell(ctx, f.sale())
			require.Error(t, err)
			buy, err := f.m.FleetDepotBuy(ctx, f.buy())
			require.NoError(t, err)
			require.Equal(t, "5-124", buy.StructId)
			require.Equal(t, int64(520), f.balance("12-1"))
			require.Equal(t, int64(480), f.balance("1-42"))
			require.Zero(t, f.view(t, "12-1").Draw)
			s, err := k.Struct(ctx, &types.QueryGetStructRequest{Id: buy.StructId})
			require.NoError(t, err)
			require.True(t, s.StructAttributes.IsShippedIn)
			require.False(t, s.StructAttributes.IsShippedOut)
			require.Equal(t, uint64(135), s.StructAttributes.Status)
			require.Equal(t, uint64(3), s.StructAttributes.Health)
			require.Equal(t, uint64(1), k.NewCurrentContext(ctx).GetPlayer("1-42").GetBuiltQuantity(9))
			k.StructSweepDestroyed(ctx.WithBlockHeight(106))
			fleet, _ := k.GetFleet(ctx, "9-42")
			require.Equal(t, buy.StructId, fleet.Land[0])
			require.Empty(t, fleet.Space[0])
			cc := k.NewCurrentContext(ctx)
			hull := cc.GetStruct(buy.StructId)
			hull.GoOffline()
			require.Equal(t, types.StructState(131), hull.GetStatus())
			hull.GoOnline()
			hull.DestroyAndCommit()
			cc.CommitAll()
			require.Equal(t, uint64(163), k.GetStructAttribute(ctx, "1-5-124"))
		})
	}
}

func TestFleetDepotProofAndMarketRejections(t *testing.T) {
	f := newDepotFixture(t)
	ctx := f.ctx
	w, err := f.k.FleetDepotSellWork(ctx, &types.QueryFleetDepotSellWorkRequest{StructId: "5-123", ReferenceHeight: 100})
	require.NoError(t, err)
	require.Equal(t, "5421adf1af355b55cd13e8ebb675cf4ba450383f6cd3d616788055036b77ca37", w.Challenge)
	for _, change := range []func(*types.MsgFleetDepotSell){
		func(m *types.MsgFleetDepotSell) { m.MinimumTotal = 91 }, func(m *types.MsgFleetDepotSell) { m.MinimumTotal = 0 },
		func(m *types.MsgFleetDepotSell) { m.Denom = "ualpha" }, func(m *types.MsgFleetDepotSell) { m.ReferenceHeight = 101 },
		func(m *types.MsgFleetDepotSell) { m.Nonce = "0155425483" }, func(m *types.MsgFleetDepotSell) { m.Proof = "bad" },
		func(m *types.MsgFleetDepotSell) { m.StructId = "5-122" }, func(m *types.MsgFleetDepotSell) { m.DepotId = "12-01" },
	} {
		m := f.sale()
		change(m)
		_, err = f.m.FleetDepotSell(ctx, m)
		require.Error(t, err)
	}
	for _, c := range []sdk.Context{ctx.WithBlockHeight(100), ctx.WithBlockHeight(3701), ctx.WithChainID("wrong")} {
		_, err = f.m.FleetDepotSell(c, f.sale())
		require.Error(t, err)
	}
	require.Empty(t, ctx.EventManager().Events())
	require.Equal(t, int64(500), f.balance("12-1"))
	_, err = f.m.FleetDepotSell(ctx.WithBlockHeight(3700), f.sale())
	require.NoError(t, err)
	for _, change := range []func(*types.MsgFleetDepotBuy){
		func(m *types.MsgFleetDepotBuy) { m.MaximumTotal = 109 }, func(m *types.MsgFleetDepotBuy) { m.OperatingAmbit = types.Ambit_space },
		func(m *types.MsgFleetDepotBuy) { m.Slot = math.MaxUint64 }, func(m *types.MsgFleetDepotBuy) { m.RecipientDepotId = "12-2" },
		func(m *types.MsgFleetDepotBuy) { m.Quantity = 0 }, func(m *types.MsgFleetDepotBuy) { m.Quantity = math.MaxUint64 },
		func(m *types.MsgFleetDepotBuy) {
			m.DeliveryMode = "depot"
			m.OperatingAmbit = types.Ambit_none
			m.RecipientDepotId = "12-1"
		},
	} {
		m := f.buy()
		change(m)
		_, err = f.m.FleetDepotBuy(ctx, m)
		require.Error(t, err)
	}
	require.Equal(t, uint64(300000), f.view(t, "12-1").Draw)
}

func TestFleetDepotImportSabotageAndStation(t *testing.T) {
	f := newDepotFixture(t)
	ctx := f.ctx
	_, err := f.m.FleetDepotSell(ctx, f.sale())
	require.NoError(t, err)
	m := f.buy()
	m.DeliveryMode = "depot"
	m.RecipientDepotId = "12-2"
	m.OperatingAmbit = types.Ambit_none
	_, err = f.m.FleetDepotBuy(ctx, m)
	require.NoError(t, err)
	require.Zero(t, f.view(t, "12-1").Draw)
	require.Equal(t, uint64(300000), f.view(t, "12-2").Draw)
	require.Equal(t, int64(390), f.balance("12-2"))
	require.Equal(t, int64(520), f.balance("12-1"))
	_, err = f.m.SubstationFleetDepotConnect(ctx, &types.MsgSubstationFleetDepotConnect{Creator: f.actor, DepotId: "12-2", SubstationId: "4-1"})
	require.NoError(t, err)
	require.Equal(t, uint64(450000), f.view(t, "12-1").Supply)
	page, err := f.k.FleetDepotsBySubstation(ctx, &types.QueryFleetDepotsBySubstationRequest{SubstationId: "4-1", Pagination: &query.PageRequest{Limit: 1}})
	require.NoError(t, err)
	require.Len(t, page.Depots, 1)
	require.NotEmpty(t, page.Pagination.NextKey)
	next, err := f.k.FleetDepotsBySubstation(ctx, &types.QueryFleetDepotsBySubstationRequest{SubstationId: "4-1", Pagination: &query.PageRequest{Key: page.Pagination.NextKey}})
	require.NoError(t, err)
	require.Len(t, next.Depots, 1)
	require.NotEqual(t, page.Depots[0].Depot.Id, next.Depots[0].Depot.Id)
	attack := &types.MsgFleetDepotSabotage{Creator: f.actor, DepotId: "12-2", TypeId: 9}
	_, err = f.m.FleetDepotSabotage(ctx, attack)
	require.Error(t, err)
	_, err = f.m.SubstationFleetDepotDisconnect(ctx, &types.MsgSubstationFleetDepotDisconnect{Creator: f.actor, DepotId: "12-2", SubstationId: "4-2"})
	require.Error(t, err)
	_, err = f.m.SubstationFleetDepotDisconnect(ctx, &types.MsgSubstationFleetDepotDisconnect{Creator: f.actor, DepotId: "12-2", SubstationId: "4-1"})
	require.NoError(t, err)
	strike, err := f.m.FleetDepotSabotage(ctx, attack)
	require.NoError(t, err)
	require.Equal(t, uint64(1), strike.Quantity)
	require.Zero(t, f.view(t, "12-2").Draw)
	_, err = f.m.FleetDepotSabotage(ctx, attack)
	require.Error(t, err)
	require.Equal(t, int64(390), f.balance("12-2"))
	require.Equal(t, uint64(900000), f.view(t, "12-1").Supply)
}

func TestFleetDepotAuthorityTracksMembershipAndOwner(t *testing.T) {
	f := newDepotFixture(t)
	k, ctx, m := f.k, f.ctx, f.m
	const trade = uint64(types.PermTokenTransfer)
	user := func(index uint64, rank uint64) types.Player {
		address := sdk.AccAddress([]byte(fmt.Sprintf("depot-secondary-%04d", index))).String()
		p := types.Player{Id: fmt.Sprintf("1-%d", index), Index: index, Creator: address, PrimaryAddress: address, GuildId: "0-1", GuildRank: rank}
		k.SetPlayer(ctx, p)
		require.NoError(t, k.SetPlayerIndexForAddress(ctx, address, index))
		k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(address), types.PermAll)
		return p
	}
	first, second := user(51, 5), user(52, 4)
	price := uint64(95)
	listing := func(p types.Player, id string) error {
		price++
		_, err := m.FleetDepotUpdateListing(ctx, &types.MsgFleetDepotUpdateListing{Creator: p.Creator, DepotId: id, TypeId: 9, Bid: price, Ask: 110, Maximum: 5})
		return err
	}
	rule := &types.MsgPermissionGuildRankSet{Creator: f.actor, ObjectId: "12-1", GuildId: "0-2", Rank: 5, Permission: trade}
	_, err := m.PermissionGuildRankSet(ctx, rule)
	require.Error(t, err)
	require.Error(t, listing(first, "12-1"))
	rule.GuildId = "0-1"
	_, err = m.PermissionGuildRankSet(ctx, rule)
	require.NoError(t, err)
	require.NoError(t, listing(first, "12-1"))
	require.NoError(t, listing(second, "12-1"))
	require.Error(t, listing(first, "12-2"))
	for _, pair := range [][2]string{{"12-1", "0-1"}, {"0-1", "12-1"}, {"12-1", "1-51"}} {
		_, err = m.VaultSend(ctx, &types.MsgVaultSend{Creator: first.Creator, OwnerId: pair[0], RecipientOwnerId: pair[1], Amount: sdk.NewCoins(sdk.NewInt64Coin("uguild.0-1", 1))})
		require.Error(t, err)
	}
	_, err = m.SubstationFleetDepotDisconnect(ctx, &types.MsgSubstationFleetDepotDisconnect{Creator: first.Creator, DepotId: "12-1", SubstationId: "4-1"})
	require.Error(t, err)
	grant := &types.MsgPermissionGrantOnObject{Creator: first.Creator, ObjectId: "12-1", PlayerId: second.Id, Permissions: trade}
	_, err = m.PermissionGrantOnObject(ctx, grant)
	require.Error(t, err)
	for _, rank := range []uint64{6, 5, 0, 8} {
		first.GuildRank = rank
		k.SetPlayer(ctx, first)
		if rank == 5 {
			require.NoError(t, listing(first, "12-1"))
		} else {
			require.Error(t, listing(first, "12-1"))
		}
	}
	second.GuildId = "0-2"
	k.SetPlayer(ctx, second)
	require.Error(t, listing(second, "12-1"))
	grant.Creator = f.actor
	_, err = m.PermissionGrantOnObject(ctx, grant)
	require.NoError(t, err)
	_, err = m.PermissionGuildRankRevoke(ctx, &types.MsgPermissionGuildRankRevoke{Creator: f.actor, ObjectId: "12-1", GuildId: "0-1", Permission: trade})
	require.NoError(t, err)
	require.NoError(t, listing(second, "12-1"))
	k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(second.Creator), types.PermPlay)
	require.Error(t, listing(second, "12-1"))
	g, _ := k.GetGuild(ctx, "0-1")
	first.GuildId = ""
	k.SetPlayer(ctx, first)
	g.Owner = first.Id
	k.SetGuild(ctx, g)
	require.NoError(t, listing(first, "12-1"))
	require.Error(t, listing(types.Player{Creator: f.actor}, "12-1"))
}

func TestFleetDepotRetiresLegacyAuthority(t *testing.T) {
	k, _, ctx := setupMsgServer(t)
	for _, id := range []string{"5-1", "5-99"} {
		k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(id, "1-7"), types.PermPlay)
		k.SetGuildRankPermissionStoreOnly(ctx, id, "0-8", types.PermPlay, 4)
	}
	k.SetStruct(ctx, types.Struct{Id: "5-1", Index: 1, Owner: "1-7"})
	k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes("1-1", "1-7"), types.PermPlay)
	k.MigrateFleetDepots(ctx)
	require.Empty(t, k.GetAllGuildRankPermissionExport(ctx))
	got, err := k.PermissionByPlayer(ctx, &types.QueryAllPermissionByPlayerRequest{PlayerId: "1-7"})
	require.NoError(t, err)
	require.Len(t, got.PermissionRecords, 1)
	require.Equal(t, "1-1@1-7", got.PermissionRecords[0].PermissionId)
	require.Len(t, k.GetAllPermissionExport(ctx), 1)
	f := newDepotFixture(t)
	_, err = f.m.PermissionGrantOnObject(f.ctx, &types.MsgPermissionGrantOnObject{Creator: f.actor, ObjectId: "5-123", PlayerId: "1-42", Permissions: 1})
	require.Error(t, err)
	_, err = f.m.PermissionSetOnObject(f.ctx, &types.MsgPermissionSetOnObject{Creator: f.actor, ObjectId: "5-123", PlayerId: "1-42", Permissions: 1})
	require.Error(t, err)
	_, err = f.m.PermissionRevokeOnObject(f.ctx, &types.MsgPermissionRevokeOnObject{Creator: f.actor, ObjectId: "5-123", PlayerId: "1-42", Permissions: 1})
	require.Error(t, err)
	_, err = f.m.PermissionGuildRankSet(f.ctx, &types.MsgPermissionGuildRankSet{Creator: f.actor, ObjectId: "5-123", GuildId: "0-1", Permission: 1, Rank: 2})
	require.Error(t, err)
	_, err = f.m.PermissionGuildRankRevoke(f.ctx, &types.MsgPermissionGuildRankRevoke{Creator: f.actor, ObjectId: "5-123", GuildId: "0-1", Permission: 1})
	require.Error(t, err)
}

func TestFleetDepotBoundedClosureAndReconnection(t *testing.T) {
	f := newDepotFixture(t)
	k, ctx := f.k, f.ctx
	var guilds []types.Guild
	var depots []types.FleetDepot
	for i := 3; i <= 15; i++ {
		g := types.CreateEmptyGuild()
		g.Index = uint64(i)
		g.Id = fmt.Sprintf("0-%d", i)
		g.Owner = "1-42"
		k.SetGuild(ctx, g)
		guilds = append(guilds, g)
		d := types.NewFleetDepot(g.Id)
		d.SubstationId = "4-1"
		if i == 9 {
			d.Listings[7].Stock = 1
		}
		depots = append(depots, d)
	}
	require.NoError(t, k.InitFleetDepots(ctx, guilds, depots, false))
	cc := k.NewCurrentContext(ctx)
	cc.GetPlayer("1-42").MigrateSubstation("4-1")
	cc.CommitAll()
	require.NoError(t, k.AuditFleetDepots(ctx))
	cc = k.NewCurrentContext(ctx)
	cc.GetSubstation("4-1").Delete("4-2")
	cc.CommitAll()
	require.Equal(t, uint64(7), k.NewCurrentContext(ctx).GetSubstation("4-1").GetConnectionCount())
	p, _ := k.GetPlayer(ctx, "1-42")
	require.Equal(t, "4-2", p.SubstationId)
	require.Zero(t, f.view(t, "12-9").Supply)
	require.True(t, f.view(t, "12-9").Closing)
	require.Equal(t, uint64(300000), f.view(t, "12-9").Shortage)
	_, err := f.m.SubstationFleetDepotConnect(ctx, &types.MsgSubstationFleetDepotConnect{Creator: f.actor, DepotId: "12-8", SubstationId: "4-2"})
	require.NoError(t, err)
	_, err = f.m.FleetDepotSabotage(ctx, &types.MsgFleetDepotSabotage{Creator: f.actor, DepotId: "12-9", TypeId: 9})
	require.NoError(t, err)
	cc = k.NewCurrentContext(ctx)
	cc.GridCascade()
	cc.CommitAll()
	_, found := k.GetSubstation(ctx, "4-1")
	require.False(t, found)
	require.Empty(t, f.view(t, "12-9").Depot.SubstationId)
	require.Zero(t, f.view(t, "12-9").Draw)
	require.Equal(t, "4-2", f.view(t, "12-8").Depot.SubstationId)
	require.Equal(t, uint64(300000), f.view(t, "12-8").Supply)
	require.NoError(t, k.AuditFleetDepots(ctx))
}

func TestFleetDepotExecutionRechecksAndProofHistory(t *testing.T) {
	f := newDepotFixture(t)
	ctx, k := f.ctx, f.k
	for _, bits := range []types.Permission{types.PermHashBuild, types.PermPlay, types.PermTokenTransfer} {
		k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(f.actor), bits)
		require.False(t, k.ThrottleTargetAuthorized(ctx, f.actor, types.ObjectType_struct, "5-123", types.PermPlay|types.PermTokenTransfer))
		_, err := f.m.FleetDepotSell(ctx, f.sale())
		require.Error(t, err)
	}
	k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(f.actor), types.PermPlay|types.PermTokenTransfer)
	require.True(t, k.ThrottleTargetAuthorized(ctx, f.actor, types.ObjectType_struct, "5-123", types.PermPlay|types.PermTokenTransfer))
	planet, _ := k.GetPlanet(ctx, "2-42")
	planet.LocationListStart = "9-10"
	k.SetPlanet(ctx, planet)
	_, err := f.m.FleetDepotSell(ctx, f.sale())
	require.ErrorContains(t, err, "planet_unavailable")
	planet.LocationListStart = ""
	k.SetPlanet(ctx, planet)
	capacity := keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, "1-42")
	k.SetGridAttribute(ctx, capacity, 0)
	_, err = f.m.FleetDepotSell(ctx, f.sale())
	require.ErrorContains(t, err, "not_home_online")
	k.SetGridAttribute(ctx, capacity, 2000000)
	k.SetStructAttribute(ctx, "0-5-123", 1)
	_, err = f.m.FleetDepotSell(ctx, f.sale())
	require.ErrorContains(t, err, "damaged")
	k.SetStructAttribute(ctx, "0-5-123", 3)
	k.SetStructAttribute(ctx, "1-5-122", 3)
	_, err = f.m.FleetDepotSell(ctx, f.sale())
	require.NoError(t, err, "an offline Command Ship does not prevent a sale")
	_, err = f.m.FleetDepotBuy(ctx, f.buy())
	require.ErrorContains(t, err, "command_required")
	k.SetStructAttribute(ctx, "1-5-122", 7)
	fleet, _ := k.GetFleet(ctx, "9-42")
	fleet.Land[0] = "5-666"
	k.SetFleet(ctx, fleet)
	k.SetStructAttribute(ctx, "1-5-666", 35)
	_, err = f.m.FleetDepotBuy(ctx, f.buy())
	require.ErrorContains(t, err, "already has a struct on that slot")
	fleet.Land[0] = ""
	fleet.LocationId = "2-123"
	k.SetFleet(ctx, fleet)
	_, err = f.m.FleetDepotBuy(ctx, f.buy())
	require.ErrorContains(t, err, "not_home_online")
	fleet.LocationId = planet.Id
	k.SetFleet(ctx, fleet)
	bought, err := f.m.FleetDepotBuy(ctx, f.buy())
	require.NoError(t, err)
	r := &types.QueryFleetDepotSellWorkRequest{StructId: bought.StructId, ReferenceHeight: 100}
	_, err = k.FleetDepotSellWork(ctx, r)
	require.ErrorContains(t, err, "missing_reference", "fresh index was not allocated at the earlier height")
	_, err = k.EndBlocker(ctx)
	require.NoError(t, err)
	r.ReferenceHeight = 101
	w, err := k.FleetDepotSellWork(ctx, r)
	require.NoError(t, err)
	require.Equal(t, uint64(3701), w.ExpiresAt)
	later := ctx.WithBlockHeight(3701)
	_, err = k.EndBlocker(later)
	require.NoError(t, err)
	_, err = k.FleetDepotSellWork(ctx, r)
	require.ErrorContains(t, err, "missing_reference", "ring must store exact heights")
	r.ReferenceHeight = 3701
	next, err := k.FleetDepotSellWork(later, r)
	require.NoError(t, err)
	require.NotEqual(t, w.Challenge, next.Challenge)
}

func TestFleetDepotPartialSabotageAndRecovery(t *testing.T) {
	f := newDepotFixture(t)
	k, ctx := f.k, f.ctx
	g := types.CreateEmptyGuild()
	g.Id = "0-3"
	g.Index = 3
	g.Owner = "1-42"
	k.SetGuild(ctx, g)
	d := types.NewFleetDepot(g.Id)
	d.Listings[7].Stock = 1
	d.Listings[0].Stock = 2
	d.SubstationId = "4-1"
	require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{g}, []types.FleetDepot{d}, false))
	// One Tank plus two Battleships draw 1,380,000. Restore to a single mW short.
	setSupply := func(n uint64) {
		cc := k.NewCurrentContext(ctx)
		cc.SetGridAttribute(keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, "4-1"), 4000000)
		cc.GetSubstation("4-1").SetConnectionCapacityMaximum(n)
		require.NoError(t, cc.CommitAll())
	}
	setSupply(910000)
	require.Equal(t, uint64(470000), f.view(t, d.Id).Shortage)
	strike := &types.MsgFleetDepotSabotage{Creator: f.actor, DepotId: d.Id, TypeId: 9}
	result, err := f.m.FleetDepotSabotage(ctx, strike)
	require.NoError(t, err)
	require.Equal(t, uint64(1), result.Quantity)
	require.Equal(t, uint64(170000), f.view(t, d.Id).Shortage)
	strike.TypeId = 2
	setSupply(1080000)
	_, err = f.m.FleetDepotSabotage(ctx, strike)
	require.Error(t, err)
	setSupply(1079999)
	result, err = f.m.FleetDepotSabotage(ctx, strike)
	require.NoError(t, err)
	require.Equal(t, uint64(1), result.Quantity)
	setSupply(1800000)
	require.Equal(t, uint64(540000), f.view(t, d.Id).Draw)
	require.Zero(t, f.view(t, d.Id).Shortage)
	_, err = f.m.FleetDepotSabotage(ctx, strike)
	require.Error(t, err)
}

func TestFleetDepotQuoteBoundsAndIntake(t *testing.T) {
	f := newDepotFixture(t)
	k, ctx := f.k, f.ctx
	v := f.view(t, "12-1")
	require.Equal(t, uint64(3), v.Fills[7].BidQuantity)
	q := &types.QueryFleetDepotQuoteRequest{PlayerId: "1-42", DepotId: "12-1", TypeId: 9, StructId: "5-123", Quantity: 1}
	offer, err := k.FleetDepotQuote(ctx, q)
	require.NoError(t, err)
	require.Empty(t, offer.BlockedReason)
	require.Equal(t, uint64(90), offer.Total)
	require.Equal(t, uint64(300000), offer.RequiredPower)
	_, err = f.m.FleetDepotSell(ctx, f.sale())
	require.NoError(t, err)
	_, err = f.m.FleetDepotUpdateListing(ctx, &types.MsgFleetDepotUpdateListing{Creator: f.actor, DepotId: "12-1", TypeId: 9, Ask: 110, Maximum: 0})
	require.NoError(t, err)
	v = f.view(t, "12-1")
	require.Zero(t, v.Fills[7].BidQuantity)
	require.Equal(t, uint64(1), v.Fills[7].AskQuantity)
	require.Equal(t, uint64(300000), v.Draw)
	m := f.buy()
	m.DeliveryMode = "depot"
	m.RecipientDepotId = "12-2"
	m.OperatingAmbit = types.Ambit_none
	m.Denom = "uguild.0-2"
	_, err = f.m.FleetDepotBuy(ctx, m)
	require.Error(t, err)
	m.Denom = "uguild.0-1"
	cc := k.NewCurrentContext(ctx)
	cc.GetSubstation("4-2").SetConnectionCapacityMaximum(299999)
	require.NoError(t, cc.CommitAll())
	_, err = f.m.FleetDepotBuy(ctx, m)
	require.ErrorContains(t, err, "intake_limit")
	require.Equal(t, int64(500), f.balance("12-2"))
	require.Equal(t, int64(410), f.balance("12-1"))
	_, err = f.m.FleetDepotBuy(ctx, f.buy())
	require.NoError(t, err)
	_, err = f.m.FleetDepotBuy(ctx, f.buy())
	require.ErrorContains(t, err, "insufficient_stock")
	require.Equal(t, int64(520), f.balance("12-1"))
}

type failDepotReceipt struct{ sdk.EventManagerI }

func (em failDepotReceipt) EmitTypedEvent(msg sdk.Msg) error {
	if _, ok := msg.(*types.EventFleetDepot); ok {
		return fmt.Errorf("injected depot publication failure")
	}
	return em.EventManagerI.EmitTypedEvent(msg)
}

func TestFleetDepotCommitReportsReceiptFailure(t *testing.T) {
	k, _, goCtx := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(goCtx)
	g := types.CreateEmptyGuild()
	g.Id = "0-1"
	g.Index = 1
	g.Owner = "1-1"
	k.SetGuild(ctx, g)
	branch, _ := ctx.CacheContext()
	branch = branch.WithEventManager(failDepotReceipt{branch.EventManager()})
	require.ErrorContains(t, k.InitFleetDepots(branch, []types.Guild{g}, nil, true), "injected depot publication failure")
	require.Empty(t, k.GetAllFleetDepots(ctx))
	k.MigrateFleetDepots(ctx)
	require.Len(t, k.GetAllFleetDepots(ctx), 1)
}

func TestFleetDepotMaximumDefenseCleanup(t *testing.T) {
	f := newDepotFixture(t)
	preview := func(reason string) string {
		t.Helper()
		work, err := f.k.FleetDepotSellWork(f.ctx, &types.QueryFleetDepotSellWorkRequest{StructId: "5-123", ReferenceHeight: 100})
		require.NoError(t, err)
		quote, err := f.k.FleetDepotQuote(f.ctx, &types.QueryFleetDepotQuoteRequest{PlayerId: "1-42", DepotId: "12-1", TypeId: 9, StructId: "5-123"})
		require.NoError(t, err)
		require.Equal(t, quote.Height, work.Height)
		require.Equal(t, quote.BlockedReason, work.BlockedReason)
		if reason == "" {
			require.Empty(t, work.BlockedReason)
		} else {
			require.Contains(t, work.BlockedReason, reason)
		}
		require.NotEmpty(t, work.Challenge)
		return work.Challenge
	}
	// Builders can prepare a proof before the hull is eligible to sell.
	require.NoError(t, f.k.SetStructAttribute(f.ctx, "1-5-123", uint64(types.StructStateMaterialized)))
	challenge := preview("ineligible_hull")
	require.NoError(t, f.k.SetStructAttribute(f.ctx, "1-5-123", uint64(types.StructStateMaterialized|types.StructStateBuilt|types.StructStateOnline)))
	for i := 0; i < types.FleetDepotDefenseLimit; i++ {
		f.k.SetStructDefender(f.ctx, "5-123", 123, fmt.Sprintf("5-%d", i+200))
	}
	require.Len(t, f.k.GetAllStructDefender(f.ctx, "5-123"), types.FleetDepotDefenseLimit)
	require.Equal(t, challenge, preview(""))
	f.k.SetStructDefender(f.ctx, "5-123", 123, "5-500")
	require.Equal(t, challenge, preview("defense_limit"))
	_, err := f.m.FleetDepotSell(f.ctx, f.sale())
	require.ErrorContains(t, err, "defense_limit")
	require.Equal(t, int64(500), f.balance("12-1"))
	f.k.ClearStructDefender(f.ctx, "5-123", "5-500")
	require.Equal(t, challenge, preview(""))
	_, err = f.m.FleetDepotSell(f.ctx, f.sale())
	require.NoError(t, err)
	require.Empty(t, f.k.GetAllStructDefender(f.ctx, "5-123"))
	for i := 0; i < types.FleetDepotDefenseLimit; i++ {
		require.Zero(t, f.k.GetStructAttribute(f.ctx, fmt.Sprintf("5-5-%d", i+200)))
	}
}

func TestFleetDepotPurchasedWreckIsNotAShipment(t *testing.T) {
	f := newDepotFixture(t)
	ctx, k := f.ctx, f.k
	_, err := f.m.FleetDepotSell(ctx, f.sale())
	require.NoError(t, err)
	hull, err := f.m.FleetDepotBuy(ctx, f.buy())
	require.NoError(t, err)
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	trash := &types.MsgStructTrash{Creator: f.actor, StructId: hull.StructId}
	_, err = f.m.StructTrash(ctx, trash)
	require.NoError(t, err)
	_, err = f.m.StructTrash(ctx, trash)
	require.Error(t, err)
	require.Equal(t, uint64(163), k.GetStructAttribute(ctx, "1-"+hull.StructId))
	require.Zero(t, k.NewCurrentContext(ctx).GetPlayer("1-42").GetBuiltQuantity(9))
	require.Len(t, k.GetStructDestructionQueueExport(ctx), 1)
	deaths := 0
	for _, event := range ctx.EventManager().Events() {
		switch event.Type {
		case "structs.structs.EventStructDestroyed":
			deaths++
			var detail struct{ StructID, OwnerID, Cause string }
			for _, entry := range event.Attributes {
				if entry.Key == "eventStructDestroyedDetail" {
					require.NoError(t, json.Unmarshal([]byte(entry.Value), &detail))
					require.Equal(t, hull.StructId, detail.StructID)
					require.Equal(t, "1-42", detail.OwnerID)
				}
			}
			require.Equal(t, "trashed", detail.Cause)
		case "structs.structs.EventDelete", "structs.structs.EventFleetDepotShipOut":
			t.Fatalf("unexpected %s before cleanup", event.Type)
		}
	}
	require.Equal(t, 1, deaths)
	k.StructSweepDestroyed(ctx.WithBlockHeight(ctx.BlockHeight() + types.StructSweepDelay - 1))
	fleet, _ := k.GetFleet(ctx, "9-42")
	require.Equal(t, hull.StructId, fleet.Land[0])
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	k.StructSweepDestroyed(ctx.WithBlockHeight(ctx.BlockHeight() + types.StructSweepDelay))
	fleet, _ = k.GetFleet(ctx, "9-42")
	require.Empty(t, fleet.Land[0])
	_, exists := k.GetStruct(ctx, hull.StructId)
	require.False(t, exists)
	deleted := 0
	for _, event := range ctx.EventManager().Events() {
		if event.Type == "structs.structs.EventDelete" {
			deleted++
		}
		require.NotEqual(t, "structs.structs.EventStructDestroyed", event.Type)
	}
	require.Equal(t, 1, deleted)
}

func TestFleetDepotImportOverflowAndRankAuthority(t *testing.T) {
	f := newDepotFixture(t)
	k, ctx := f.k, f.ctx
	g := types.CreateEmptyGuild()
	g.Index = 3
	g.Id = "0-3"
	g.Owner = "1-42"
	k.SetGuild(ctx, g)
	d := types.NewFleetDepot(g.Id)
	d.SubstationId = "4-1"
	d.Listings[7].Stock = math.MaxUint64
	require.ErrorContains(t, k.InitFleetDepots(ctx, []types.Guild{g}, []types.FleetDepot{d}, false), "draw_overflow")
	d.Listings[7].Stock = 2
	d.Listings[7].Ask = math.MaxUint64
	require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{g}, []types.FleetDepot{d}, false))
	cc := k.NewCurrentContext(ctx)
	cc.SetGridAttribute(keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, "4-1"), 3000000)
	cc.UpdateSubstationConnectionCapacity("4-1")
	require.NoError(t, cc.CommitAll())
	importOrder := &types.MsgFleetDepotBuy{Creator: f.actor, DepotId: "12-3", RecipientDepotId: "12-2", DeliveryMode: "depot", TypeId: 9, Quantity: 2, Denom: "uguild.0-3", MaximumTotal: math.MaxUint64}
	_, err := f.m.FleetDepotBuy(ctx, importOrder)
	require.ErrorContains(t, err, "overflow")
	require.Equal(t, uint64(600000), f.view(t, d.Id).Draw)
	require.Zero(t, f.view(t, "12-2").Draw)
	_, err = f.m.FleetDepotUpdateListing(ctx, &types.MsgFleetDepotUpdateListing{Creator: f.actor, DepotId: d.Id, TypeId: 9, Ask: 5})
	require.NoError(t, err)
	_, err = f.m.PermissionGuildRankSet(ctx, &types.MsgPermissionGuildRankSet{Creator: f.actor, ObjectId: "12-2", GuildId: "0-2", Permission: uint64(types.PermTokenTransfer), Rank: 5})
	require.NoError(t, err)
	addr, _ := types.VaultAddress("12-2")
	coins := sdk.NewCoins(sdk.NewInt64Coin("uguild.0-3", 10))
	require.NoError(t, k.BankKeeper().MintCoins(ctx, types.ModuleName, coins))
	require.NoError(t, k.BankKeeper().SendCoinsFromModuleToAccount(ctx, types.ModuleName, addr, coins))
	importOrder.Quantity = 1
	for i := uint64(1); i <= 2; i++ {
		key := sdk.AccAddress([]byte(fmt.Sprintf("operator-%011d", i))).String()
		p := types.Player{Id: fmt.Sprintf("1-%d", i), Index: i, Creator: key, PrimaryAddress: key, GuildId: "0-2", GuildRank: 6}
		k.SetPlayer(ctx, p)
		require.NoError(t, k.SetPlayerIndexForAddress(ctx, key, i))
		k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(key), types.PermTokenTransfer)
		importOrder.Creator = key
		_, err = f.m.FleetDepotBuy(ctx, importOrder)
		require.Error(t, err)
		p.GuildRank = 5
		k.SetPlayer(ctx, p)
		_, err = f.m.FleetDepotBuy(ctx, importOrder)
		require.NoError(t, err)
	}
	require.Zero(t, f.view(t, d.Id).Draw)
	require.Equal(t, uint64(600000), f.view(t, "12-2").Draw)
	require.True(t, k.BankKeeper().GetBalance(ctx, addr, "uguild.0-3").IsZero())
	require.Equal(t, uint64(10), f.view(t, d.Id).Balance)
	require.Equal(t, "uguild.0-2", f.view(t, "12-2").Denom)
}

// An upgrade handler's error halts the chain, so the migration repairs or
// reports legacy rows the depot rules cannot accept instead of refusing.
func TestFleetDepotMigrationRepairsInsteadOfHalting(t *testing.T) {
	k, _, goCtx := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(goCtx)
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner = "0-1", 1, "1-7"
	k.SetGuild(ctx, g)
	reserved := uint64(types.StructStateShippedIn | types.StructStateShippedOut)
	require.NoError(t, k.SetStructAttribute(ctx, "1-5-123", reserved|uint64(types.StructStateBuilt)))
	k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes("12-1", "1-7"), types.PermAll)
	k.SetGuildRankPermissionStoreOnly(ctx, "12-1", "0-1", types.PermAll, 4)
	// A tradable ship above the defense limit stays as it is: a sale refuses it.
	k.SetStruct(ctx, types.Struct{Id: "5-123", Index: 123, Owner: "1-7", Type: 9})
	for i := 0; i <= types.FleetDepotDefenseLimit; i++ {
		k.SetStructDefender(ctx, "5-123", 123, fmt.Sprintf("5-%d", i+200))
	}

	k.MigrateFleetDepots(ctx)
	require.Len(t, k.GetAllFleetDepots(ctx), 1)
	require.Equal(t, uint64(types.StructStateBuilt), k.GetStructAttribute(ctx, "1-5-123"))
	require.Empty(t, k.GetAllPermissionExport(ctx), "a pre-written grant on a future depot is cleared")
	require.Empty(t, k.GetAllGuildRankPermissionExport(ctx))
	require.Len(t, k.GetAllStructDefender(ctx, "5-123"), types.FleetDepotDefenseLimit+1)
}

// Coins left at a depot address before its guild existed can be withdrawn to
// the guild vault in any denom, while funding and trading stay guild tokens.
func TestFleetDepotWithdrawsStrayCoins(t *testing.T) {
	f := newDepotFixture(t)
	depot, _ := types.VaultAddress("12-1")
	guildVault, _ := types.VaultAddress("0-1")
	stray := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 5))
	require.NoError(t, f.k.BankKeeper().MintCoins(f.ctx, types.ModuleName, stray))
	require.NoError(t, f.k.BankKeeper().SendCoinsFromModuleToAccount(f.ctx, types.ModuleName, depot, stray))

	send := func(from, to string, coins sdk.Coins) error {
		_, err := f.m.VaultSend(f.ctx, &types.MsgVaultSend{Creator: f.actor, OwnerId: from, RecipientOwnerId: to, Amount: coins})
		return err
	}
	require.ErrorContains(t, send("12-1", "1-42", stray), "wrong_parent")
	require.NoError(t, send("12-1", "0-1", stray))
	require.True(t, f.k.BankKeeper().GetBalance(f.ctx, depot, "ualpha").IsZero())
	require.Equal(t, int64(5), f.k.BankKeeper().GetBalance(f.ctx, guildVault, "ualpha").Amount.Int64())
	require.ErrorContains(t, send("0-1", "12-1", stray), "guild_tokens_only")
}
