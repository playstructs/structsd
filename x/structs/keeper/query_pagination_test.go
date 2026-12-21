package keeper_test

import (
	"fmt"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/stretchr/testify/require"

	sdk "github.com/cosmos/cosmos-sdk/types"

	keepertest "structs/testutil/keeper"
	keeperlib "structs/x/structs/keeper"
	"structs/x/structs/types"
)

/* Regression suite for unbounded query pagination.
 *
 * The query endpoints take no authorization and passed req.Pagination straight
 * to query.Paginate. Limit is a uint64 and is not capped, so one request could
 * ask a node to decode and retain an entire collection; and a request with no
 * Limit switched CountTotal on, which walks the whole prefix after the page has
 * been collected - so capping the page alone would not have bounded the work.
 *
 * This bounds the node serving the query rather than consensus. Nothing here
 * touches chain state; what it protects is a node that exposes its query
 * endpoints, against the largest collection it happens to hold.
 */

type paginationFixture struct {
	k   keeperlib.Keeper
	ctx sdk.Context
}

// Interleave unrelated rows and use IDs that share a prefix. A limit of one
// must return a match on each page and stop immediately after the second.
func TestQueryPagination_ScopedIndexes(t *testing.T) {
	k, ctx := keepertest.StructsKeeper(t)
	for i, suffix := range []string{"10", "1", "10", "1", "10"} {
		id := fmt.Sprintf("6-%d", i)
		k.ImportAllocation(ctx, types.Allocation{Id: id, SourceObjectId: "3-" + suffix, DestinationId: "4-" + suffix})
		require.NoError(t, k.AppendAgreement(ctx, types.Agreement{Id: id, ProviderId: "7-" + suffix}))
		k.SetInfusion(ctx, types.Infusion{DestinationId: "3-" + suffix, Address: id})
	}
	for _, reverse := range []bool{false, true} {
		first, last := "6-1", "6-3"
		if reverse {
			first, last = last, first
		}
		for _, step := range []struct {
			key, want, next string
		}{{"", first, last}, {last, last, ""}} {
			page := &query.PageRequest{Limit: 1, Reverse: reverse, Key: []byte(step.key)}
			source, err := k.AllocationAllBySource(ctx, &types.QueryAllAllocationBySourceRequest{SourceId: "3-1", Pagination: page})
			require.NoError(t, err)
			require.Len(t, source.Allocation, 1)
			require.Equal(t, step.want, source.Allocation[0].Id)
			require.Equal(t, step.next, string(source.Pagination.NextKey))

			dest, err := k.AllocationAllByDestination(ctx, &types.QueryAllAllocationByDestinationRequest{DestinationId: "4-1", Pagination: page})
			require.NoError(t, err)
			require.Equal(t, source.Allocation, dest.Allocation)
			require.Equal(t, step.next, string(dest.Pagination.NextKey))

			agreements, err := k.AgreementAllByProvider(ctx, &types.QueryAllAgreementByProviderRequest{ProviderId: "7-1", Pagination: page})
			require.NoError(t, err)
			require.Len(t, agreements.Agreement, 1)
			require.Equal(t, step.want, agreements.Agreement[0].Id)
			require.Equal(t, step.next, string(agreements.Pagination.NextKey))

			infusions, err := k.InfusionAllByDestination(ctx, &types.QueryAllInfusionByDestinationRequest{DestinationId: "3-1", Pagination: page})
			require.NoError(t, err)
			require.Len(t, infusions.Infusion, 1)
			require.Equal(t, step.want, infusions.Infusion[0].Address)
			require.Equal(t, step.next, string(infusions.Pagination.NextKey))
		}
	}
}

func seedPlayers(t *testing.T, count int) (paginationFixture, []types.Player) {
	t.Helper()

	k, ctx := keepertest.StructsKeeper(t)
	players := make([]types.Player, 0, count)
	for i := 0; i < count; i++ {
		player := types.Player{Id: fmt.Sprintf("1-%d", i+1), Index: uint64(i + 1)}
		k.SetPlayer(ctx, player)
		players = append(players, player)
	}

	return paginationFixture{k: k, ctx: ctx}, players
}

