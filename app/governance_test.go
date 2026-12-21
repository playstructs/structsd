package app_test

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"cosmossdk.io/x/feegrant"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	"github.com/cosmos/cosmos-sdk/x/gov"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	legacyparams "github.com/cosmos/cosmos-sdk/x/params/types/proposal"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/app/ante"
	"structs/x/structs/types"
)

func govUpgrade(authority string, height int64) *upgradetypes.MsgSoftwareUpgrade {
	return &upgradetypes.MsgSoftwareUpgrade{Authority: authority, Plan: upgradetypes.Plan{Name: "v0.25.0", Height: height}}
}

func TestGovernanceLifecycle(t *testing.T) {
	require.Equal(t, int64(100000), app.MinimumUpgradeLeadBlocks)
	for _, tc := range []struct {
		name      string
		expedited bool
		want      v1.ProposalStatus
	}{
		{"signal", false, v1.StatusPassed},
		{"legacy text", false, v1.StatusPassed},
		{"upgrade", false, v1.StatusPassed},
		{"expedited upgrade", true, v1.StatusPassed},
		{"cancel", true, v1.StatusPassed},
		{"too close at tally", false, v1.StatusFailed},
		{"pending parameter change", false, v1.StatusFailed},
		{"pending mixed", true, v1.StatusFailed},
		{"pending legacy", false, v1.StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ctx := setupJailGateApp(t)
			k := a.GovKeeper
			require.IsType(t, app.GovernanceRouter{}, k.Router())
			authority := k.GetAuthority()
			params, err := k.Params.Get(ctx)
			require.NoError(t, err)
			deposit := sdk.Coins(params.MinDeposit)
			if tc.expedited {
				deposit = sdk.Coins(params.ExpeditedMinDeposit)
			}
			proposer := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
			fundRedelegationAccount(t, a, ctx, proposer, deposit)
			id, err := k.ProposalID.Peek(ctx)
			require.NoError(t, err)
			tallyHeight := ctx.BlockHeight() + 10
			target := tallyHeight + app.MinimumUpgradeLeadBlocks
			var actions []sdk.Msg
			switch tc.name {
			case "upgrade", "expedited upgrade":
				actions = []sdk.Msg{govUpgrade(authority, target)}
			case "too close at tally":
				actions = []sdk.Msg{govUpgrade(authority, target-1)}
			case "cancel":
				require.NoError(t, a.UpgradeKeeper.ScheduleUpgrade(ctx, govUpgrade(authority, target).Plan))
				actions = []sdk.Msg{&upgradetypes.MsgCancelUpgrade{Authority: authority}}
			}
			var submit sdk.Msg
			if tc.name == "legacy text" {
				submit, err = v1beta1.NewMsgSubmitProposal(v1beta1.NewTextProposal("Signal", "Community opinion"), deposit, proposer)
			} else {
				submit, err = v1.NewMsgSubmitProposal(actions, deposit, proposer.String(), "ipfs://signal", "Title", "Summary", tc.expedited)
			}
			require.NoError(t, err)
			_, err = a.MsgServiceRouter().Handler(submit)(ctx, submit)
			require.NoError(t, err)
			p, err := k.Proposals.Get(ctx, id)
			require.NoError(t, err)
			require.Equal(t, v1.StatusVotingPeriod, p.Status)
			require.Equal(t, tc.expedited, p.Expedited)
			require.True(t, a.BankKeeper.GetAllBalances(ctx, proposer).IsZero())

			// Recreate pre-upgrade queue contents without going through the new
			// admission check. Retain the real voting queue, deposit and votes.
			changed := params
			changed.Quorum = "0.6"
			update := &v1.MsgUpdateParams{Authority: authority, Params: changed}
			var pending []sdk.Msg
			switch tc.name {
			case "pending parameter change":
				pending = []sdk.Msg{update}
			case "pending mixed":
				pending = []sdk.Msg{govUpgrade(authority, target), update}
			case "pending legacy":
				legacy, err := v1.NewLegacyContent(legacyGovernanceChange(), authority)
				require.NoError(t, err)
				pending = []sdk.Msg{legacy}
			}
			if pending != nil {
				replacement, err := v1.NewProposal(pending, id, ctx.BlockTime(), *p.DepositEndTime, "", "Title", "Summary", proposer, tc.expedited)
				require.NoError(t, err)
				p.Messages = replacement.Messages
				require.NoError(t, k.SetProposal(ctx, p))
			}
			validators, err := a.StakingKeeper.GetAllValidators(ctx)
			require.NoError(t, err)
			op, err := sdk.ValAddressFromBech32(validators[0].OperatorAddress)
			require.NoError(t, err)
			vote := v1.NewMsgVote(sdk.AccAddress(op), id, v1.OptionYes, "")
			_, err = a.MsgServiceRouter().Handler(vote)(ctx, vote)
			require.NoError(t, err)
			ctx = ctx.WithBlockTime(p.VotingEndTime.Add(time.Second)).WithBlockHeight(tallyHeight)
			require.NoError(t, gov.EndBlocker(ctx, k))
			p, err = k.Proposals.Get(ctx, id)
			require.NoError(t, err)
			require.Equal(t, tc.want, p.Status, p.FailedReason)
			if tc.want == v1.StatusFailed {
				if tc.name == "too close at tally" {
					require.Contains(t, p.FailedReason, "100000 blocks")
				} else {
					require.Contains(t, p.FailedReason, "only signaling")
				}
			}
			plan, err := a.UpgradeKeeper.GetUpgradePlan(ctx)
			if tc.name == "upgrade" || tc.name == "expedited upgrade" {
				require.NoError(t, err)
				require.Equal(t, target, plan.Height)
			} else {
				require.ErrorIs(t, err, upgradetypes.ErrNoUpgradePlanFound)
			}
			after, err := k.Params.Get(ctx)
			require.NoError(t, err)
			require.Equal(t, params, after)
			require.Equal(t, deposit, a.BankKeeper.GetAllBalances(ctx, proposer))
			deposits, err := k.GetDeposits(ctx, id)
			require.NoError(t, err)
			require.Empty(t, deposits)
		})
	}
}

