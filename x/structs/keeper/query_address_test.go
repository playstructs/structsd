package keeper_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	keepertest "structs/testutil/keeper"
	keeperlib "structs/x/structs/keeper"
	"structs/x/structs/types"
)

// GetObjectID returns a formatted object ID string
func GetObjectID(objectType types.ObjectType, index uint64) string {
	return fmt.Sprintf("%d-%d", objectType, index)
}

func TestAddressQuery(t *testing.T) {
	keeper, ctx := keepertest.StructsKeeper(t)

	// Test nil request
	_, err := keeper.Address(ctx, nil)
	require.Error(t, err)

	// Test non-existent address
	req := &types.QueryGetAddressRequest{
		Address: "structs1qmhyqk",
	}
	resp, err := keeper.Address(ctx, req)
	require.NoError(t, err)
	require.Equal(t, req.Address, resp.Address)
	require.Equal(t, uint64(0), resp.Permissions)
	require.Empty(t, resp.PlayerId, "an unassociated address must not report player 1-0")

	// Test existing address
	testAddress := "structs1qmhyqk"
	testPlayerIndex := uint64(42)
	keeper.SetPlayerIndexForAddress(ctx, testAddress, testPlayerIndex)

	req = &types.QueryGetAddressRequest{
		Address: testAddress,
	}
	resp, err = keeper.Address(ctx, req)
	require.NoError(t, err)
	require.Equal(t, testAddress, resp.Address)
	require.Equal(t, GetObjectID(types.ObjectType_player, testPlayerIndex), resp.PlayerId)

	// Revoke clears the index; the query must again report no player, not 1-0.
	keeper.RevokePlayerIndexForAddress(ctx, testAddress, testPlayerIndex)
	resp, err = keeper.Address(ctx, req)
	require.NoError(t, err)
	require.Empty(t, resp.PlayerId)
}

func TestAddressAllQuery(t *testing.T) {
	keeper, ctx := keepertest.StructsKeeper(t)

	// Test nil request
	_, err := keeper.AddressAll(ctx, nil)
	require.Error(t, err)

	// Add multiple addresses
	addresses := []string{
		"structs1qmhyqk",
		"structs2t23sqk",
		"structs32hhlqk",
	}

	for _, addr := range addresses {
		keeper.SetPlayerIndexForAddress(ctx, addr, uint64(1))
	}

	// Test pagination
	req := &types.QueryAllAddressRequest{
		Pagination: &query.PageRequest{
			Limit: 2,
		},
	}
	resp, err := keeper.AddressAll(ctx, req)
	require.NoError(t, err)
	require.Len(t, resp.Address, 2)
	require.NotNil(t, resp.Pagination)

	// Test without pagination
	req = &types.QueryAllAddressRequest{}
	resp, err = keeper.AddressAll(ctx, req)
	require.NoError(t, err)
	require.Len(t, resp.Address, len(addresses))
}

func TestAddressAllByPlayerQuery(t *testing.T) {
	keeper, ctx := keepertest.StructsKeeper(t)

	// Test nil request
	_, err := keeper.AddressAllByPlayer(ctx, nil)
	require.Error(t, err)

	// Add addresses for different players
	player1Addresses := []string{
		"structs1qmhyqk",
		"structs2t23sqk",
	}
	player2Addresses := []string{
		"structs32hhlqk",
		"structs4k9lqk",
	}

	// Set addresses for player 1
	for _, addr := range player1Addresses {
		keeper.SetPlayerIndexForAddress(ctx, addr, uint64(1))
	}

	// Set addresses for player 2
	for _, addr := range player2Addresses {
		keeper.SetPlayerIndexForAddress(ctx, addr, uint64(2))
	}

	// Test query for player 1
	player1Id := GetObjectID(types.ObjectType_player, 1)
	req := &types.QueryAllAddressByPlayerRequest{
		PlayerId: player1Id,
		Pagination: &query.PageRequest{
			Limit: 10,
		},
	}
	resp, err := keeper.AddressAllByPlayer(ctx, req)
	require.NoError(t, err)
	require.Len(t, resp.Address, len(player1Addresses))
	for _, addr := range resp.Address {
		require.Equal(t, player1Id, addr.PlayerId)
	}

	// Test query for player 2
	player2Id := GetObjectID(types.ObjectType_player, 2)
	req = &types.QueryAllAddressByPlayerRequest{
		PlayerId: player2Id,
		Pagination: &query.PageRequest{
			Limit: 10,
		},
	}
	resp, err = keeper.AddressAllByPlayer(ctx, req)
	require.NoError(t, err)
	require.Len(t, resp.Address, len(player2Addresses))
	for _, addr := range resp.Address {
		require.Equal(t, player2Id, addr.PlayerId)
	}

	// Test query for non-existent player
	req = &types.QueryAllAddressByPlayerRequest{
		PlayerId: "player-999",
		Pagination: &query.PageRequest{
			Limit: 10,
		},
	}
	resp, err = keeper.AddressAllByPlayer(ctx, req)
	require.NoError(t, err)
	require.Len(t, resp.Address, 0)
}

