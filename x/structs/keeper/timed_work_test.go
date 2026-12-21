package keeper_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
)

func workEvents(t *testing.T, ctx sdk.Context) []*types.EventWork {
	t.Helper()
	var out []*types.EventWork
	for _, e := range ctx.EventManager().ABCIEvents() {
		if e.Type == "structs.structs.EventWork" {
			msg, err := sdk.ParseTypedEvent(e)
			require.NoError(t, err)
			out = append(out, msg.(*types.EventWork))
		}
	}
	return out
}

func TestRaidWorkChangesWithoutReopening(t *testing.T) {
	k, _, wrapped := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(wrapped).WithBlockHeight(100).WithHeaderHash(bytes.Repeat([]byte{1}, 32))
	owner := testAppendPlayer(k, ctx, types.Player{})
	planet := testAppendPlanet(k, ctx, types.Planet{Owner: owner.Id})
	owner.PlanetId = planet.Id
	k.SetPlayer(ctx, owner)
	for _, id := range []string{"9-2", "9-3"} {
		k.SetFleet(ctx, types.Fleet{Id: id, LocationId: planet.Id, LocationType: types.ObjectType_planet, Status: types.FleetStatus_away})
	}
	read := func(fleet string) *types.WorkView {
		v, err := k.RaidWork(ctx, &types.QueryRaidWorkRequest{FleetId: fleet})
		require.NoError(t, err)
		return v
	}
	cc := k.NewCurrentContext(ctx)
	p := cc.GetPlanet(planet.Id)
	p.SetLocationListStart("9-2")
	cc.CommitAll()
	v := read("9-2")
	require.Len(t, v.Challenge, 32)
	require.Equal(t, "waiting", v.Status)
	require.Zero(t, v.Work)
	require.Equal(t, v, workEvents(t, ctx)[0].Job)
	require.Equal(t, "queued", read("9-3").Status)
	require.Empty(t, read("9-3").Challenge)
	ctx = ctx.WithBlockHeight(130).WithHeaderHash(bytes.Repeat([]byte{2}, 32))
	require.Equal(t, uint64(16), read("9-2").Work)
	cc = k.NewCurrentContext(ctx)
	cc.GetPlanet(planet.Id).PlanetaryShieldIncrement(250)
	cc.CommitAll()
	raised := read("9-2")
	require.Equal(t, "waiting", raised.Status)
	require.Equal(t, v.Challenge, raised.Challenge)
	require.Equal(t, uint64(275), raised.DisplayedShield)
	require.Equal(t, uint64(225), raised.WorkRange)
	require.Equal(t, raised, workEvents(t, ctx)[1].Job)
	require.Greater(t, raised.FirstLegalHeight, v.FirstLegalHeight)
	require.Equal(t, "shield_changed", workEvents(t, ctx)[1].Action)
	cc = k.NewCurrentContext(ctx)
	p = cc.GetPlanet(planet.Id)
	p.PlanetaryShieldDecrement(250)
	p.SetLocationListStart("9-3")
	cc.CommitAll()
	promoted := read("9-3")
	require.NotEqual(t, v.Challenge, promoted.Challenge)
	require.Equal(t, v.StartHeight, promoted.StartHeight)
	require.Equal(t, "eligible", promoted.Status)
	require.Equal(t, promoted, workEvents(t, ctx)[4].Job)
	require.Equal(t, "promoted", workEvents(t, ctx)[4].Action)
	cc = k.NewCurrentContext(ctx)
	cc.GetPlanet(planet.Id).SetLocationListStart("")
	cc.CommitAll()
	after, _ := k.GetPlanet(ctx, planet.Id)
	require.Nil(t, after.RaidOpening)
	cc = k.NewCurrentContext(ctx)
	cc.GetPlanet(planet.Id).SetLocationListStart("9-3")
	cc.CommitAll()
	next := read("9-3")
	require.Equal(t, uint64(130), next.StartHeight)
	require.NotEqual(t, promoted.Challenge, next.Challenge)
}

