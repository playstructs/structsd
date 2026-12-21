package keeper_test

import (
	"encoding/hex"
	"strconv"
	"testing"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	keeperlib "structs/x/structs/keeper"
	"structs/x/structs/types"
)

type dailyFixture struct {
	t      *testing.T
	k      keeperlib.Keeper
	ms     types.MsgServer
	ctx    sdk.Context
	signer string
}

func newDaily(t *testing.T) *dailyFixture {
	k, ms, ctx := setupMsgServer(t)
	sdkCtx := sdk.UnwrapSDKContext(ctx).WithChainID("daily-test").WithBlockTime(time.Unix(20000*86400, 0)).WithBlockHeight(100).WithHeaderHash(make([]byte, 32))
	signer := sdk.AccAddress("production-owner-001").String()
	p := testAppendPlayer(k, sdkCtx, types.Player{Creator: signer, PrimaryAddress: signer})
	planet := testAppendPlanet(k, sdkCtx, types.Planet{Creator: signer, Owner: p.Id, Land: []string{"5-1", "5-2"}, LandSlots: 2})
	p.PlanetId = planet.Id
	k.SetPlayer(sdkCtx, p)
	k.SetGridAttribute(sdkCtx, "2-"+p.Id, 10_000_000)
	k.SetGridAttribute(sdkCtx, "0-"+p.Id, 1)
	k.SetGridAttribute(sdkCtx, "4-"+p.Id, types.PlayerPassiveDraw)
	for _, st := range types.CreateStructTypeGenesis() {
		if st.Id == 14 || st.Id == 15 {
			k.SetStructType(sdkCtx, st)
		}
	}
	for i := uint64(0); i < 2; i++ {
		u := testAppendStruct(k, sdkCtx, types.Struct{Creator: signer, Owner: p.Id, LocationType: types.ObjectType_planet, LocationId: planet.Id, Type: 14 + i, OperatingAmbit: types.Ambit_land, Slot: i})
		require.Equal(t, planet.Land[i], u.Id)
		k.SetStructAttribute(sdkCtx, "1-"+u.Id, uint64(types.StructStateBuilt|types.StructStateMaterialized))
	}
	require.NoError(t, k.InitProduction(sdkCtx, types.GenesisState{}))
	return &dailyFixture{t, k, ms, sdkCtx, signer}
}
func (d *dailyFixture) at(day, height int64) {
	d.ctx = d.ctx.WithBlockTime(time.Unix((20000+day)*86400, 0)).WithBlockHeight(height)
	require.NoError(d.t, d.k.AdvanceProduction(d.ctx))
}
func (d *dailyFixture) activate(id string) error {
	_, err := d.ms.StructActivate(d.ctx, &types.MsgStructActivate{Creator: d.signer, StructId: id})
	return err
}
func (d *dailyFixture) view(id string) *types.ProductionView {
	r, err := d.k.Production(d.ctx, &types.QueryProductionRequest{StructId: id})
	require.NoError(d.t, err)
	return r.Production
}
func (d *dailyFixture) solve(id string, n uint64) (*types.ProductionResult, error) {
	v := d.view(id)
	require.NotNil(d.t, v.Job)
	var buf [40]byte
	copy(buf[:], v.Job.Challenge)
	digest := types.WorkDigest(&buf, n)
	proof, nonce := hex.EncodeToString(digest[:]), strconv.FormatUint(n, 10)
	if id == "5-1" {
		r, e := d.ms.StructOreMinerComplete(d.ctx, &types.MsgStructOreMinerComplete{Creator: d.signer, StructId: id, Proof: proof, Nonce: nonce})
		return r.Production, e
	}
	r, e := d.ms.StructOreRefineryComplete(d.ctx, &types.MsgStructOreRefineryComplete{Creator: d.signer, StructId: id, Proof: proof, Nonce: nonce})
	return r.Production, e
}

