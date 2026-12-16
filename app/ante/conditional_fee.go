package ante

import (
	"context"

	feegrantkeeper "cosmossdk.io/x/feegrant/keeper"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
)

// ConditionalFeeDecorator skips fee deduction for free Structs transactions
// and delegates to the SDK's DeductFeeDecorator for everything else.
type ConditionalFeeDecorator struct {
	inner sdk.AnteDecorator
}

func NewConditionalFeeDecorator(
	ak authkeeper.AccountKeeper,
	bk bankkeeper.Keeper,
	fk feegrantkeeper.Keeper,
) ConditionalFeeDecorator {
	return ConditionalFeeDecorator{
		inner: ante.NewDeductFeeDecorator(ak, bk, protectedFeeGrants{
			keeper: fk, gov: ak.GetModuleAddress(govtypes.ModuleName),
		}, nil),
	}
}

func (d ConditionalFeeDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if IsFreeTx(ctx) {
		return next(ctx, tx, simulate)
	}

	return d.inner.AnteHandle(ctx, tx, simulate, next)
}

// A fee allowance issued before the upgrade must not spend proposal deposits.
type protectedFeeGrants struct {
	keeper ante.FeegrantKeeper
	gov    sdk.AccAddress
}

func (g protectedFeeGrants) UseGrantedFees(ctx context.Context, granter, grantee sdk.AccAddress, fee sdk.Coins, msgs []sdk.Msg) error {
	if g.gov.Equals(granter) {
		return sdkerrors.ErrUnauthorized.Wrap("governance deposits cannot pay transaction fees")
	}
	return g.keeper.UseGrantedFees(ctx, granter, grantee, fee, msgs)
}
