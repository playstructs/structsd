package keeper

import (
	"fmt"

	"cosmossdk.io/store/prefix"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"

	"structs/x/structs/types"
)

func (k Keeper) alphaWindows(ctx sdk.Context) prefix.Store {
	return prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte(types.IbcAlphaWindowKeyPrefix))
}

// PrepareAlphaExport reads one channel row. The caller commits it only after
// SendPacket succeeds. SDK transaction caching rolls back later message failures.
// Neither refunds nor returns restore gross capacity.
func (k Keeper) PrepareAlphaExport(ctx sdk.Context, channel string, amount, limit uint64) (func(), error) {
	now := ctx.BlockTime().Unix()
	if now < 0 || amount == 0 {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("invalid Alpha export time or amount")
	}
	hour := now / 3600
	store := k.alphaWindows(ctx)
	key := []byte(channel)
	next := types.IbcAlphaWindow{ChannelId: channel, LatestHour: hour, Amounts: make([]uint64, types.AlphaWindowHours)}
	if raw := store.Get(key); raw != nil {
		var old types.IbcAlphaWindow
		if k.cdc.Unmarshal(raw, &old) != nil || old.ChannelId != channel || old.Validate() != nil || old.LatestHour > hour {
			return nil, sdkerrors.ErrInvalidRequest.Wrap("inconsistent Alpha export history")
		}
		if elapsed := hour - old.LatestHour; elapsed < types.AlphaWindowHours {
			copy(next.Amounts[elapsed:], old.Amounts)
		}
	}
	left := limit
	for _, prior := range next.Amounts {
		if prior > left {
			return nil, sdkerrors.ErrUnauthorized.Wrap("Alpha rolling export limit exceeded")
		}
		left -= prior
	}
	if amount > left {
		return nil, sdkerrors.ErrUnauthorized.Wrap("Alpha rolling export limit exceeded")
	}
	next.Amounts[0] += amount
	if err := next.Validate(); err != nil {
		return nil, err
	}
	return func() { store.Set(key, k.cdc.MustMarshal(&next)) }, nil
}

func (k Keeper) InitIbcAlphaWindows(ctx sdk.Context, gs types.GenesisState) error {
	if err := gs.ValidateIbcAlphaWindows(); err != nil {
		return err
	}
	store := k.alphaWindows(ctx)
	for _, w := range gs.IbcAlphaWindows {
		if !ctx.BlockTime().IsZero() && w.LatestHour > ctx.BlockTime().Unix()/3600 {
			return fmt.Errorf("IBC Alpha window ahead of genesis for %q", w.ChannelId)
		}
		store.Set([]byte(w.ChannelId), k.cdc.MustMarshal(&w))
	}
	return nil
}

func (k Keeper) ExportIbcAlphaWindows(ctx sdk.Context, gs *types.GenesisState) {
	it := k.alphaWindows(ctx).Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		var w types.IbcAlphaWindow
		k.cdc.MustUnmarshal(it.Value(), &w)
		if string(it.Key()) != w.ChannelId || w.Validate() != nil {
			panic("inconsistent Alpha export history")
		}
		gs.IbcAlphaWindows = append(gs.IbcAlphaWindows, w)
	}
}