func TestDailyConcurrentExpiryAndQueries(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	require.Error(t, d.activate("5-2"))
	d.at(0, 102)
	require.NoError(t, d.activate("5-2"))
	a, b := d.view("5-1"), d.view("5-2")
	require.Equal(t, a.Job.Work, b.Job.Work)
	require.NotEqual(t, a.Job.Challenge, b.Job.Challenge)
	d.at(1, 110)
	ctx := d.ctx
	raw := d.k.GetGridAttribute(ctx, "4-1-1")
	require.Equal(t, uint64(types.PlayerPassiveDraw+1000000), raw)
	for _, id := range []string{"5-1", "5-2"} {
		require.Nil(t, d.view(id).Job)
		s, err := d.k.Struct(ctx, &types.QueryGetStructRequest{Id: id})
		require.NoError(t, err)
		require.False(t, s.StructAttributes.IsOnline)
		a, err := d.k.StructAttribute(ctx, &types.QueryGetStructAttributeRequest{StructId: id, AttributeType: "status"})
		require.NoError(t, err)
		require.Equal(t, s.StructAttributes.Status, a.Attribute)
	}
	planet, err := d.k.Planet(ctx, &types.QueryGetPlanetRequest{Id: "2-1"})
	require.NoError(t, err)
	require.Zero(t, planet.PlanetAttributes.BlockStartOreMine)
	require.Zero(t, planet.PlanetAttributes.OreRefiningActiveQuantity)
	attrs, err := d.k.StructAttributeAll(ctx, &types.QueryAllStructAttributeRequest{})
	require.NoError(t, err)
	for _, a := range attrs.StructAttributeRecords {
		if a.AttributeId == "1-5-1" || a.AttributeId == "1-5-2" {
			require.Zero(t, a.Value&uint64(types.StructStateOnline))
		}
	}
	mirrors, err := d.k.PlanetAttributeAll(ctx, &types.QueryAllPlanetAttributeRequest{})
	require.NoError(t, err)
	for _, a := range mirrors.PlanetAttributeRecords {
		switch a.AttributeId {
		case "12-2-1", "13-2-1", "14-2-1", "15-2-1":
			require.Zero(t, a.Value)
		}
	}
	player, err := d.k.Player(ctx, &types.QueryGetPlayerRequest{Id: "1-1"})
	require.NoError(t, err)
	require.Equal(t, uint64(types.PlayerPassiveDraw), player.GridAttributes.StructsLoad)
	grid, err := d.k.Grid(ctx, &types.QueryGetGridRequest{AttributeId: "4-1-1"})
	require.NoError(t, err)
	require.Equal(t, uint64(types.PlayerPassiveDraw), grid.GridRecord.Value)
	page, err := d.k.GridAll(ctx, &types.QueryAllGridRequest{})
	require.NoError(t, err)
	require.Contains(t, page.GridRecords, grid.GridRecord)
	require.Equal(t, raw, d.k.GetGridAttribute(ctx, "4-1-1"))
	require.NoError(t, d.activate("5-1"))
	require.Equal(t, uint64(types.PlayerPassiveDraw+500000), d.k.GetGridAttribute(ctx, "4-1-1"))
	require.Zero(t, d.k.GetPlanetAttribute(ctx, "13-2-1"))
}

func TestDailyRestartAndBlockade(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	_, err := d.solve("5-1", 234153180)
	require.Error(t, err)
	d.at(0, 101)
	_, err = d.solve("5-1", 234153180)
	require.NoError(t, err)
	d.at(1, 110)
	require.NoError(t, d.activate("5-1"))
	before := d.view("5-1")
	_, err = d.ms.StructDeactivateBatch(d.ctx, &types.MsgStructDeactivateBatch{Creator: d.signer, StructId: []string{"5-1", "5-2"}})
	require.Error(t, err)
	require.True(t, d.view("5-1").Online)
	_, err = d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
	require.NoError(t, err)
	d.at(1, 112)
	require.NoError(t, d.activate("5-1"))
	after := d.view("5-1")
	require.NotEqual(t, before.Job.Challenge, after.Job.Challenge)
	require.Equal(t, uint32(1), after.Progress)
	require.Equal(t, uint64(112), after.Job.StartHeight)
	d.at(1, 113)
	_, err = d.ms.StructOreMinerComplete(d.ctx, &types.MsgStructOreMinerComplete{Creator: d.signer, StructId: "5-1", Nonce: "304543082", Proof: "0000000151137e8458579ac09b047427f61cb196f2c6f46a48555c7cd5d9eae2"})
	require.Error(t, err)
	for _, id := range []string{"9-2", "9-3", ""} {
		cc := d.k.NewCurrentContext(d.ctx)
		cc.GetPlanet("2-1").SetLocationListStart(id)
		cc.CommitAll()
		v := d.view("5-1")
		require.Equal(t, after.Job, v.Job)
		require.Equal(t, id != "", v.UnderRaid)
		if id != "" {
			_, err = d.solve("5-1", 1)
			require.ErrorContains(t, err, "under_raid")
		}
	}
	d.at(2, 120)
	require.Zero(t, d.view("5-1").Progress)
	require.Nil(t, d.view("5-1").Job)
}

