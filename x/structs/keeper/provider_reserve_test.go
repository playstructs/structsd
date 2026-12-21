package keeper_test

import (
	"math/big"
	"math/rand"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keeperlib "structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestReserveCheckpointTiming(t *testing.T) {
	for _, frequent := range []bool{false, true} {
		f := setupTeardownFixture(t, 1, "0.1", "0")
		f.provider.RateCapacity = 1000
		_, err := f.k.SetProvider(f.ctx, f.provider)
		require.NoError(t, err)
		a, _ := f.openAgreement(t, 1000, 100)
		for i := 0; i < 100; i++ {
			advanceBlocks(f, 1)
			if frequent {
				cc := f.k.NewCurrentContext(f.ctx)
				require.NoError(t, cc.GetProvider(f.provider.Id).Checkpoint())
				cc.CommitAll()
			}
		}
		cc := f.k.NewCurrentContext(f.ctx)
		cc.AgreementExpirations()
		cc.CommitAll()
		f.requireSettledOnce(t, a)
		require.Equal(t, int64(100), f.balance(f.earningsAcc).Int64())
		require.True(t, f.balance(f.collateralAcc).IsZero())
	}
}

// Nineteen unit-blocks buy one whole block at ten units. Cancelling the
// remaining nine costs three coins after rounding up the 25% fee.
func TestReservePricingResize(t *testing.T) {
	f := pricedProvider(t, 1)
	a, _ := f.openAgreement(t, 1000, 20)
	advanceBlocks(f, 1)
	_, err := f.ms.AgreementCapacityIncrease(f.ctx, &types.MsgAgreementCapacityIncrease{Creator: f.consumer.Creator, AgreementId: a.Id, CapacityIncrease: 9000})
	require.NoError(t, err)
	require.Equal(t, int64(6), f.balance(f.consumerAcc).Int64())
	require.Equal(t, int64(4), f.balance(f.earningsAcc).Int64())
	require.NoError(t, f.k.AuditProviderReserves(sdk.UnwrapSDKContext(f.ctx), false))
	advanceBlocks(f, 1)
	cc := f.k.NewCurrentContext(f.ctx)
	cc.AgreementExpirations()
	cc.CommitAll()
	require.Equal(t, int64(14), f.balance(f.earningsAcc).Int64())
	require.True(t, f.balance(f.collateralAcc).IsZero())
}

func TestReserveResizeRefundPrecedesCancellationFee(t *testing.T) {
	f := pricedProvider(t, 1)
	a, _ := f.openAgreement(t, 1000, 19)
	// Ten units discard nine coins. The pool can cover the three-coin
	// fee alone but cannot return the six owed to the consumer.
	require.NoError(t, f.k.BankKeeper().SendCoins(f.ctx, f.collateralAcc, f.ownerAcc, sdk.NewCoins(sdk.NewInt64Coin(teardownDenom, 16))))
	cc := f.k.NewCurrentContext(f.ctx)
	agreement := cc.GetAgreement(a.Id)
	provider := agreement.GetProvider()
	before := provider.GetProvider()
	require.ErrorContains(t, agreement.CapacityIncrease(9000), "collateral payout of 6")
	require.Equal(t, before, provider.GetProvider(), "the fee must not even become pending")
	require.Equal(t, a, agreement.GetAgreement())
	require.Equal(t, a.Capacity, provider.GetAgreementLoad())
	require.Equal(t, int64(3), f.balance(f.collateralAcc).Int64())
	require.True(t, f.balance(f.earningsAcc).IsZero())
	require.True(t, f.balance(f.consumerAcc).IsZero())
}

func TestReserveConsumerPenalty(t *testing.T) {
	for _, n := range []int{1, 4} {
		f := pricedProvider(t, 1)
		for i := 0; i < n; i++ {
			a, _ := f.openAgreement(t, 4000/uint64(n), 1)
			_, err := f.ms.AgreementClose(f.ctx, &types.MsgAgreementClose{Creator: f.consumer.Creator, AgreementId: a.Id})
			require.NoError(t, err)
		}
		require.Equal(t, int64(n), f.balance(f.earningsAcc).Int64())
		require.Equal(t, int64(4-n), f.balance(f.consumerAcc).Int64())
		require.True(t, f.balance(f.collateralAcc).IsZero())
	}
}

