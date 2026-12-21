package app

import (
	"context"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	transfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
)

// transferBank is installed only on x/transfer. ICS-20 calls this gate on the
// local coin before either escrow or burn, including for delegated transfers.
// TokenFromCoin has already resolved the trace for any ibc/<hash> voucher.
// Receiving, refunding and domestic sends do not pass through this gate.
type transferBank struct {
	transfer.BankKeeper
}

func (b transferBank) IsSendEnabledCoins(ctx context.Context, coins ...sdk.Coin) error {
	for _, coin := range coins {
		if coin.Denom == "ualpha" {
			continue
		}
		hash, ok := strings.CutPrefix(coin.Denom, "ibc/")
		if !ok || len(hash) != 64 {
			return sdkerrors.ErrUnauthorized.Wrap("only ualpha and IBC vouchers may leave Structs")
		}
		if _, err := transfer.ParseHexHash(hash); err != nil {
			return err
		}
	}
	return b.BankKeeper.IsSendEnabledCoins(ctx, coins...)
}

// The vault handler calls x/transfer directly, so preserve the circuit check
// normally performed by the SDK message router for MsgTransfer.
func (app *App) transferFromVault(ctx context.Context, msg *transfer.MsgTransfer) (*transfer.MsgTransferResponse, error) {
	allowed, err := app.CircuitBreakerKeeper.IsAllowed(ctx, sdk.MsgTypeURL(msg))
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, sdkerrors.ErrUnauthorized.Wrap("IBC transfers disabled by circuit breaker")
	}
	return app.TransferKeeper.Transfer(ctx, msg)
}
