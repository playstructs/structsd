package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keeperlib "structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestMsgStructBuildComplete(t *testing.T) {
	k, ms, ctx := setupMsgServer(t)
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	sdkCtx = sdkCtx.WithBlockHeight(1_000_000_000)
	wctx := sdk.WrapSDKContext(sdkCtx)

	player := types.Player{
		Creator:        "cosmos1creator",
		PrimaryAddress: "cosmos1creator",
	}
	player = testAppendPlayer(k, sdkCtx, player)

	capacityAttrId := keeperlib.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, player.Id)
	k.SetGridAttribute(sdkCtx, capacityAttrId, uint64(100000))

	structType := types.StructType{
		Id:              1,
		Type:            "Test Build",
		Category:        types.ObjectType_planet,
		BuildDraw:       100,
		PassiveDraw:     50,
		BuildDifficulty: 2,
	}
	k.SetStructType(sdkCtx, structType)

	structObj := types.Struct{
		BuildOpening: &types.WorkOpening{StartHeight: 1, Header: sdkCtx.HeaderHash()},
		Creator:      player.Creator,
		Owner:        player.Id,
		Type:         structType.Id,
	}
	structObj = testAppendStruct(k, sdkCtx, structObj)

	blockStartAttrId := keeperlib.GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartBuild, structObj.Id)
	k.SetStructAttribute(sdkCtx, blockStartAttrId, uint64(1))

	t.Run("valid build complete", func(t *testing.T) {
		nonce, proof := testTimedProof(t, structObj.BuildChallenge(sdkCtx.ChainID()))

		resp, err := ms.StructBuildComplete(wctx, &types.MsgStructBuildComplete{
			Creator:  player.Creator,
			StructId: structObj.Id,
			Nonce:    nonce,
			Proof:    proof,
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Nil(t, resp.Struct.BuildOpening)
		require.Zero(t, k.GetStructAttribute(sdkCtx, blockStartAttrId))
		require.Equal(t, "completed", workEvents(t, sdkCtx)[0].Action)
		var detail *types.EventHashSuccessDetail
		for _, event := range sdkCtx.EventManager().ABCIEvents() {
			if event.Type == "structs.structs.EventHashSuccess" {
				parsed, err := sdk.ParseTypedEvent(event)
				require.NoError(t, err)
				detail = parsed.(*types.EventHashSuccess).EventHashSuccessDetail
			}
		}
		require.Equal(t, &types.EventHashSuccessDetail{CallerAddress: player.Creator, Category: "build", ObjectId: structObj.Id,
			Difficulty: 1, ProofVersion: 1, RequiredBits: 4, Work: 16, Limit: ^uint64(0) >> 4}, detail)
	})

	t.Run("struct not found", func(t *testing.T) {
		_, err := ms.StructBuildComplete(wctx, &types.MsgStructBuildComplete{
			Creator:  player.Creator,
			StructId: "invalid-struct",
			Nonce:    "test-nonce",
			Proof:    "test-proof",
		})
		require.Error(t, err)
	})

	t.Run("struct already built", func(t *testing.T) {
		_, err := ms.StructBuildComplete(wctx, &types.MsgStructBuildComplete{
			Creator:  player.Creator,
			StructId: structObj.Id,
			Nonce:    "test-nonce",
			Proof:    "test-proof",
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "built")
	})

	t.Run("no play permissions", func(t *testing.T) {
		_, err := ms.StructBuildComplete(wctx, &types.MsgStructBuildComplete{
			Creator:  "cosmos1noperms",
			StructId: structObj.Id,
			Nonce:    "test-nonce",
			Proof:    "test-proof",
		})
		require.Error(t, err)
	})
}