func TestReserveGenesisQuote(t *testing.T) {
	gs := types.DefaultGenesis()
	huge := sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 255))
	p := types.Provider{Id: "10-1", Index: 1, Rate: sdk.NewCoin("ualpha", huge), RateCapacity: 100, CapacityMinimum: 100, CapacityMaximum: 1000, DurationMinimum: 1, DurationMaximum: 100, ProviderCancellationPenalty: sdkmath.LegacyZeroDec(), ConsumerCancellationPenalty: sdkmath.LegacyZeroDec()}
	gs.ProviderList = []types.Provider{p}
	gs.AgreementList = []types.Agreement{{Id: "11-1", ProviderId: p.Id, Capacity: 100, StartBlock: 1, EndBlock: 3}}
	_, err := p.Quote(100, 2)
	require.ErrorContains(t, err, "collateral_overflow")
	require.ErrorContains(t, gs.Validate(), "collateral_overflow")
}

// Compare the keeper with an integer model that never calls the pricing
// helpers. All deposits, elapsed service, refunds and collateral must reconcile.
func TestReserveNormalSettlement(t *testing.T) {
	type contract struct {
		id                    string
		units, total, elapsed int64
	}
	rng := rand.New(rand.NewSource(120))
	count := map[int]int{}
	var checks int
	for i, pc := range []int64{0, 1, 10, 25, 33, 50, 67, 75, 99, 100} {
		rate := []int64{1, 3, 7}[i%3]
		f := setupTeardownFixture(t, rate, "0", "0.25")
		f.provider.ProviderCancellationPenalty = sdkmath.LegacyNewDecWithPrec(pc, 2)
		unit := int64([]int{1, 7, 100, 1000}[i%4])
		f.provider.RateCapacity = uint64(unit)
		_, err := f.k.SetProvider(f.ctx, f.provider)
		require.NoError(t, err)
		var active []contract
		var total int64
		for step := 0; step < 500; step++ {
			op := rng.Intn(7)
			if len(active) == 0 {
				op = 0
			}
			if op == 0 && len(active) > 6 {
				op = 1
			}
			count[op]++
			idx := 0
			if len(active) > 0 {
				idx = rng.Intn(len(active))
			}
			switch op {
			case 0:
				n, d := int64(rng.Intn(6)+1), int64(rng.Intn(30)+1)
				row, _ := f.openAgreement(t, uint64(n*unit), uint64(d))
				active = append(active, contract{row.Id, n, d, 0})
				total += n * d * rate
			case 1:
				advanceBlocks(f, 1)
				cc := f.k.NewCurrentContext(f.ctx)
				cc.AgreementExpirations()
				cc.CommitAll()
				keep := active[:0]
				for _, c := range active {
					c.elapsed++
					if c.elapsed < c.total {
						keep = append(keep, c)
					}
				}
				active = keep
			case 2:
				c := &active[idx]
				if c.total > 999995 {
					continue
				}
				f.fund(t, f.consumerAcc, c.units*5*rate)
				total += c.units * 5 * rate
				_, err := f.ms.AgreementDurationIncrease(f.ctx, &types.MsgAgreementDurationIncrease{Creator: f.consumer.Creator, AgreementId: c.id, DurationIncrease: 5})
				require.NoError(t, err)
				c.total += 5
			case 3:
				c := &active[idx]
				n := int64(rng.Intn(9) + 1)
				blocks := (c.total - c.elapsed) * c.units / n
				if n == c.units || blocks == 0 || blocks > 1000000 {
					continue
				}
				before := f.balance(f.consumerAcc).Int64()
				if n > c.units {
					err = increaseCapacity(f, c.id, uint64((n-c.units)*unit))
				} else {
					err = decreaseCapacity(f, c.id, uint64((c.units-n)*unit))
				}
				require.NoError(t, err)
				cancelled := ((c.total-c.elapsed)*c.units - blocks*n) * rate
				refund := cancelled - (cancelled+3)/4
				require.Equal(t, refund, f.balance(f.consumerAcc).Int64()-before)
				c.units, c.total, c.elapsed = n, blocks, 0
			case 4, 5:
				c := active[idx]
				cc := f.k.NewCurrentContext(f.ctx)
				before := f.balance(f.consumerAcc).Int64()
				remaining := (c.total - c.elapsed) * c.units * rate
				refund := remaining - (remaining+3)/4
				if op == 4 {
					err = cc.GetAgreement(c.id).PrematureCloseByConsumer()
				} else {
					err = cc.GetAgreement(c.id).PrematureCloseByProvider()
					refund = remaining + c.elapsed*c.units*rate*pc/100
				}
				require.NoError(t, err)
				cc.CommitAll()
				require.Equal(t, refund, f.balance(f.consumerAcc).Int64()-before)
				active = append(active[:idx], active[idx+1:]...)
			case 6:
				cc := f.k.NewCurrentContext(f.ctx)
				require.NoError(t, cc.GetProvider(f.provider.Id).Checkpoint())
				cc.CommitAll()
			}
			var owed, load, hundredths int64
			ctx := sdk.UnwrapSDKContext(f.ctx)
			provider := f.k.NewCurrentContext(f.ctx).GetProvider(f.provider.Id)
			unbilled := ctx.BlockHeight() - int64(provider.GetCheckpointBlock())
			for _, c := range active {
				owed += (c.total-c.elapsed)*c.units*rate + c.elapsed*c.units*rate*pc/100
				load += unit * c.units
				served := c.elapsed - unbilled
				require.GreaterOrEqual(t, served, int64(0))
				hundredths += ((c.total-served)*100 + pc*served) * c.units * rate
			}
			require.Equal(t, load, int64(f.agreementLoad()))
			require.Equal(t, owed, f.k.ProviderCollateralObligation(f.ctx, f.provider).Int64())
			require.Equal(t, (hundredths+99)/100, f.balance(f.collateralAcc).Int64())
			require.Empty(t, provider.GetProvider().PendingEarnings)
			require.Equal(t, total, f.balance(f.collateralAcc).Int64()+f.balance(f.earningsAcc).Int64()+f.balance(f.consumerAcc).Int64())
			_, bad := keeperlib.ProviderCollateralSolvencyInvariant(f.k)(sdk.UnwrapSDKContext(f.ctx))
			require.False(t, bad)
			checks++
		}
	}
	require.Greater(t, checks, 4500)
	t.Logf("verified after %d transitions, generated %v", checks, count)
}