func TestDailyParallelCredit(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		d := newDaily(t)
		require.NoError(t, d.activate("5-1"))
		d.at(0, 102)
		require.NoError(t, d.activate("5-2"))
		d.ctx = d.ctx.WithBlockHeight(103).WithBlockTime(d.ctx.BlockTime().Add(300 * time.Second))
		ids := []string{"5-1", "5-2"}
		if reverse {
			ids[0], ids[1] = ids[1], ids[0]
		}
		for _, id := range ids {
			n := map[string]uint64{"5-1": 234153180, "5-2": 8213968}[id]
			result, err := d.solve(id, n)
			require.NoError(t, err)
			require.False(t, result.Payout)
			require.True(t, result.Production.SolvedToday)
		}
		both, err := d.k.ProductionByPlayer(d.ctx, &types.QueryProductionByPlayerRequest{PlayerId: "1-1"})
		require.NoError(t, err)
		require.True(t, both.Mine.SolvedToday && both.Refine.SolvedToday)
		require.Equal(t, uint64(types.PlayerPassiveDraw), d.k.GetGridAttribute(d.ctx, "4-1-1"))
		window, err := d.k.ProductionWindow(d.ctx, &types.QueryProductionWindowRequest{})
		require.NoError(t, err)
		require.Equal(t, types.ProductionWork, window.Window.Work)
	}
}

func TestProductionFixedAcrossSkippedWindows(t *testing.T) {
	d := newDaily(t)
	d.ctx = d.ctx.WithBlockTime(time.Unix(20001*86400-1, 999999999))
	require.NoError(t, d.activate("5-2"))
	d.at(1, 110)
	read := func() *types.QueryProductionWindowResponse {
		r, err := d.k.ProductionWindow(d.ctx, &types.QueryProductionWindowRequest{})
		require.NoError(t, err)
		return r
	}
	require.Nil(t, d.view("5-2").Job)
	require.Equal(t, types.ProductionWork, read().Window.Work)
	d.at(10, 150)
	r := read()
	require.Equal(t, types.ProductionWork, r.Window.Work)
	require.Equal(t, uint64(20010), r.Window.Day)
	d.at(10, 151)
	require.Equal(t, r.Window.Day, read().Window.Day)
	require.Error(t, d.k.AdvanceProduction(d.ctx.WithBlockTime(time.Unix(1, 0))))
}

func (d *dailyFixture) prepareBuild(id string) *types.MsgStructBuildComplete {
	d.t.Helper()
	d.at(0, 1000000000)
	u := d.k.NewCurrentContext(d.ctx).GetStruct(id)
	d.k.SetStructAttribute(d.ctx, u.StatusAttributeId, uint64(types.StructStateMaterialized))
	d.k.SetStructAttribute(d.ctx, u.BlockStartBuildAttributeId, 1)
	d.k.SetGridAttribute(d.ctx, "4-1-1", types.PlayerPassiveDraw+u.GetStructType().BuildDraw)
	s := u.GetStruct()
	s.BuildOpening = &types.WorkOpening{StartHeight: 1, Header: d.ctx.HeaderHash()}
	d.k.SetStruct(d.ctx, s)
	nonce, proof := testTimedProof(d.t, s.BuildChallenge(d.ctx.ChainID()))
	return &types.MsgStructBuildComplete{Creator: d.signer, StructId: id, Nonce: nonce, Proof: proof}
}

func TestProductionBuildOffline(t *testing.T) {
	for _, id := range []string{"5-1", "5-2"} {
		d := newDaily(t)
		msg := d.prepareBuild(id)
		_, err := d.ms.StructBuildComplete(d.ctx, msg)
		require.NoError(t, err)
		require.Nil(t, d.view(id).Job)
		require.False(t, d.view(id).Online)
		require.Equal(t, uint64(types.PlayerPassiveDraw), d.k.GetGridAttribute(d.ctx, "4-1-1"))
		require.NoError(t, d.activate(id))
		require.True(t, d.view(id).Online)
	}
}

