// Package ibcpolicy shares the circuit policy between governance and state import.
package ibcpolicy

import (
	"context"
	"fmt"

	circuitkeeper "cosmossdk.io/x/circuit/keeper"
	circuittypes "cosmossdk.io/x/circuit/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	transfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
)

// Never pause acknowledgements, timeouts or client updates needed for refunds.
var pausableMessages = [...]string{
	sdk.MsgTypeURL(&transfer.MsgTransfer{}),
	sdk.MsgTypeURL(&channel.MsgRecvPacket{}),
}

func Pausable(url string) bool {
	for _, allowed := range pausableMessages {
		if url == allowed {
			return true
		}
	}
	return false
}

func ValidateCircuit(g circuittypes.GenesisState) error {
	if len(g.AccountPermissions) != 0 {
		return fmt.Errorf("circuit permissions must be empty: only governance can pause IBC")
	}
	for _, url := range g.DisabledTypeUrls {
		if !Pausable(url) {
			return fmt.Errorf("invalid circuit pause: %s", url)
		}
	}
	return nil
}

// MigrateCircuit runs inside the upgrade cache. Keep only the two pauses
// governance can undo, without accumulating a list of all legacy keys.
func MigrateCircuit(ctx context.Context, k *circuitkeeper.Keeper) error {
	if k == nil {
		return fmt.Errorf("missing circuit keeper")
	}
	if err := k.Permissions.Clear(ctx, nil); err != nil {
		return err
	}
	var keep []string
	for _, url := range pausableMessages {
		disabled, err := k.DisableList.Has(ctx, url)
		if err != nil {
			return err
		}
		if disabled {
			keep = append(keep, url)
		}
	}
	if err := k.DisableList.Clear(ctx, nil); err != nil {
		return err
	}
	for _, url := range keep {
		if err := k.DisableList.Set(ctx, url); err != nil {
			return err
		}
	}
	return nil
}