func TestReserveShortfallCannotUseNewPrincipal(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	f.openAgreement(t, 1, 20)
	// Simulate a legacy deficit after admission. Five coins will be earned,
	// but only two are available above the fifteen still owed to the consumer.
	coins := sdk.NewCoins(sdk.NewInt64Coin(teardownDenom, 3))
	require.NoError(t, f.k.BankKeeper().SendCoins(f.ctx, f.collateralAcc, f.consumerAcc, coins))
	advanceBlocks(f, 5)
	f.openAgreement(t, 1, 20)
	check := func(held, paid int64, pending string) {
		t.Helper()
		p, found := f.k.GetProvider(f.ctx, f.provider.Id)
		require.True(t, found)
		require.Equal(t, "35.000000000000000000", p.CollateralReserve)
		require.Equal(t, pending, p.PendingEarnings)
		require.Equal(t, held, f.balance(f.collateralAcc).Int64())
		require.Equal(t, paid, f.balance(f.earningsAcc).Int64())
	}
	check(35, 2, "3")
	require.ErrorContains(t, f.k.AuditProviderReserves(sdk.UnwrapSDKContext(f.ctx), false), "deficit 3")
	f.fund(t, f.collateralAcc, 10)
	for i := 0; i < 2; i++ {
		cc := f.k.NewCurrentContext(f.ctx)
		require.NoError(t, cc.GetProvider(f.provider.Id).Checkpoint())
		cc.CommitAll()
		check(42, 5, "")
	}
	require.NoError(t, f.k.AuditProviderReserves(sdk.UnwrapSDKContext(f.ctx), false))
	for i := 0; i < 20; i++ {
		advanceBlocks(f, 1)
		cc := f.k.NewCurrentContext(f.ctx)
		cc.AgreementExpirations()
		cc.CommitAll()
	}
	require.Equal(t, int64(40), f.balance(f.earningsAcc).Int64())
	require.Equal(t, int64(7), f.balance(f.collateralAcc).Int64(), "unrelated excess stays in collateral")
}