func TestProductionTrashSweepAndRebuild(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 101)
	_, err := d.solve("5-1", 234153180)
	require.NoError(t, err)
	d.at(0, 104)
	_, err = d.ms.StructTrash(d.ctx, &types.MsgStructTrash{Creator: d.signer, StructId: "5-1"})
	require.NoError(t, err)
	require.Zero(t, d.view("5-1").Progress)
	require.Error(t, d.activate("5-1"))
	d.at(0, 104+int64(types.StructSweepDelay))
	d.k.StructSweepDestroyed(d.ctx)
	_, found := d.k.GetStruct(d.ctx, "5-1")
	require.False(t, found)
	u := testAppendStruct(d.k, d.ctx, types.Struct{Creator: d.signer, Owner: "1-1", LocationType: types.ObjectType_planet, LocationId: "2-1", Type: 14, OperatingAmbit: types.Ambit_land})
	p, _ := d.k.GetPlanet(d.ctx, "2-1")
	p.Land[0] = u.Id
	d.k.SetPlanet(d.ctx, p)
	d.k.SetStructAttribute(d.ctx, "1-"+u.Id, uint64(types.StructStateBuilt|types.StructStateMaterialized))
	require.ErrorContains(t, d.activate(u.Id), "solved_today")
	d.at(1, d.ctx.BlockHeight()+1)
	require.NoError(t, d.activate(u.Id))
	require.Equal(t, uint32(1), d.view(u.Id).Job.Step)
	require.Equal(t, uint64(2), d.view(u.Id).Attempt)
}

func TestProductionExportImport(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	export := func() types.GenesisState {
		g := types.GenesisState{GridList: d.k.GetAllGridExport(d.ctx), StructAttributeList: d.k.GetAllStructAttributeExport(d.ctx), PlanetAttributeList: d.k.GetAllPlanetAttributeExport(d.ctx)}
		d.k.ExportProduction(d.ctx, &g)
		require.NoError(t, g.ValidateProduction())
		return g
	}
	g := export()
	clone := newDaily(t)
	require.NoError(t, clone.k.InitProduction(clone.ctx, g))
	require.Equal(t, d.view("5-1"), clone.view("5-1"))
	require.Equal(t, uint64(types.PlayerPassiveDraw+500000), clone.k.GetGridAttribute(clone.ctx, "4-1-1"))
	for _, chain := range []string{"daily-test", "fork"} {
		fresh := newDaily(t)
		fresh.ctx = fresh.ctx.WithChainID(chain).WithBlockHeight(1)
		require.NoError(t, fresh.k.InitProduction(fresh.ctx, g))
		require.Nil(t, fresh.view("5-1").Job)
		require.Equal(t, uint64(types.PlayerPassiveDraw), fresh.k.GetGridAttribute(fresh.ctx, "4-1-1"))
	}
	g.ProductionOwners[0].Mine.Job.Challenge[1] ^= 1
	require.Error(t, g.ValidateProduction())
	d.at(1, 110)
	g = export()
	require.Nil(t, g.ProductionOwners[0].Mine.Job)
	require.Equal(t, uint64(types.PlayerPassiveDraw+500000), d.k.GetGridAttribute(d.ctx, "4-1-1"))
	for _, a := range g.GridList {
		if a.AttributeId == "4-1-1" {
			require.Equal(t, uint64(types.PlayerPassiveDraw), a.Value)
		}
	}
	for _, a := range g.StructAttributeList {
		if a.AttributeId == "1-5-1" {
			require.Zero(t, a.Value&uint64(types.StructStateOnline))
		}
	}
}

func TestProductionPermissionAndResourceRecheck(t *testing.T) {
	d := newDaily(t)
	d.k.SetGridAttribute(d.ctx, "0-2-1", 0)
	require.ErrorContains(t, d.activate("5-1"), "empty")
	d.k.SetGridAttribute(d.ctx, "0-2-1", 1)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 101)
	job := d.view("5-1").Job
	d.k.SetGridAttribute(d.ctx, "0-2-1", 0)
	_, err := d.solve("5-1", 234153180)
	require.ErrorContains(t, err, "empty")
	require.Equal(t, job, d.view("5-1").Job)
	d.k.SetGridAttribute(d.ctx, "0-2-1", 1)
	delegate := testThrottleAuthPlayer(t, d.k, d.ctx, "delegate")
	d.signer = delegate.PrimaryAddress
	_, err = d.solve("5-1", 234153180)
	require.Error(t, err)
	key := keeperlib.GetObjectPermissionIDBytes("1-1", delegate.Id)
	d.k.SetPermissionsByBytes(d.ctx, key, types.PermHashMine)
	require.True(t, d.k.ThrottleTargetAuthorized(d.ctx, d.signer, types.ObjectType_struct, "5-1", types.PermHashMine))
	require.False(t, d.k.ThrottleTargetAuthorized(d.ctx, d.signer, types.ObjectType_struct, "5-2", types.PermHashMine))
	d.k.SetPermissionsByBytes(d.ctx, keeperlib.GetAddressPermissionIDBytes(d.signer), types.PermPlay)
	_, err = d.solve("5-1", 234153180)
	require.Error(t, err)
	d.k.SetPermissionsByBytes(d.ctx, keeperlib.GetAddressPermissionIDBytes(d.signer), types.PermHashMine)
	d.k.SetPermissionsByBytes(d.ctx, key, types.Permissionless)
	_, err = d.solve("5-1", 234153180)
	require.Error(t, err)
	d.k.SetPermissionsByBytes(d.ctx, key, types.PermHashMine)
	result, err := d.solve("5-1", 234153180)
	require.NoError(t, err)
	require.Equal(t, "1-1", result.Production.PlayerId)
}