func TestBuildWorkRejectsMismatchedOpening(t *testing.T) {
	k, ms, wrapped := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(wrapped).WithBlockHeight(100)
	player := testAppendPlayer(k, ctx, types.Player{Creator: "builder", PrimaryAddress: "builder"})
	k.SetGridAttribute(ctx, "2-"+player.Id, 1000000)
	k.SetStructType(ctx, types.StructType{Id: 14, BuildDifficulty: 10})
	s := testAppendStruct(k, ctx, types.Struct{Owner: player.Id, Type: 14, BuildOpening: &types.WorkOpening{StartHeight: 1, Header: make([]byte, 32)}})
	k.SetStructAttribute(ctx, "2-"+s.Id, 2)
	view, err := k.BuildWork(ctx, &types.QueryBuildWorkRequest{StructId: s.Id})
	require.NoError(t, err)
	require.Equal(t, "invalid", view.Status)
	require.Empty(t, view.Challenge)
	nonce, proof := testTimedProof(t, s.BuildChallenge(ctx.ChainID()))
	_, err = ms.StructBuildComplete(ctx, &types.MsgStructBuildComplete{StructId: s.Id, Creator: player.Creator, Proof: proof, Nonce: nonce})
	require.ErrorIs(t, err, types.ErrWorkFailure)
	require.ErrorContains(t, err, "no_open_job")

	// A sound proof sent before the gate is refused for its timing, and the same
	// proof is accepted once the job opens far enough. A wrong one never is.
	k.SetStructAttribute(ctx, "2-"+s.Id, 1)
	opened := ctx.WithBlockHeight(2)
	view, err = k.BuildWork(opened, &types.QueryBuildWorkRequest{StructId: s.Id})
	require.NoError(t, err)
	require.Equal(t, "waiting", view.Status)
	msg := &types.MsgStructBuildComplete{StructId: s.Id, Creator: player.Creator, Proof: proof, Nonce: nonce}
	_, err = ms.StructBuildComplete(opened, msg)
	require.ErrorIs(t, err, types.ErrWorkFailure)
	require.ErrorContains(t, err, fmt.Sprintf("not_open until height %d", view.FirstLegalHeight))
	wrong := *msg
	wrong.Proof = strings.Repeat("0", 64)
	_, err = ms.StructBuildComplete(ctx, &wrong)
	require.ErrorIs(t, err, types.ErrWorkFailure)
	require.ErrorContains(t, err, "proof_rejected")
	_, err = ms.StructBuildComplete(ctx, msg)
	require.NoError(t, err)
}

func TestRaidWorkDoesNotProvisionMissingDefenderFleet(t *testing.T) {
	k, _, wrapped := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(wrapped).WithChainID("raid-test").WithBlockHeight(100)
	owner := testAppendPlayer(k, ctx, types.Player{FleetId: "9-1"})
	planet := testAppendPlanet(k, ctx, types.Planet{Owner: owner.Id, LocationListStart: "9-2",
		RaidOpening: &types.WorkOpening{StartHeight: 1, Header: make([]byte, 32)}})
	owner.PlanetId = planet.Id
	k.SetPlayer(ctx, owner)
	k.SetPlanetAttribute(ctx, "10-"+planet.Id, 1)
	k.SetFleet(ctx, types.Fleet{Id: "9-2", Owner: "1-2", LocationId: planet.Id, LocationType: types.ObjectType_planet, Status: types.FleetStatus_away})
	// A provisioning lookup would give the defender a powered Command Ship.
	k.SetStructType(ctx, types.CreateStructTypeGenesis()[0])
	k.SetGridAttribute(ctx, "2-"+owner.Id, 1000000)
	_, found := k.GetFleet(ctx, owner.FleetId)
	require.False(t, found)
	count, fleets, ships := k.GetStructCount(ctx), k.GetAllFleet(ctx), k.GetAllStruct(ctx)
	v, err := k.RaidWork(ctx, &types.QueryRaidWorkRequest{FleetId: "9-2"})
	require.NoError(t, err)
	require.Equal(t, count, k.GetStructCount(ctx))
	require.Equal(t, fleets, k.GetAllFleet(ctx))
	require.Equal(t, ships, k.GetAllStruct(ctx))
	require.Equal(t, "eligible", v.Status)
	require.Len(t, v.Challenge, 32)
}

