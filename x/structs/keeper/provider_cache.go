package keeper

import (


	"structs/x/structs/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"cosmossdk.io/math"
    authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

type ProviderCache struct {
	ProviderId string
	CC         *CurrentContext

	Changed bool
	// LedgerChanged covers the collateral ledger fields alone, which every
	// checkpoint moves. Committed with a compact EventProviderLedger.
	LedgerChanged bool
	Deleted bool
    Recovery *types.ProviderRecovery
	Ready bool

	ProviderLoaded  bool
	Provider        types.Provider

	CheckpointBlockAttributeId  string
	AgreementLoadAttributeId    string
}

func (cache *ProviderCache) Commit() {
	if !cache.Changed && cache.LedgerChanged && !cache.Deleted {
        cache.CC.k.SetProviderLedger(cache.CC.ctx, cache.Provider)
	}
	if cache.Changed {
        cache.CC.k.logger.Info("Updating Provider From Cache", "providerId", cache.ProviderId)
        if cache.Deleted {
            cache.CC.k.RemoveProvider(cache.CC.ctx, cache.ProviderId)
            if cache.Recovery != nil {
                cache.CC.k.SetProviderRecovery(cache.CC.ctx, *cache.Recovery)
            }
        } else {
            cache.CC.k.SetProvider(cache.CC.ctx, cache.Provider)
        }
	}
    cache.Changed = false
    cache.LedgerChanged = false
}

func (cache *ProviderCache) IsChanged() bool {
	return cache.Changed || cache.LedgerChanged
}

func (cache *ProviderCache) ID() string {
	return cache.ProviderId
}



/* Separate Loading functions for each of the underlying containers */


// Load the Provider record
func (cache *ProviderCache) LoadProvider() (bool) {
	cache.Provider, cache.ProviderLoaded = cache.CC.k.GetProvider(cache.CC.ctx, cache.ProviderId)
    return cache.ProviderLoaded
}


// CheckProvider reports whether a provider actually exists at this cache's id.
//
// The other caches spell this the same way. It exists because the context getter
// that produced the cache reads nothing: see CurrentContext.GetExistingProvider.
func (cache *ProviderCache) CheckProvider() error {
	if !cache.ProviderLoaded {
		if !cache.LoadProvider() {
			return types.NewObjectNotFoundError("provider", cache.ProviderId)
		}
	}
	return nil
}


/* Getters
 * These will always perform a Load first on the appropriate data if it hasn't occurred yet.
 */


func (cache *ProviderCache) GetProvider() types.Provider { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider }
func (cache *ProviderCache) GetProviderId() string { return cache.ProviderId }

func (cache *ProviderCache) GetOwner() *PlayerCache {
    owner, err := cache.CC.GetExistingAssetOwner(cache.GetOwnerId())
    if err != nil {
        return nil
    }
    player, _ := owner.(*PlayerCache)
    return player
}

func (cache *ProviderCache) GetSubstation() *SubstationCache {
    return cache.CC.GetSubstation(cache.GetSubstationId())
}

func (cache *ProviderCache) GetOwnerId() string { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.Owner }
func (cache *ProviderCache) GetSubstationId() string { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.SubstationId }

func (cache *ProviderCache) GetRate() sdk.Coin { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.Rate }

func (cache *ProviderCache) GetAccessPolicy() types.ProviderAccessPolicy { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.AccessPolicy }

func (cache *ProviderCache) GetCapacityMinimum() uint64 { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.CapacityMinimum }
func (cache *ProviderCache) GetCapacityMaximum() uint64 { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.CapacityMaximum }
func (cache *ProviderCache) GetDurationMinimum() uint64 { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.DurationMinimum }
func (cache *ProviderCache) GetDurationMaximum() uint64 { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.DurationMaximum }

func (cache *ProviderCache) GetProviderCancellationPenalty() math.LegacyDec { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.ProviderCancellationPenalty }
func (cache *ProviderCache) GetConsumerCancellationPenalty() math.LegacyDec { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.ConsumerCancellationPenalty }

func (cache *ProviderCache) GetCreator() string { if !cache.ProviderLoaded { cache.LoadProvider() }; return cache.Provider.Creator }

func (cache *ProviderCache) GetAgreementLoad() uint64 {
    return cache.CC.GetGridAttribute(cache.AgreementLoadAttributeId)
}

func (cache *ProviderCache) GetCheckpointBlock() uint64 {
    return cache.CC.GetGridAttribute(cache.CheckpointBlockAttributeId)
}

// GetProviderCollateralPoolLocation is where consumers' agreement collateral is
// held. It is keyed only by provider, so every agreement of that provider shares
// the one account.
func GetProviderCollateralPoolLocation(providerId string) sdk.AccAddress { return authtypes.NewModuleAddress(types.ProviderCollateralPool + providerId) }

// GetProviderEarningsPoolLocation is where a provider's earned revenue lands
// once swept out of the collateral pool.
func GetProviderEarningsPoolLocation(providerId string) sdk.AccAddress { return authtypes.NewModuleAddress(types.ProviderEarningsPool + providerId) }

func (cache *ProviderCache) GetCollateralPoolLocation() sdk.AccAddress { return GetProviderCollateralPoolLocation(cache.GetProviderId()) }
func (cache *ProviderCache) GetEarningsPoolLocation() sdk.AccAddress { return GetProviderEarningsPoolLocation(cache.GetProviderId()) }

func (cache *ProviderCache) setReserve(value math.LegacyDec) {
    encoded := types.ReserveString(value)
    if cache.Provider.CollateralReserve != encoded {
        cache.Provider.CollateralReserve = encoded
        cache.LedgerChanged = true
    }
}

// Protect new principal before any checkpoint can use the deposit.
func (cache *ProviderCache) reserveDeposit(amount math.Int) error {
    reserve, pending, err := cache.GetProvider().Accounting()
    if err != nil { return err }
    next, err := types.AddReserve(reserve, math.LegacyNewDecFromInt(amount))
    if err != nil { return err }
    if _, err := next.Ceil().TruncateInt().SafeAdd(pending); err != nil { return err }
    cache.setReserve(next)
    return nil
}

// The difference of ceilings telescopes across all checkpoints and holdback
// releases. The last fraction clears on final settlement, without treating
// donations as revenue. Keep the path constant-time even in the EndBlocker.
func (cache *ProviderCache) releaseRevenue(value math.LegacyDec, agreementID string) {
    // A legacy reserve is the whole pool. Only exact consumer payments may
    // reduce it until the last agreement has been removed.
    p := cache.GetProvider()
    if p.ReserveSetAside { return }
    reserve, _, err := p.Accounting()
    if err != nil || value.IsNegative() || reserve.LT(value) {
        cache.CC.k.logger.Error("Invalid provider reserve", "providerId", cache.ID(), "agreementId", agreementID)
        return
    }
    next := reserve.Sub(value)
    cache.setReserve(next)
    released := reserve.Ceil().TruncateInt().Sub(next.Ceil().TruncateInt())
    cache.SweepRevenue(cache.GetEarningsPoolLocation(), released, agreementID)
}

// SweepRevenue moves provider revenue out of the collateral pool, clamped to
// what remains above the full reserve. Retry unpaid amounts even in the same block.
//
// Consumer collateral has first claim on the shared pool; provider revenue is
// subordinate. A shortfall is reported rather than returned because block-hook
// settlement must continue.
func (cache *ProviderCache) SweepRevenue(destination sdk.AccAddress, amount math.Int, agreementId string) {
    p := cache.GetProvider()
    if p.ReserveSetAside { return }
    reserve, pending, err := p.Accounting()
    if err != nil {
        cache.CC.k.logger.Error("Invalid provider ledger", "providerId", cache.ID(), "error", err)
        return
    }
    amount = amount.Add(pending)
    if !amount.IsPositive() {
        return
    }

    denom := p.Rate.Denom
    available := cache.CC.k.bankKeeper.SpendableCoin(cache.CC.ctx, cache.GetCollateralPoolLocation(), denom).Amount
    available = available.Sub(reserve.Ceil().TruncateInt())
    if available.IsNegative() {
        available = math.ZeroInt()
    }
    paid := amount
    if available.LT(amount) {
        paid = available
    }

    if paid.IsPositive() {
        errSend := cache.CC.k.bankKeeper.SendCoins(cache.CC.ctx, cache.GetCollateralPoolLocation(), destination, sdk.NewCoins(sdk.NewCoin(denom, paid)))
        if errSend != nil {
            cache.CC.k.logger.Error("Provider revenue sweep failed",
                "providerId", cache.GetProviderId(),
                "agreementId", agreementId,
                "amount", paid.String(),
                "denom", denom,
                "error", errSend,
            )
            paid = math.ZeroInt()
        }
    }

    shortfall := amount.Sub(paid)
    if !shortfall.Equal(pending) {
        cache.Provider.PendingEarnings = ""
        if shortfall.IsPositive() {
            cache.Provider.PendingEarnings = shortfall.String()
        }
        cache.LedgerChanged = true
    }
    if shortfall.IsZero() {
        return
    }

    cache.CC.k.logger.Error("Provider collateral pool could not cover provider revenue",
        "providerId", cache.GetProviderId(),
        "agreementId", agreementId,
        "requested", amount.String(),
        "paid", paid.String(),
        "shortfall", shortfall.String(),
        "denom", denom,
    )

    ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
    _ = ctxSDK.EventManager().EmitTypedEvent(&types.EventProviderRevenueShortfall{
        &types.EventProviderRevenueShortfallDetail{
            ProviderId:  cache.GetProviderId(),
            AgreementId: agreementId,
            Denom:       denom,
            Requested:   amount.String(),
            Paid:        paid.String(),
            Shortfall:   shortfall.String(),
        },
    })
}

func (cache *ProviderCache) AgreementVerify(capacity uint64, duration uint64) (error) {
    // Rows created before rate validation must be refused before collateral
    // arithmetic constructs an invalid SDK coin. Keep deletion available so
    // the owner can retire the offering and recover any prefunded pools.
    if err := cache.GetProvider().ValidateTerms(); err != nil {
        return err
    }
    if err := cache.AgreementCapacityVerify(capacity); err != nil {
        return err
    }

    if err := cache.AgreementDurationVerify(duration); err != nil {
        return err
    }

    // Can the Substation support the added capacity
    substation := cache.CC.GetSubstation(cache.GetSubstationId())
    if capacity > substation.GetAvailableCapacity(){
        return types.NewParameterValidationError("capacity", capacity, "exceeds_available").WithSubstation(substation.GetSubstationId()).WithRange(0, substation.GetAvailableCapacity())
    }

    return nil

}

// Both published ranges gate new obligations. Keep an unresolved ledger
// closed to deposits and resizes while existing consumers settle.
func (cache *ProviderCache) checkAgreementChange() error {
    p := cache.GetProvider()
    if p.Closing {
        return types.NewProviderAccessError(cache.ID(), "provider_closing")
    }
    if p.ReserveSetAside {
        return types.NewProviderAccessError(cache.ID(), "reserve_set_aside")
    }
    return nil
}

// AgreementCapacityVerify holds the published capacity range. Opening an
// agreement and later changing its capacity share this so a modification cannot
// land outside the terms the provider advertised.
func (cache *ProviderCache) AgreementCapacityVerify(capacity uint64) error {
    if err := cache.checkAgreementChange(); err != nil { return err }
    if cache.GetCapacityMinimum() > capacity {
        return types.NewParameterValidationError("capacity", capacity, "below_minimum").WithRange(cache.GetCapacityMinimum(), cache.GetCapacityMaximum())
    }
    if capacity > cache.GetCapacityMaximum() {
        return types.NewParameterValidationError("capacity", capacity, "above_maximum").WithRange(cache.GetCapacityMinimum(), cache.GetCapacityMaximum())
    }
    return cache.GetProvider().ValidateIncrement(capacity)
}

func (cache *ProviderCache) AgreementDurationVerify(duration uint64) error {
    if err := cache.checkAgreementChange(); err != nil { return err }
    if cache.GetDurationMinimum() > duration {
        return types.NewParameterValidationError("duration", duration, "below_minimum").WithRange(cache.GetDurationMinimum(), cache.GetDurationMaximum())
    }
    if duration > cache.GetDurationMaximum() {
        return types.NewParameterValidationError("duration", duration, "above_maximum").WithRange(cache.GetDurationMinimum(), cache.GetDurationMaximum())
    }
    return nil
}


/* Permissions */

// Delete Permission
func (cache *ProviderCache) CanBeDeletedBy(activePlayer *PlayerCache) (error) {
    return cache.CC.PermissionCheck(cache, activePlayer,types.PermDelete)
}

// Update Permission
func (cache *ProviderCache) CanBeUpdatedBy(activePlayer *PlayerCache) (error) {
    return cache.CC.PermissionCheck(cache, activePlayer,types.PermUpdate)
}

// Assets Permission
func (cache *ProviderCache) CanWithdrawBalanceBy(activePlayer *PlayerCache) (error) {
    return cache.CC.PermissionCheck(cache, activePlayer, types.PermProviderWithdraw)
}


func (cache *ProviderCache) CanOpenAgreement(activePlayer *PlayerCache) (error) {

    if cache.GetAccessPolicy() == types.ProviderAccessPolicy_openMarket {
        if !activePlayer.HasPlayerAccount() {
            return types.NewPlayerRequiredError(cache.CC.SignerAddress(), "agreement_open")
        }
    } else if cache.GetAccessPolicy() == types.ProviderAccessPolicy_guildMarket {
        if err := cache.CC.PermissionCheck(cache, activePlayer, types.PermProviderOpen); err != nil {
            return err
        }

    } else if cache.GetAccessPolicy() == types.ProviderAccessPolicy_closedMarket {
        return types.NewProviderAccessError(cache.GetProviderId(), "closed_market").WithPlayer(activePlayer.GetPlayerId())

    } else {
        return types.NewProviderAccessError(cache.GetProviderId(), "unknown").WithPlayer(activePlayer.GetPlayerId())
    }

    // The access policy decides who may contract with this provider. It does not
    // authorize moving the player's money, and PermProviderOpen is an access grant
    // rather than a spend one: AgreementOpen debits the selected owner's vault
    // for collateral, so the signing key needs the bit PlayerSend requires.
    // The handler separately checks authority over that selected asset owner.
    //
    // Checked against the player rather than the provider, which is what keeps
    // open-market open. The owner shortcut in PermissionCheck satisfies the object
    // layer, leaving this a check of the signing key's own bits.
    return activePlayer.CanTransferTokensBy(activePlayer)
}

/* Committing Setters */

func (cache *ProviderCache) WithdrawBalanceAndCommit(destinationAddress string) (error) {

    // Ordinary earnings go to the owner vault. An explicitly named recipient
    // retains the existing external-recipient validation before checkpointing.
    var destinationAcc sdk.AccAddress
    if destinationAddress == "" {
        destinations, err := cache.CC.EnsureVaults(cache.GetOwnerId())
        if err != nil {
            return err
        }
        destinationAcc = destinations[0]
    } else {
        var err error
        destinationAcc, err = cache.CC.k.resolveExternalRecipient(destinationAddress)
        if err != nil {
            return err
        }
    }

    // Sweep everything earned up to now out of the collateral pool and into the
    // earnings pool. Going through Checkpoint keeps the accrual maths and the
    // clamp against consumer collateral in one place.
    if errCheckpoint := cache.Checkpoint(); errCheckpoint != nil {
        return errCheckpoint
    }

    // Now handle the value available in the Earnings pool
    // Get Balance, bounded so that dust cannot make a withdrawal unaffordable.
    plan, err := cache.CC.k.planSweep(cache.CC.ctx, cache.GetEarningsPoolLocation(), cache.GetRate().Denom, nil)
    if err != nil {
        return err
    }
    // SendCoins does not enforce governance's per-denom send-enabled policy.
    // Check the complete payout, including non-rate assets donated to the pool.
    // An empty withdrawal remains a valid settlement-only operation.
    if err := cache.CC.k.bankKeeper.IsSendEnabledCoins(cache.CC.ctx, plan.coins...); err != nil {
        return err
    }
    // Transfer
    errSend := cache.CC.k.paySweep(cache.CC.ctx, plan, cache.GetEarningsPoolLocation(), destinationAcc, "withdraw", cache.ID())
    if errSend != nil {
        return errSend
    }

    cache.Commit()

    return nil
}




const ProviderDeleteBatchMax = 32

func (cache *ProviderCache) Delete() error {
    return cache.DeleteBatch(0)
}

func (cache *ProviderCache) DeleteBatch(limit uint32) error {
    if limit > ProviderDeleteBatchMax {
        return types.NewParameterValidationError("batchSize", uint64(limit), "above_maximum").WithRange(1, ProviderDeleteBatchMax)
    }
    if limit == 0 {
        limit = ProviderDeleteBatchMax
    }
    agreements, more := cache.CC.k.agreementBatch(cache.CC.ctx, cache.ID(), int(limit))
    for _, agreementId := range agreements {
        agreement, err := cache.CC.GetExistingAgreement(agreementId)
        if err != nil { return err }
        if agreement.GetProviderId() != cache.ID() {
            return types.NewAgreementSettlementError(agreementId, "provider_index_mismatch")
        }
        if err := agreement.PrematureCloseByProvider(); err != nil {
            return err
        }
    }

    if more {
        cache.Provider.Closing = true
        cache.Changed = true
        return nil
    }
    // The batch exhausted the provider index. A provider already idle at
    // migration has no teardown to release its set-aside balance. Pay it
    // directly with the other pool holdings, even if the old rate is unusable.
    p := cache.GetProvider()
    if cache.GetAgreementLoad() != 0 || (p.CollateralReserve != "" && !p.ReserveSetAside) {
        return types.NewProviderAccessError(cache.ID(), "unsettled_collateral")
    }
    if p.ReserveSetAside {
        if _, _, err := p.Accounting(); err != nil { return err }
    }

    recovery := types.ProviderRecovery{ProviderId: cache.ID(), OwnerId: p.Owner, RateDenom: p.Rate.Denom}
    if sdk.ValidateDenom(recovery.RateDenom) != nil {
        recovery.RateDenom = ""
    }
    incomplete, err := cache.CC.drainProviderPools(recovery, "delete")
    if err != nil {
        return err
    }
    if incomplete {
        cache.Recovery = &recovery
    } else {
        cache.CC.k.RemoveProviderPoolAddresses(cache.CC.ctx, cache.ID())
    }

    cache.CC.ClearGridAttribute(cache.CheckpointBlockAttributeId)
    cache.CC.ClearGridAttribute(cache.AgreementLoadAttributeId)

    cache.CC.ClearPermissionsForObject(cache.ID())

    cache.Deleted = true
    cache.Changed = true
    return nil
}

func (cache *ProviderCache) ResetCheckpointBlock() {
    uctx := sdk.UnwrapSDKContext(cache.CC.ctx)
    cache.CC.SetGridAttribute(cache.CheckpointBlockAttributeId, uint64(uctx.BlockHeight()))
}

func (cache *ProviderCache) SetCheckpointBlock(block uint64) {
    cache.CC.SetGridAttribute(cache.CheckpointBlockAttributeId, block)
}

func (cache *ProviderCache) AgreementLoadIncrease(amount uint64) {
    cache.CC.SetGridAttributeIncrement(cache.AgreementLoadAttributeId, amount)
}

func (cache *ProviderCache) AgreementLoadDecrease(amount uint64) {
    cache.CC.SetGridAttributeDecrement(cache.AgreementLoadAttributeId, amount)
}

// A decrement saturates at zero and can be a resize. Only release a residual
// reserve after removing the agreement from the index, or on idle deletion.
func (cache *ProviderCache) releaseIdleReserve() {
    p := cache.GetProvider()
    if (!p.ReserveSetAside && p.CollateralReserve == "") || cache.GetAgreementLoad() != 0 {
        return
    }
    // A zero-length batch checks the first key without walking the prefix.
    if _, more := cache.CC.k.agreementBatch(cache.CC.ctx, cache.ID(), 0); more {
        return
    }
    reserve, pending, err := p.Accounting()
    if err != nil {
        return
    }
    if p.ValidateTerms() != nil {
        // Expiry must still remove the agreement. Keep the invalid offering
        // set aside until its owner deletes it without using its terms.
        return
    }
    if p.ReserveSetAside {
        if _, err := cache.CC.GetExistingAssetOwner(p.Owner); err != nil {
            return
        }
        cache.Provider.ReserveSetAside = false
        cache.LedgerChanged = true
        // A future or otherwise unusable legacy clock no longer applies.
        cache.ResetCheckpointBlock()
    } else if reserve.GTE(math.LegacyOneDec()) {
        cache.CC.k.logger.Error("Provider reserve left after its last agreement", "providerId", cache.ID(), "reserve", reserve.String())
    }
    if reserve.IsPositive() || pending.IsPositive() {
        cache.releaseRevenue(reserve, "")
    }
}

func (cache *ProviderCache) SetAccessPolicy(accessPolicy types.ProviderAccessPolicy) error {
    err := cache.Provider.SetAccessPolicy(accessPolicy)
    if err != nil {
        return err
    }
    cache.Changed = true
    return nil
}

func (cache *ProviderCache) SetCapacityMaximum(maximum uint64) (error){
    paramError := cache.Provider.SetCapacityMaximum(maximum)
    if paramError == nil {
        cache.Changed = true
    }
    return paramError
}

func (cache *ProviderCache) SetCapacityMinimum(minimum uint64) (error){
    paramError := cache.Provider.SetCapacityMinimum(minimum)
    if paramError == nil {
        cache.Changed = true
    }
    return paramError
}

func (cache *ProviderCache) SetDurationMaximum(maximum uint64) (error){
    paramError := cache.Provider.SetDurationMaximum(maximum)
    if paramError == nil {
        cache.Changed = true
    }
    return paramError
}

func (cache *ProviderCache) SetDurationMinimum(minimum uint64) (error){
    paramError := cache.Provider.SetDurationMinimum(minimum)
    if paramError == nil {
        cache.Changed = true
    }
    return paramError
}


// Checkpoint sweeps the revenue the provider has earned since the last
// checkpoint into their earnings pool. It bills the provider's *current*
// agreement load across the whole span since that checkpoint, so it must run
// before any load change or the new load is billed over the old span. Every
// agreement teardown path checkpoints for exactly that reason, and so do
// AgreementOpen and the two capacity handlers.
//
// It cannot currently fail: SweepRevenue clamps and reports shortfalls, then
// the checkpoint advances. The error return is retained for caller stability.
func (cache *ProviderCache) Checkpoint() (error) {
    // Do not price unverified aggregate load, even to retry pending earnings.
    p := cache.GetProvider()
    if p.ReserveSetAside { return nil }

    // First handle the balances available via checkpoint
    uctx := sdk.UnwrapSDKContext(cache.CC.ctx)
    currentBlock := uint64(uctx.BlockHeight())

    checkpointBlock := cache.GetCheckpointBlock()
    if checkpointBlock >= currentBlock || cache.GetAgreementLoad() == 0 {
        if p.PendingEarnings != "" {
            cache.SweepRevenue(cache.GetEarningsPoolLocation(), math.ZeroInt(), "")
        }
        if checkpointBlock < currentBlock {
            cache.SetCheckpointBlock(currentBlock)
        }
        return nil
    }
    blockDifference := currentBlock - checkpointBlock

    gross := p.ServiceCost(cache.GetAgreementLoad(), blockDifference)
    prePenaltyDeductionAmount := math.LegacyNewDecFromInt(gross)
    penaltyDeductionAmount := prePenaltyDeductionAmount.Mul(p.ProviderCancellationPenalty)

    cache.releaseRevenue(prePenaltyDeductionAmount.Sub(penaltyDeductionAmount), "")

    cache.SetCheckpointBlock(currentBlock)

    return nil
}


func (cache *ProviderCache) CanAllocateAsSourceBy(activePlayer *PlayerCache) error {
    return types.NewAllocationError(cache.ID(), "unacceptable_source")
}