func TestQueryPagination_FleetDepots(t *testing.T) {
	f, owners := seedPlayers(t, 1)
	const station = "4-1"
	f.k.SetSubstation(f.ctx, types.Substation{Id: station, Owner: owners[0].Id})
	guilds := make([]types.Guild, types.QueryPageLimitMaximum+2)
	depots := make([]types.FleetDepot, len(guilds))
	for i := range guilds {
		g := types.CreateEmptyGuild()
		g.Id, g.Index, g.Owner = fmt.Sprintf("0-%d", i+1), uint64(i+1), owners[0].Id
		f.k.SetGuild(f.ctx, g)
		guilds[i] = g
		depots[i] = types.NewFleetDepot(g.Id)
		if i != 0 { // Keep one unconnected depot in the global list only.
			depots[i].SubstationId = station
		}
	}
	require.NoError(t, f.k.InitFleetDepots(f.ctx, guilds, depots, false))

	for _, scope := range []string{"all", "by-substation"} {
		t.Run(scope, func(t *testing.T) {
			page := func(p *query.PageRequest) ([]types.FleetDepotView, *query.PageResponse) {
				t.Helper()
				if scope == "all" {
					r, err := f.k.FleetDepotAll(f.ctx, &types.QueryFleetDepotAllRequest{Pagination: p})
					require.NoError(t, err)
					return r.Depots, r.Pagination
				}
				r, err := f.k.FleetDepotsBySubstation(f.ctx, &types.QueryFleetDepotsBySubstationRequest{SubstationId: station, Pagination: p})
				require.NoError(t, err)
				return r.Depots, r.Pagination
			}
			defaults, _ := page(nil)
			require.Len(t, defaults, types.QueryPageLimitDefault)
			requested, _ := page(&query.PageRequest{Limit: 250})
			require.Len(t, requested, 250)

			first, paging := page(&query.PageRequest{Limit: types.QueryPageLimitMaximum + 1, CountTotal: true})
			require.Len(t, first, types.QueryPageLimitMaximum)
			require.Zero(t, paging.Total)
			require.NotEmpty(t, paging.NextKey)
			last, end := page(&query.PageRequest{Key: paging.NextKey})
			require.NotEmpty(t, last)
			require.Equal(t, string(paging.NextKey), last[0].Depot.Id)
			require.Empty(t, end.NextKey)
			want := len(depots)
			if scope == "by-substation" {
				want--
			}
			seen := make(map[string]bool, want)
			for _, view := range append(first, last...) {
				require.False(t, seen[view.Depot.Id], "repeated depot %s", view.Depot.Id)
				seen[view.Depot.Id] = true
			}
			require.Len(t, seen, want)
			require.Equal(t, scope == "all", seen[depots[0].Id])
		})
	}
}

// TestQueryPagination_LimitIsCapped is the direct regression: asking for
// everything must return a page, not everything.
func TestQueryPagination_LimitIsCapped(t *testing.T) {
	f, players := seedPlayers(t, types.QueryPageLimitMaximum+50)

	resp, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{
		Pagination: &query.PageRequest{Limit: ^uint64(0)},
	})
	require.NoError(t, err)
	require.Len(t, resp.Player, types.QueryPageLimitMaximum,
		"a request for the whole collection must be cut to the maximum page")
	require.Less(t, len(resp.Player), len(players))
	require.NotEmpty(t, resp.Pagination.NextKey, "and must hand back a way to continue")
}

// TestQueryPagination_CountTotalIsOff pins the half that actually bounds the
// work. A page can be small while CountTotal still scans the entire prefix.
func TestQueryPagination_CountTotalIsOff(t *testing.T) {
	f, _ := seedPlayers(t, 20)

	resp, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{
		Pagination: &query.PageRequest{Limit: 5, CountTotal: true},
	})
	require.NoError(t, err)
	require.Len(t, resp.Player, 5)
	require.Zero(t, resp.Pagination.Total,
		"CountTotal must be refused; it walks the whole prefix regardless of page size")
}

// A nil pagination must still be bounded, and must not turn CountTotal back on
// through the SDK's own defaults.
func TestQueryPagination_NilRequestIsBounded(t *testing.T) {
	f, _ := seedPlayers(t, types.QueryPageLimitDefault+25)

	resp, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Player, types.QueryPageLimitDefault)
	require.Zero(t, resp.Pagination.Total)
}

/* TestQueryPagination_WholeSetStaysReachable is the other half of the contract.
 * The cap bounds one response, not what a client can retrieve: following
 * next_key must still walk the entire collection, or the clamp would be data
 * loss rather than a bound.
 */
func TestQueryPagination_WholeSetStaysReachable(t *testing.T) {
	const total = 250
	f, _ := seedPlayers(t, total)

	seen := map[string]bool{}
	var next []byte
	for pages := 0; ; pages++ {
		require.Less(t, pages, 20, "pagination is not converging")

		resp, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{
			Pagination: &query.PageRequest{Key: next, Limit: 40},
		})
		require.NoError(t, err)
		for _, player := range resp.Player {
			seen[player.Id] = true
		}
		if len(resp.Pagination.NextKey) == 0 {
			break
		}
		next = resp.Pagination.NextKey
	}

	require.Len(t, seen, total, "every player must still be reachable by paging")
}

// A limit under the cap is honoured untouched, so the clamp cannot quietly
// change ordinary requests.
func TestQueryPagination_SmallLimitUnchanged(t *testing.T) {
	f, _ := seedPlayers(t, 50)

	resp, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{
		Pagination: &query.PageRequest{Limit: 7},
	})
	require.NoError(t, err)
	require.Len(t, resp.Player, 7)
}

func TestQueryPagination_ExcessiveOffsetRejected(t *testing.T) {
 f, _ := seedPlayers(t, 10)
 for _, offset := range []uint64{types.QueryPageLimitMaximum + 1, ^uint64(0)} {
  _, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{Pagination: &query.PageRequest{Offset: offset, Limit: 1}})
  require.ErrorContains(t, err, "use pagination key")
 }
 response, err := f.k.PlayerAll(f.ctx, &types.QueryAllPlayerRequest{Pagination: &query.PageRequest{Offset: 3, Limit: 2}})
 require.NoError(t, err)
 require.Len(t, response.Player, 2)
}