func legacyGovernanceChange() *legacyparams.ParameterChangeProposal {
	return legacyparams.NewParameterChangeProposal("Change", "Legacy parameters", []legacyparams.ParamChange{
		legacyparams.NewParamChange("bank", "DefaultSendEnabled", "false"),
	})
}

func TestGovernanceAdmission(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.GovKeeper
	params, err := k.Params.Get(ctx)
	require.NoError(t, err)
	authority := k.GetAuthority()
	proposer := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	deposit := sdk.Coins(params.ExpeditedMinDeposit)
	fundRedelegationAccount(t, a, ctx, proposer, deposit)
	first := ctx.BlockHeight() + app.MinimumUpgradeLeadBlocks
	change := &types.MsgUpdateParams{Authority: authority, Params: types.DefaultParams()}
	change.Params.ReactorStakeCapBps = 2500
	installed := govUpgrade(authority, first)
	installed.Plan.Name = "v0.24.0"
	grant, err := authz.NewMsgGrant(k.ModuleAccountAddress(), proposer, authz.NewGenericAuthorization(sdk.MsgTypeURL(change)), nil)
	require.NoError(t, err)
	exec := authz.NewMsgExec(k.ModuleAccountAddress(), []sdk.Msg{change})
	for _, tc := range []struct {
		name    string
		actions []sdk.Msg
		reason  string
	}{
		{"too soon", []sdk.Msg{govUpgrade(authority, first-1)}, "100000 blocks"},
		{"installed handler", []sdk.Msg{installed}, "already present"},
		{"grant", []sdk.Msg{grant}, "only signaling"},
		{"authz wrapper", []sdk.Msg{&exec}, "only signaling"},
		{"community pool", []sdk.Msg{&distrtypes.MsgCommunityPoolSpend{Authority: authority, Recipient: proposer.String(), Amount: deposit}}, "only signaling"},
		{"stake cap", []sdk.Msg{change}, "only signaling"},
		{"governance", []sdk.Msg{&v1.MsgUpdateParams{Authority: authority, Params: params}}, "only signaling"},
		{"mixed", []sdk.Msg{govUpgrade(authority, first), change}, "only signaling"},
		{"legacy", nil, "only signaling"},
		{"bank", []sdk.Msg{banktypes.NewMsgSend(k.ModuleAccountAddress(), proposer, deposit)}, "only signaling"},
		{"wrong authority", []sdk.Msg{govUpgrade(proposer.String(), first)}, "expected gov account as only signer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, expedited := range []bool{false, true} {
				branch, _ := ctx.CacheContext()
				var submit sdk.Msg
				if tc.actions == nil {
					if expedited {
						continue // Legacy submissions have no expedited flag.
					}
					submit, err = v1beta1.NewMsgSubmitProposal(legacyGovernanceChange(), deposit, proposer)
				} else {
					submit, err = v1.NewMsgSubmitProposal(tc.actions, deposit, proposer.String(), "", "Title", "Summary", expedited)
				}
				require.NoError(t, err)
				_, err = a.MsgServiceRouter().Handler(submit)(branch, submit)
				require.ErrorContains(t, err, tc.reason)
				require.Equal(t, deposit, a.BankKeeper.GetAllBalances(branch, proposer))
			}
		})
	}
}