func TestReserveRetirementAllowsNaturalExpiry(t *testing.T) {
	f := pricedProvider(t, 1)
	f.openAgreement(t, 1000, 4)
	f.openAgreement(t, 2000, 4)
	msg := &types.MsgProviderDelete{Creator: f.ownerAcc.String(), ProviderId: f.provider.Id, BatchSize: 1}
	_, err := f.ms.ProviderDelete(f.ctx, msg)
	require.NoError(t, err)
	remaining := f.k.GetAllAgreementByProviderIndex(f.ctx, f.provider.Id)
	require.Len(t, remaining, 1)
	a := remaining[0]
	require.ErrorContains(t, decreaseCapacity(f, a.Id, 1000), "provider_closing")
	advanceBlocks(f, 4)
	cc := f.k.NewCurrentContext(f.ctx)
	cc.AgreementExpirations()
	cc.CommitAll()
	require.Zero(t, f.agreementLoad())
	require.Equal(t, int64(8), f.balance(f.earningsAcc).Int64())
	require.True(t, f.balance(f.collateralAcc).IsZero())
	require.NoError(t, f.k.AuditProviderReserves(sdk.UnwrapSDKContext(f.ctx), false))
	_, err = f.ms.ProviderDelete(f.ctx, msg)
	require.NoError(t, err)
	_, ok := f.k.GetProvider(f.ctx, f.provider.Id)
	require.False(t, ok)
}

// legacyLedger returns a provider to its pre-v0.24.0 shape: no stored reserve.
func legacyLedger(t *testing.T, f *teardownFixture) {
	t.Helper()
	p, found := f.k.GetProvider(f.ctx, f.provider.Id)
	require.True(t, found)
	p.CollateralReserve = ""
	_, err := f.k.SetProvider(f.ctx, p)
	require.NoError(t, err)
}

// Before v0.21.0 an agreement started the block after the checkpoint that
// opened it. A provider that has not checkpointed since must still convert,
// and the ledger must stay exact through the next checkpoint and expiry.
func TestReserveMigrationPricesLegacyLateStart(t *testing.T) {
	for _, tc := range []struct {
		penalty, reserve string
		earned, left     int64
	}{
		{"0", "40.000000000000000000", 40, 0},
		{"0.5", "39.000000000000000000", 39, 1},
	} {
		f := setupTeardownFixture(t, 2, tc.penalty, "0")
		a, _ := f.openAgreement(t, 1, 20)
		a.StartBlock++
		f.k.SetAgreement(f.ctx, a)
		legacyLedger(t, f)
		advanceBlocks(f, 5)
		ctx := sdk.UnwrapSDKContext(f.ctx)

		f.k.MigrateProviderReserves(ctx)
		p, _ := f.k.GetProvider(f.ctx, f.provider.Id)
		require.Equal(t, tc.reserve, p.CollateralReserve)
		require.NoError(t, f.k.AuditProviderReserves(ctx, false))
		cc := f.k.NewCurrentContext(f.ctx)
		require.NoError(t, cc.GetProvider(f.provider.Id).Checkpoint())
		require.NoError(t, cc.CommitAll())
		require.NoError(t, f.k.AuditProviderReserves(sdk.UnwrapSDKContext(f.ctx), false))

		advanceBlocks(f, int64(a.EndBlock)-sdk.UnwrapSDKContext(f.ctx).BlockHeight())
		cc = f.k.NewCurrentContext(f.ctx)
		cc.AgreementExpirations()
		require.NoError(t, cc.CommitAll())
		f.requireSettledOnce(t, a)
		p, _ = f.k.GetProvider(f.ctx, f.provider.Id)
		require.Empty(t, p.CollateralReserve)
		require.Equal(t, tc.earned, f.balance(f.earningsAcc).Int64())
		require.Equal(t, tc.left, f.balance(f.collateralAcc).Int64())
	}
}