// Shield and range are visible before a breach. The job itself is not.
func TestRaidWorkPreviewsShieldWhileClosed(t *testing.T) {
	k, _, wrapped := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(wrapped).WithBlockHeight(100)
	owner := testAppendPlayer(k, ctx, types.Player{})
	planet := testAppendPlanet(k, ctx, types.Planet{Owner: owner.Id, LocationListStart: "9-2", LocationListLast: "9-3", LocationListCount: 2})
	owner.PlanetId = planet.Id
	command := testAppendStruct(k, ctx, types.Struct{Owner: owner.Id, Type: types.CommandStructTypeId})
	k.SetStructAttribute(ctx, "1-"+command.Id, uint64(types.StructStateMaterialized|types.StructStateBuilt|types.StructStateOnline))
	home := types.Fleet{Id: "9-" + strings.TrimPrefix(owner.Id, "1-"), Owner: owner.Id, CommandStruct: command.Id, LocationId: planet.Id, LocationType: types.ObjectType_planet, Status: types.FleetStatus_onStation}
	owner.FleetId = home.Id
	k.SetPlayer(ctx, owner)
	k.SetFleet(ctx, home)
	k.SetPlanetAttribute(ctx, "0-"+planet.Id, 225)
	for _, fleet := range []types.Fleet{{Id: "9-2", LocationListBackward: "9-3"}, {Id: "9-3", LocationListForward: "9-2"}} {
		fleet.LocationId, fleet.LocationType, fleet.Status = planet.Id, types.ObjectType_planet, types.FleetStatus_away
		k.SetFleet(ctx, fleet)
	}
	for id, status := range map[string]string{"9-2": "closed", "9-3": "queued"} {
		v, err := k.RaidWork(ctx, &types.QueryRaidWorkRequest{FleetId: id})
		require.NoError(t, err)
		require.Equal(t, status, v.Status, id)
		require.Equal(t, uint64(225), v.DisplayedShield, id)
		require.Equal(t, types.RaidRange(225), v.WorkRange, id)
		require.Empty(t, v.Challenge, id)
		require.Zero(t, v.FirstLegalHeight, id)
		require.Zero(t, v.Work, id)
	}
}

// Use the same state and a discarded transaction cache for every iteration.
// This covers handler checks and events, excluding ante and consensus.
func BenchmarkBuildWorkHandler(b *testing.B) {
	k, ms, wrapped := setupMsgServer(b)
	ctx := sdk.UnwrapSDKContext(wrapped).WithBlockHeight(11)
	player := testAppendPlayer(k, ctx, types.Player{Creator: "builder", PrimaryAddress: "builder"})
	k.SetGridAttribute(ctx, "2-"+player.Id, 1000000)
	k.SetStructType(ctx, types.StructType{Id: 14, Category: types.ObjectType_planet, BuildDifficulty: 10})
	s := testAppendStruct(k, ctx, types.Struct{Owner: player.Id, Type: 14, BuildOpening: &types.WorkOpening{StartHeight: 1, Header: make([]byte, 32)}})
	k.SetStructAttribute(ctx, "2-"+s.Id, 1)
	nonce, proof := testTimedProof(b, s.BuildChallenge(ctx.ChainID()))
	msg := types.MsgStructBuildComplete{StructId: s.Id, Creator: player.Creator, Proof: proof, Nonce: nonce}
	for _, tc := range []struct {
		name   string
		height int64
		accept bool
	}{{"accepted", 11, true}, {"before_opening", 8, false}} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				tx, _ := ctx.WithBlockHeight(tc.height).CacheContext()
				_, err := ms.StructBuildComplete(tx, &msg)
				if (err == nil) != tc.accept {
					b.Fatalf("unexpected handler result %v", err)
				}
			}
		})
	}
}

func TestTimedWorkOversizeRejectedBeforeSignerLookup(t *testing.T) {
	_, ms, ctx := setupMsgServer(t)
	for _, tc := range []struct{ proof, nonce string }{
		{strings.Repeat("a", 65), "1"},
		{strings.Repeat("0", 64), strings.Repeat("1", 21)},
	} {
		_, err := ms.StructBuildComplete(ctx, &types.MsgStructBuildComplete{
			StructId: "5-1", Proof: tc.proof, Nonce: tc.nonce,
		})
		require.ErrorContains(t, err, "proof_rejected")
		_, err = ms.PlanetRaidComplete(ctx, &types.MsgPlanetRaidComplete{
			FleetId: "9-1", Proof: tc.proof, Nonce: tc.nonce,
		})
		require.ErrorContains(t, err, "proof_rejected")
	}
}