// The submission hook runs after the SDK has allocated an ID and written the
// proposal. Verify rollback through the real transaction boundary.
func TestGovernanceSignedSubmission(t *testing.T) {
	for _, name := range []string{"upgrade", "mixed", "wrapped mixed"} {
		t.Run(name, func(t *testing.T) {
			mixed := name != "upgrade"
			a, ctx := setupReactorAppGenesis(t, 1, true)
			key := secp256k1.GenPrivKey()
			proposer := sdk.AccAddress(key.PubKey().Address())
			k := a.GovKeeper
			params, err := k.Params.Get(ctx)
			require.NoError(t, err)
			deposit := sdk.Coins(params.MinDeposit)
			fundRedelegationAccount(t, a, ctx, proposer, deposit)
			id, err := k.ProposalID.Peek(ctx)
			require.NoError(t, err)
			actions := []sdk.Msg{govUpgrade(k.GetAuthority(), 1+app.MinimumUpgradeLeadBlocks)}
			if mixed {
				actions = append(actions, &v1.MsgUpdateParams{Authority: k.GetAuthority(), Params: params})
			}
			submit, err := v1.NewMsgSubmitProposal(actions, deposit, proposer.String(), "", "Title", "Summary", false)
			require.NoError(t, err)
			var msg sdk.Msg = submit
			if name == "wrapped mixed" {
				exec := authz.NewMsgExec(proposer, []sdk.Msg{submit})
				msg = &exec
			}
			signer := a.AccountKeeper.GetAccount(ctx, proposer)
			config := authtx.NewTxConfig(a.AppCodec(), authtx.DefaultSignModes)
			tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), config, []sdk.Msg{msg}, nil, ante.DefaultFreeGasCap, jailGateChainID,
				[]uint64{signer.GetAccountNumber()}, []uint64{signer.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := config.TxEncoder()(tx)
			require.NoError(t, err)
			block, err := a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime(), Txs: [][]byte{wire}})
			require.NoError(t, err)
			result := block.TxResults[0]
			ctx = a.NewContext(false)
			next, err := k.ProposalID.Peek(ctx)
			require.NoError(t, err)
			exists, err := k.Proposals.Has(ctx, id)
			require.NoError(t, err)
			if mixed {
				require.NotZero(t, result.Code)
				require.Contains(t, result.Log, "only signaling")
				require.Equal(t, id, next)
				require.False(t, exists)
				require.Equal(t, deposit, a.BankKeeper.GetAllBalances(ctx, proposer))
			} else {
				require.Zero(t, result.Code, result.Log)
				require.Equal(t, id+1, next)
				require.True(t, exists)
				require.True(t, a.BankKeeper.GetAllBalances(ctx, proposer).IsZero())
			}
		})
	}
}