// An upgrade handler's error halts the chain. A provider whose rows cannot be
// priced is set aside with its whole pool reserved for consumers.
func TestReserveMigrationSetsAsideUnpricedProvider(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	f.openAgreement(t, 1, 20)
	legacyLedger(t, f)
	ctx := sdk.UnwrapSDKContext(f.ctx)
	f.k.SetGridAttribute(ctx, keeperlib.GetGridAttributeIDByObjectId(types.GridAttributeType_checkpointBlock, f.provider.Id), uint64(ctx.BlockHeight()+1))
	require.ErrorContains(t, f.k.AuditProviderReserves(ctx, true), "checkpoint after current height")

	f.k.MigrateProviderReserves(ctx)
	p, found := f.k.GetProvider(f.ctx, f.provider.Id)
	require.True(t, found)
	require.Equal(t, "20.000000000000000000", p.CollateralReserve)
	require.Equal(t, uint64(1), p.PricingUnit())
	require.Equal(t, int64(20), f.balance(f.collateralAcc).Int64())
	require.True(t, p.ReserveSetAside, "the set-aside state is visible on the provider")
	require.ErrorContains(t, f.k.AuditProviderReserves(ctx, false), "checkpoint after current height")
	require.NoError(t, f.k.AuditProviderReserves(ctx, true), "an export of this state must import")

	// Settling its last agreement makes the ledger exact again.
	_, err := f.ms.ProviderDelete(f.ctx, &types.MsgProviderDelete{Creator: f.ownerAcc.String(), ProviderId: f.provider.Id})
	require.NoError(t, err)
	_, found = f.k.GetProvider(f.ctx, f.provider.Id)
	require.False(t, found)
	require.True(t, f.balance(f.collateralAcc).IsZero())
}

// A reserve that drifted above what its agreements need, here by three coins
// donated and reserved, clears to the provider when the last agreement ends,
// so the provider can still be deleted.
func TestReserveRemainderClearsWithLastAgreement(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	a, _ := f.openAgreement(t, 1, 5)
	f.fund(t, f.collateralAcc, 3)
	p, _ := f.k.GetProvider(f.ctx, f.provider.Id)
	p.CollateralReserve = "8.000000000000000000"
	_, err := f.k.SetProvider(f.ctx, p)
	require.NoError(t, err)

	advanceBlocks(f, 5)
	cc := f.k.NewCurrentContext(f.ctx)
	cc.AgreementExpirations()
	require.NoError(t, cc.CommitAll())
	f.requireSettledOnce(t, a)
	p, _ = f.k.GetProvider(f.ctx, f.provider.Id)
	require.Empty(t, p.CollateralReserve)
	require.Equal(t, int64(8), f.balance(f.earningsAcc).Int64())
	require.True(t, f.balance(f.collateralAcc).IsZero())
	_, err = f.ms.ProviderDelete(f.ctx, &types.MsgProviderDelete{Creator: f.ownerAcc.String(), ProviderId: f.provider.Id})
	require.NoError(t, err)
}