func TestProductionPlanetCompletion(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 102)
	require.NoError(t, d.activate("5-2"))
	d.at(0, 103)
	_, err := d.solve("5-2", 8213968)
	require.NoError(t, err)
	d.k.SetGridAttribute(d.ctx, "0-2-1", 0)
	p, _ := d.k.GetPlayer(d.ctx, "1-1")
	p.FleetId = "9-1"
	d.k.SetPlayer(d.ctx, p)
	d.k.SetFleet(d.ctx, types.Fleet{Owner: p.Id, Id: p.FleetId, LocationId: "2-1", LocationType: types.ObjectType_planet})
	_, err = d.ms.PlanetExplore(d.ctx, &types.MsgPlanetExplore{Creator: d.signer, PlayerId: p.Id})
	require.NoError(t, err)
	both, err := d.k.ProductionByPlayer(d.ctx, &types.QueryProductionByPlayerRequest{PlayerId: p.Id})
	require.NoError(t, err)
	require.Empty(t, both.Mine.StructId)
	require.Empty(t, both.Refine.StructId)
	require.True(t, both.Refine.SolvedToday)
	require.Zero(t, both.Refine.Progress)
	require.Equal(t, uint64(types.PlayerPassiveDraw), d.k.GetGridAttribute(d.ctx, "4-1-1"))
}

func TestProductionCorruptBookingFailsClosed(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 102)
	require.NoError(t, d.activate("5-2"))
	d.k.SetGridAttribute(d.ctx, "4-1-1", 500000)
	_, err := d.ms.StructDeactivateBatch(d.ctx, &types.MsgStructDeactivateBatch{Creator: d.signer, StructId: []string{"5-1", "5-2"}})
	require.Error(t, err)
	require.NotNil(t, d.view("5-1").Job)
	require.NotNil(t, d.view("5-2").Job)
	d.at(1, 110)
	require.Error(t, d.activate("5-1"))
	require.Equal(t, uint64(500000), d.k.GetGridAttribute(d.ctx, "4-1-1"))
}

func TestProductionMidnightUTCProofBoundary(t *testing.T) {
	// The same valid solution, submitted one nanosecond apart on two
	// independent histories. A local time zone must not affect the deadline.
	midnight := time.Unix(20001*86400, 0).In(time.FixedZone("west", -5*3600))
	for _, offset := range []time.Duration{-time.Nanosecond, 0} {
		d := newDaily(t)
		require.NoError(t, d.activate("5-1"))
		old := d.view("5-1").Job
		var buf [40]byte
		copy(buf[:], old.Challenge)
		digest := types.WorkDigest(&buf, 234153180)
		msg := &types.MsgStructOreMinerComplete{Creator: d.signer, StructId: "5-1",
			Proof: hex.EncodeToString(digest[:]), Nonce: "234153180"}
		require.True(t, types.CheckProductionProof(old, msg.Proof, msg.Nonce))
		d.ctx = d.ctx.WithBlockHeight(101).WithBlockTime(midnight.Add(offset))
		require.NoError(t, d.k.AdvanceProduction(d.ctx))
		_, err := d.ms.StructOreMinerComplete(d.ctx, msg)
		if offset < 0 {
			require.NoError(t, err)
			require.True(t, d.view("5-1").SolvedToday)
			continue
		}
		require.Error(t, err)
		require.Nil(t, d.view("5-1").Job)
		d.at(1, 105)
		require.NoError(t, d.activate("5-1"))
		current := d.view("5-1").Job
		require.NotEqual(t, old.Challenge, current.Challenge)
		d.at(1, 106)
		_, err = d.ms.StructOreMinerComplete(d.ctx, msg)
		require.ErrorContains(t, err, "proof_rejected")
		require.Equal(t, current, d.view("5-1").Job)
		require.Zero(t, d.view("5-1").Progress)
	}
}