func TestGovernanceExistingGrants(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	escrow := a.GovKeeper.ModuleAccountAddress()
	user := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	grantee := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 10))
	fee := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))
	require.NoError(t, a.BankKeeper.MintCoins(ctx, types.ModuleName, coins))
	require.NoError(t, a.BankKeeper.SendCoinsFromModuleToModule(ctx, types.ModuleName, govtypes.ModuleName, coins))
	fundRedelegationAccount(t, a, ctx, user, coins)
	fundRedelegationAccount(t, a, ctx, grantee, fee)
	// Even a grant to schedule an otherwise valid upgrade cannot bypass voting.
	upgrade := govUpgrade(escrow.String(), ctx.BlockHeight()+app.MinimumUpgradeLeadBlocks)
	require.NoError(t, a.AuthzKeeper.SaveGrant(ctx, grantee, escrow, authz.NewGenericAuthorization(sdk.MsgTypeURL(upgrade)), nil))
	nested := authz.NewMsgExec(grantee, []sdk.Msg{upgrade})
	_, err := a.AuthzKeeper.DispatchActions(ctx, grantee, []sdk.Msg{&nested})
	require.ErrorContains(t, err, "governance authority cannot be delegated")
	_, err = a.UpgradeKeeper.GetUpgradePlan(ctx)
	require.ErrorIs(t, err, upgradetypes.ErrNoUpgradePlanFound)

	for _, granter := range []sdk.AccAddress{escrow, user} {
		send := banktypes.NewMsgSend(granter, grantee, fee)
		require.NoError(t, a.AuthzKeeper.SaveGrant(ctx, grantee, granter, authz.NewGenericAuthorization(sdk.MsgTypeURL(send)), nil))
		_, err := a.AuthzKeeper.DispatchActions(ctx, grantee, []sdk.Msg{send})
		if granter.Equals(escrow) {
			require.ErrorContains(t, err, "governance authority cannot be delegated")
		} else {
			require.NoError(t, err)
		}

		require.NoError(t, a.FeeGrantKeeper.GrantAllowance(ctx, granter, grantee, &feegrant.BasicAllowance{SpendLimit: coins}))
		builder := authtx.NewTxConfig(a.AppCodec(), authtx.DefaultSignModes).NewTxBuilder()
		require.NoError(t, builder.SetMsgs(banktypes.NewMsgSend(grantee, user, fee)))
		builder.SetFeeGranter(granter)
		builder.SetFeeAmount(fee)
		builder.SetGasLimit(200000)
		fees := ante.NewConditionalFeeDecorator(a.AccountKeeper, a.BankKeeper, a.FeeGrantKeeper)
		_, err = fees.AnteHandle(ctx, builder.GetTx(), false, func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil })
		if granter.Equals(escrow) {
			require.ErrorContains(t, err, "governance deposits cannot pay")
		} else {
			require.NoError(t, err)
		}
	}
	require.Equal(t, coins, a.BankKeeper.GetAllBalances(ctx, escrow))
	require.Equal(t, coins.Sub(fee...).Sub(fee...), a.BankKeeper.GetAllBalances(ctx, user))
}

func TestGovernanceRouteChecks(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.GovKeeper
	upgrade := govUpgrade(k.GetAuthority(), math.MaxInt64)
	route := k.Router().HandlerByTypeURL(sdk.MsgTypeURL(upgrade))
	_, err := route(ctx.WithBlockHeight(math.MaxInt64-1), upgrade)
	require.ErrorIs(t, err, govtypes.ErrInvalidProposalMsg)
	_, err = route(ctx, &upgradetypes.MsgCancelUpgrade{Authority: k.GetAuthority()})
	require.ErrorIs(t, err, govtypes.ErrUnroutableProposalMsg)
	_, err = route(ctx, &v1.MsgExecLegacyContent{Authority: k.GetAuthority()})
	require.ErrorIs(t, err, govtypes.ErrInvalidProposalMsg)
	_, err = k.Router().HandlerByTypeURL("/unknown.Action")(ctx, &v1.MsgUpdateParams{})
	require.ErrorIs(t, err, govtypes.ErrInvalidProposalMsg)
}