func TestAddressAllByPlayerPaginatesOnlyOwnedAddresses(t *testing.T) {
	k, ctx := keepertest.StructsKeeper(t)
	// Spread three addresses over fifteen default pages of the global index.
	all := make([]string, 15*types.QueryPageLimitDefault)
	for i := range all {
		all[i] = sdk.AccAddress(fmt.Sprintf("%020d", i)).String()
	}
	sort.Strings(all)
	owned := []string{all[0], all[len(all)/2], all[len(all)-1]}
	for _, address := range all {
		owner := uint64(10)
		if address == owned[0] || address == owned[1] || address == owned[2] {
			owner = 1
		}
		require.NoError(t, k.SetPlayerIndexForAddress(ctx, address, owner))
	}
	k.SetPermissionsByBytes(ctx, keeperlib.GetAddressPermissionIDBytes(owned[1]), types.PermPlay)
	check := func(player string, page *query.PageRequest, next string, want ...string) {
		t.Helper()
		// Enough for three associations and permissions, but not a global scan.
		queryCtx := ctx.WithGasMeter(storetypes.NewGasMeter(50_000))
		resp, err := k.AddressAllByPlayer(queryCtx, &types.QueryAllAddressByPlayerRequest{PlayerId: player, Pagination: page})
		require.NoError(t, err)
		require.Len(t, resp.Address, len(want))
		require.Equal(t, next, string(resp.Pagination.NextKey))
		require.Zero(t, resp.Pagination.Total)
		for i, address := range want {
			expected := &types.QueryAddressResponse{Address: address, PlayerId: player}
			if address == owned[1] {
				expected.Permissions = uint64(types.PermPlay)
			}
			require.Equal(t, expected, resp.Address[i])
		}
	}
	check("1-1", nil, "", owned...)
	check("1-1", &query.PageRequest{Limit: 2, CountTotal: true}, owned[2], owned[0], owned[1])
	check("1-1", &query.PageRequest{Limit: 2, Key: []byte(owned[2])}, "", owned[2])
	check("1-1", &query.PageRequest{Limit: 1, Offset: 1}, owned[2], owned[1])
	check("1-1", &query.PageRequest{Limit: 1, Reverse: true}, owned[1], owned[2])
	check("1-1", &query.PageRequest{Limit: 2, Reverse: true, Key: []byte(owned[1])}, "", owned[1], owned[0])
	for _, id := range []string{"1-99", "1-01", "0-1", "1-0", "", "1-1/"} {
		check(id, nil, "")
	}
	_, err := k.AddressAllByPlayer(ctx, &types.QueryAllAddressByPlayerRequest{
		PlayerId: "1-1", Pagination: &query.PageRequest{Offset: types.QueryPageLimitMaximum + 1},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = k.AddressAllByPlayer(ctx, &types.QueryAllAddressByPlayerRequest{PlayerId: strings.Repeat("-", 257)})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	k.RevokePlayerIndexForAddress(ctx, owned[0], 1)
	require.NoError(t, k.SetPlayerIndexForAddress(ctx, owned[1], 2))
	check("1-1", nil, "", owned[2])
	check("1-2", nil, "", owned[1])
}
