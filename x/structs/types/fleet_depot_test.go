package types_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"structs/x/structs/types"
)

func TestFleetDepotIdentityAndWork(t *testing.T) {
	for _, kind := range []types.ObjectType{0, 1, 5, 9, 10, 11, types.ObjectType_fleetDepot} {
		for _, suffix := range []string{"42", "18446744073709551615"} {
			id := fmt.Sprintf("%d-%s", kind, suffix)
			require.True(t, types.IsCanonicalObjectID(id, kind), id)
			require.False(t, types.IsCanonicalObjectID(id, kind+1))
		}
	}
	for _, id := range []string{"0-42", "012-42", "12-042", "12-0", "12-+42", "12-4-2", "12-18446744073709551616", "12-", "12- 42"} {
		require.False(t, types.IsCanonicalObjectID(id, types.ObjectType_fleetDepot))
		_, err := types.DepotGuild(id)
		require.Error(t, err)
	}
	d, err := types.VaultAddress("12-18446744073709551615")
	require.NoError(t, err)
	g, err := types.VaultAddress("0-18446744073709551615")
	require.NoError(t, err)
	require.NotEqual(t, d, g)
	_, _, err = types.ParseAssetOwnerID("12-42")
	require.Error(t, err)
	var total uint64
	var n int
	for _, s := range types.CreateStructTypeGenesis() {
		var work uint64
		switch s.Type {
		case "Tank", "Pursuit Fighter", "Starfighter":
			work = 600000000
		case "Mobile Artillery", "Frigate", "SAM Launcher", "Stealth Bomber", "Submersible", "High Altitude Interceptor":
			work = 1200000000
		case "Cruiser", "Destroyer", "Battleship":
			work = 2400000000
		}
		require.Equal(t, work, types.DepotWork(s.Id), s.Type)
		if work > 0 {
			n++
			total += 4 * s.PassiveDraw
		}
	}
	require.Equal(t, 12, n)
	require.Equal(t, uint64(4720000), total)
	require.Zero(t, types.DepotWork(math.MaxUint64))
}

func TestFleetDepotGenesisGuards(t *testing.T) {
	fixture := func() *types.GenesisState {
		g := types.DefaultGenesis()
		g.GuildList = []types.Guild{{Id: "0-42"}}
		g.FleetDepotList = []types.FleetDepot{types.NewFleetDepot("0-42")}
		g.VaultOwnerList = []string{"12-42"}
		return g
	}
	require.NoError(t, fixture().ValidateDepots())
	for _, bad := range []func(*types.GenesisState){
		func(g *types.GenesisState) { g.VaultOwnerList = nil },
		func(g *types.GenesisState) { g.FleetDepotList = nil },
		func(g *types.GenesisState) { g.FleetDepotList[0].Listings[1].TypeId = 2 },
		func(g *types.GenesisState) { g.FleetDepotList[0].SubstationId = "4-1" },
		func(g *types.GenesisState) { g.FleetDepotList = append(g.FleetDepotList, g.FleetDepotList...) },
		func(g *types.GenesisState) {
			g.StructAttributeList = []*types.StructAttributeRecord{{AttributeId: "1-5-2", Value: 384}}
		},
		func(g *types.GenesisState) {
			g.StructAttributeList = []*types.StructAttributeRecord{{AttributeId: "1-5-2", Value: 135}}
		},
		func(g *types.GenesisState) {
			g.PermissionList = []*types.PermissionRecord{{PermissionId: "5-9@1-1", Value: 1}}
		},
		func(g *types.GenesisState) {
			g.GuildRankPermissionList = []*types.GuildRankPermissionRecord{{ObjectId: "5-9", GuildId: "0-42", Rank: 5, Permissions: 16}}
		},
		func(g *types.GenesisState) {
			g.GuildRankPermissionList = []*types.GuildRankPermissionRecord{{ObjectId: "12-42", GuildId: "0-1", Rank: 5, Permissions: 16}}
		},
	} {
		g := fixture()
		bad(g)
		require.Error(t, g.ValidateDepots())
	}
}

func TestSkippedFleetDepotGenesisGuards(t *testing.T) {
	fixture := func() *types.GenesisState {
		g := types.DefaultGenesis()
		g.GuildList = []types.Guild{{Id: "0-1"}, {Id: "0-2"}}
		g.FleetDepotList = []types.FleetDepot{types.NewFleetDepot("0-1")}
		g.VaultOwnerList = []string{"12-1"}
		g.SkippedFleetDepotGuilds = []string{"0-2"}
		return g
	}
	require.NoError(t, fixture().ValidateDepots())
	for _, bad := range []func(*types.GenesisState){
		func(g *types.GenesisState) { g.SkippedFleetDepotGuilds = nil },
		func(g *types.GenesisState) { g.SkippedFleetDepotGuilds = []string{"0-2", "0-2"} },
		func(g *types.GenesisState) { g.SkippedFleetDepotGuilds = []string{"0-1"} },
		func(g *types.GenesisState) { g.SkippedFleetDepotGuilds = []string{"0-3"} },
		func(g *types.GenesisState) { g.SkippedFleetDepotGuilds = []string{"0-02"} },
		func(g *types.GenesisState) { g.VaultOwnerList = append(g.VaultOwnerList, "12-2") },
		func(g *types.GenesisState) { g.FleetDepotList, g.VaultOwnerList = nil, nil },
		func(g *types.GenesisState) {
			g.PermissionList = []*types.PermissionRecord{{PermissionId: "12-2@1-1", Value: 1}}
		},
		func(g *types.GenesisState) {
			g.GuildRankPermissionList = []*types.GuildRankPermissionRecord{{ObjectId: "12-2", GuildId: "0-2", Rank: 1, Permissions: uint64(types.PermTokenTransfer)}}
		},
	} {
		g := fixture()
		bad(g)
		require.Error(t, g.ValidateDepots())
	}
}