// A checkpoint moves only the collateral ledger, so it announces those fields
// rather than republishing the whole provider.
func TestReserveCheckpointEmitsLedgerEventOnly(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	f.openAgreement(t, 1, 20)
	advanceBlocks(f, 3)
	ctx := sdk.UnwrapSDKContext(f.ctx).WithEventManager(sdk.NewEventManager())
	cc := f.k.NewCurrentContext(ctx)
	require.NoError(t, cc.GetProvider(f.provider.Id).Checkpoint())
	require.NoError(t, cc.CommitAll())
	counts := map[string]int{}
	for _, event := range ctx.EventManager().Events() {
		counts[event.Type]++
	}
	require.Zero(t, counts["structs.structs.EventProvider"])
	require.Equal(t, 1, counts["structs.structs.EventProviderLedger"])
	p, _ := f.k.GetProvider(ctx, f.provider.Id)
	require.Equal(t, "17.000000000000000000", p.CollateralReserve, "the row is still written")
}

func TestReserveMigrationRetiresOnlyOverdueAgreements(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	overdue, _ := f.openAgreement(t, 1, 5)
	due, _ := f.openAgreement(t, 1, 10)
	live, _ := f.openAgreement(t, 1, 20)
	legacyLedger(t, f)
	advanceBlocks(f, 10)
	ctx := sdk.UnwrapSDKContext(f.ctx)
	f.k.MigrateProviderReserves(ctx)
	f.requireSettledOnce(t, overdue)
	require.Equal(t, uint64(2), f.agreementLoad())
	require.ElementsMatch(t, []string{due.Id, live.Id}, f.k.GetAllAgreementIdByProviderIndex(ctx, f.provider.Id))
	require.True(t, f.balance(f.earningsAcc).IsZero())
	require.NoError(t, f.k.AuditProviderReserves(ctx, true))
	message, broken := keeperlib.AgreementExpiryLivenessInvariant(f.k)(ctx)
	require.False(t, broken, message)

	cc := f.k.NewCurrentContext(ctx)
	cc.AgreementExpirations()
	require.NoError(t, cc.CommitAll())
	f.requireSettledOnce(t, due)
	require.Equal(t, uint64(1), f.agreementLoad())
	require.True(t, f.balance(f.earningsAcc).IsZero())
	cc = f.k.NewCurrentContext(ctx)
	require.NoError(t, cc.GetAgreement(live.Id).PrematureCloseByProvider())
	require.NoError(t, cc.CommitAll())
	require.Equal(t, "10", f.balance(f.consumerAcc).String())
	require.Equal(t, "25", f.balance(f.earningsAcc).String())
	require.NoError(t, f.k.AuditProviderReserves(ctx, false))
}

func TestReserveAuditChecksIdleOfferBeforeFirstDeposit(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	ctx := sdk.UnwrapSDKContext(f.ctx)
	p, ok := f.k.GetProvider(ctx, f.provider.Id)
	require.True(t, ok)
	require.NoError(t, f.k.AuditProviderReserves(ctx, false))
	p.Owner = "1-999999"
	_, err := f.k.SetProvider(ctx, p)
	require.NoError(t, err)
	require.ErrorContains(t, f.k.AuditProviderReserves(ctx, false), p.Owner)
	f.k.MigrateProviderReserves(ctx)
	p, _ = f.k.GetProvider(ctx, p.Id)
	require.True(t, p.ReserveSetAside)
	require.NoError(t, f.k.AuditProviderReserves(ctx, true))
	require.ErrorContains(t, f.k.AuditProviderReserves(ctx, false), p.Owner)
}

func TestReserveAuditChecksSetAsideAgainstPrimaryRows(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	a, _ := f.openAgreement(t, 1, 20)
	ctx := sdk.UnwrapSDKContext(f.ctx)
	p := markReserveSetAside(t, f)
	check := func(want string) {
		t.Helper()
		message, broken := keeperlib.ProviderCollateralSolvencyInvariant(f.k)(ctx)
		require.True(t, broken)
		require.Contains(t, message, want)
	}
	check("reserve set aside")
	load := keeperlib.GetGridAttributeIDByObjectId(types.GridAttributeType_load, p.Id)
	f.k.SetGridAttribute(ctx, load, 2)
	check("inconsistent load")
	f.k.SetGridAttribute(ctx, load, 1)
	require.NoError(t, f.k.RemoveAgreementProviderIndex(ctx, p.Id, a.Id))
	check("missing provider index")
	require.NoError(t, f.k.SetAgreementProviderIndex(ctx, p.Id, a.Id))
	p.CollateralReserve = "19.000000000000000000"
	_, err := f.k.SetProvider(ctx, p)
	require.NoError(t, err)
	check("reserve mismatch")
	require.NoError(t, f.k.BankKeeper().SendCoins(ctx, f.collateralAcc, f.consumerAcc, sdk.NewCoins(sdk.NewInt64Coin(teardownDenom, 1))))
	// The pool now covers the stored ledger exactly. The true claim is higher.
	check("deficit 1")
	require.NoError(t, f.k.AuditProviderReserves(ctx, true))
}

func TestReserveMigrationRepairsMissingExpiryAndIgnoresOldWindow(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	a, _ := f.openAgreement(t, 1, 20)
	legacyLedger(t, f)
	ctx := sdk.UnwrapSDKContext(f.ctx)
	require.NoError(t, f.k.RemoveAgreementExpirationIndex(ctx, a.EndBlock, a.Id))
	require.NoError(t, f.k.SetAgreementExpirationIndex(ctx, a.EndBlock-1, a.Id))
	check := keeperlib.AgreementExpiryLivenessInvariant(f.k)
	message, broken := check(ctx)
	require.True(t, broken)
	require.Contains(t, message, "missing expiration")
	f.k.MigrateProviderReserves(ctx)
	message, broken = check(ctx)
	require.False(t, broken, message)

	cc := f.k.NewCurrentContext(ctx.WithBlockHeight(int64(a.EndBlock - 1)))
	cc.AgreementExpirations()
	require.NoError(t, cc.CommitAll())
	require.Empty(t, f.k.GetAllAgreementIdByExpirationIndex(ctx, a.EndBlock-1))
	require.Equal(t, "20", f.balance(f.collateralAcc).String())
	require.Equal(t, []string{a.Id}, f.k.GetAllAgreementIdByExpirationIndex(ctx, a.EndBlock))
	cc = f.k.NewCurrentContext(ctx.WithBlockHeight(int64(a.EndBlock)))
	cc.AgreementExpirations()
	require.NoError(t, cc.CommitAll())
	f.requireSettledOnce(t, a)
	require.Equal(t, "20", f.balance(f.earningsAcc).String())
}

func TestReserveMigrationDeficitRequiresExactFunding(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	a, _ := f.openAgreement(t, 1, 20)
	legacyLedger(t, f)
	ctx := sdk.UnwrapSDKContext(f.ctx)
	require.NoError(t, f.k.BankKeeper().SendCoins(ctx, f.collateralAcc, f.ownerAcc, sdk.NewCoins(sdk.NewInt64Coin(teardownDenom, 1))))
	f.k.MigrateProviderReserves(ctx)
	closeAgreement := func() error {
		_, err := f.ms.AgreementClose(ctx, &types.MsgAgreementClose{Creator: f.consumer.Creator, AgreementId: a.Id})
		return err
	}
	require.ErrorContains(t, closeAgreement(), "invalid_reserve")
	require.True(t, f.balance(f.consumerAcc).IsZero())
	require.Equal(t, "19", f.balance(f.collateralAcc).String())
	f.fund(t, f.collateralAcc, 4)
	require.NoError(t, closeAgreement())
	require.Equal(t, "20", f.balance(f.consumerAcc).String())
	require.Equal(t, "3", f.balance(f.collateralAcc).String())
	require.True(t, f.balance(f.earningsAcc).IsZero())
	require.NoError(t, f.k.AuditProviderReserves(ctx, false))
}
