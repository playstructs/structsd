package keeper

import (
	stdmath "math"
	"structs/x/structs/types"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

type AgreementCache struct {
	AgreementId string

	CC  *CurrentContext

	Ready bool

    Changed bool
    Deleted bool

    AgreementLoaded  bool
	Agreement        types.Agreement

	// TearingDown marks that settlement of this agreement has begun in this
	// operation. Agreement teardown destroys the allocation and allocation
	// teardown settles the agreement, so the two call each other. Because
	// cc.agreements hands both legs the same cache, the second leg would
	// otherwise pay out and decrement provider load all over again.
	TearingDown bool

	PreviousEndBlock uint64
	EndBlockChanged bool

	DurationRemaining       uint64
	DurationRemainingLoaded bool

	DurationPast       uint64
	DurationPastLoaded bool

	Duration       uint64
	DurationLoaded bool

	CurrentBlock       uint64
	CurrentBlockLoaded bool
}

func (cache *AgreementCache) Commit() {
    if cache.Changed {

    	cache.CC.k.logger.Info("Updating Agreement From Cache", "agreementId", cache.AgreementId)

    	if cache.Deleted {
    	    cache.CC.k.RemoveAgreementProviderIndex(cache.CC.ctx, cache.GetProviderId(), cache.GetAgreementId())
    	    cache.CC.k.RemoveAgreementExpirationIndex(cache.CC.ctx, cache.GetEndBlock(), cache.GetAgreementId())
    	    if cache.EndBlockChanged && cache.PreviousEndBlock > 0 {
                cache.CC.k.RemoveAgreementExpirationIndex(cache.CC.ctx, cache.PreviousEndBlock, cache.GetAgreementId())
            }
    	    cache.CC.k.ClearAgreement(cache.CC.ctx, cache.AgreementId)
    	} else {
    		cache.CC.k.SetAgreement(cache.CC.ctx, cache.Agreement)
			if cache.EndBlockChanged {
    		    if cache.PreviousEndBlock > 0 {
                    cache.CC.k.RemoveAgreementExpirationIndex(cache.CC.ctx, cache.PreviousEndBlock, cache.GetAgreementId())
                }
                cache.CC.k.SetAgreementExpirationIndex(cache.CC.ctx, cache.GetEndBlock(), cache.GetAgreementId())
    		}
    	}

        cache.Changed = false
        cache.EndBlockChanged = false
        cache.PreviousEndBlock = 0

    }

}

func (cache *AgreementCache) IsChanged() bool {
	return cache.Changed
}

func (cache *AgreementCache) ID() string {
	return cache.AgreementId
}

/* Separate Loading functions for each of the underlying containers */

// Load the Agreement record
func (cache *AgreementCache) LoadAgreement() bool {
	cache.Agreement, cache.AgreementLoaded = cache.CC.k.GetAgreement(cache.CC.ctx, cache.AgreementId)

	return cache.AgreementLoaded
}

func (cache *AgreementCache) LoadCurrentBlock() bool {
	uctx := sdk.UnwrapSDKContext(cache.CC.ctx)
	cache.CurrentBlock = uint64(uctx.BlockHeight())
	cache.CurrentBlockLoaded = true
	return cache.CurrentBlockLoaded
}

// LoadDurationRemaining measures the unearned part of the agreement, which is
// what the consumer's remaining collateral is priced from.
//
// It never measures from before the start block. No path opens an agreement in
// the future today — AgreementOpen starts service in the opening block and the
// capacity changes re-base to the current one — so the clamp is a guard rather
// than a description of how agreements begin. It earns its place by bounding the
// damage if that ever changes: collateral is only ever collected for
// EndBlock - StartBlock, so pricing a settlement from an earlier height would
// refund blocks nobody deposited, out of a pool shared with other agreements.
// With LoadDurationPast it holds past + remaining == duration at every height,
// which is the identity the collateral accounting rests on.
func (cache *AgreementCache) LoadDurationRemaining() bool {
	from := cache.GetCurrentBlock()
	if from < cache.GetStartBlock() {
		from = cache.GetStartBlock()
	}

	if cache.GetEndBlock() >= from {
		cache.DurationRemaining = cache.GetEndBlock() - from
	} else {
		cache.DurationRemaining = 0
	}
	cache.DurationRemainingLoaded = true
	return cache.DurationRemainingLoaded
}

// LoadDurationPast measures the served part of the agreement, which the provider
// cancellation penalty is priced from. It stops at the end block: an agreement
// settled after it ended has served its full duration and no more.
//
// Together with LoadDurationRemaining this keeps past + remaining == duration at
// every height, which is the identity the collateral accounting rests on.
func (cache *AgreementCache) LoadDurationPast() bool {
	to := cache.GetCurrentBlock()
	if to > cache.GetEndBlock() {
		to = cache.GetEndBlock()
	}

	if to >= cache.GetStartBlock() {
		cache.DurationPast = to - cache.GetStartBlock()
	} else {
		cache.DurationPast = 0
	}
	cache.DurationPastLoaded = true
	return cache.DurationPastLoaded
}

func (cache *AgreementCache) LoadDuration() bool {
	if cache.GetEndBlock() >= cache.GetStartBlock() {
		cache.Duration = cache.GetEndBlock() - cache.GetStartBlock()
	} else {
		cache.Duration = 0
	}
	cache.DurationLoaded = true
	return cache.DurationLoaded
}

// Update Permission
func (cache *AgreementCache) CanUpdate(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermUpdate)
}

func (cache *AgreementCache) CanAllocateAsSourceBy(activePlayer *PlayerCache) error {
    return types.NewAllocationError(cache.ID(), "unacceptable_source")
}

/* Getters
 * These will always perform a Load first on the appropriate data if it hasn't occurred yet.
 */

func (cache *AgreementCache) GetAgreement() types.Agreement {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement
}
func (cache *AgreementCache) GetAgreementId() string { return cache.AgreementId }

func (cache *AgreementCache) GetCurrentBlock() uint64 {
	if !cache.CurrentBlockLoaded {
		cache.LoadCurrentBlock()
	}
	return cache.CurrentBlock
}

// Get the Owner data
func (cache *AgreementCache) GetOwnerId() string {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.Owner
}
func (cache *AgreementCache) GetOwner() *PlayerCache {
    owner, err := cache.CC.GetExistingAssetOwner(cache.GetOwnerId())
    if err != nil {
        return nil
    }
    player, _ := owner.(*PlayerCache)
    return player
}

// Get the Provider data
func (cache *AgreementCache) GetProviderId() string {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.ProviderId
}
func (cache *AgreementCache) GetProvider() *ProviderCache {
	return cache.CC.GetProvider(cache.GetProviderId())
}

func (cache *AgreementCache) GetAllocationId() string {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.AllocationId
}

func (cache *AgreementCache) GetAllocation() (*AllocationCache, bool) {
	return cache.CC.GetAllocation(cache.GetAllocationId())
}

func (cache *AgreementCache) GetCapacity() uint64 {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.Capacity
}
func (cache *AgreementCache) GetCapacityInt() math.Int {
	return math.NewIntFromUint64(cache.GetCapacity())
}

func (cache *AgreementCache) GetStartBlock() uint64 {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.StartBlock
}
func (cache *AgreementCache) GetEndBlock() uint64 {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.EndBlock
}

func (cache *AgreementCache) GetCreator() string {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	return cache.Agreement.Creator
}

func (cache *AgreementCache) GetDuration() uint64 {
	if !cache.DurationLoaded {
		cache.LoadDuration()
	}
	return cache.Duration
}

func (cache *AgreementCache) GetDurationPast() uint64 {
	if !cache.DurationPastLoaded {
		cache.LoadDurationPast()
	}
	return cache.DurationPast
}

func (cache *AgreementCache) GetDurationRemaining() uint64 {
	if !cache.DurationRemainingLoaded {
		cache.LoadDurationRemaining()
	}
	return cache.DurationRemaining
}

func (cache *AgreementCache) GetOriginalCollateral() math.Int {
	return cache.GetProvider().GetProvider().ServiceCost(cache.GetCapacity(), cache.GetDuration())
}

func (cache *AgreementCache) GetRemainingCollateral() math.Int {
	return cache.GetProvider().GetProvider().ServiceCost(cache.GetCapacity(), cache.GetDurationRemaining())
}

/* Committing Setters */

// consumerAccount resolves the consumer vault before settlement. Signing-key
// changes cannot redirect collateral or invalidate the payout destination.
func (cache *AgreementCache) consumerAccount() (sdk.AccAddress, error) {
	accounts, err := cache.CC.EnsureVaults(cache.GetOwnerId())
	if err != nil {
		return nil, types.NewAgreementSettlementError(cache.GetAgreementId(), "invalid_payout_owner").
			WithProvider(cache.GetProviderId()).
			WithPlayer(cache.GetOwnerId())
	}

	return accounts[0], nil
}

// payConsumer moves collateral the consumer is owed out of the provider's pool.
// This is the consumer's own money and has first claim on the pool, so it is
// paid in full or not at all.
func (cache *AgreementCache) payConsumer(amount math.Int) error {
	if !amount.IsPositive() {
		return nil
	}
	account, err := cache.consumerAccount()
	if err != nil {
		return err
	}

	provider := cache.GetProvider()
	p := provider.GetProvider()
	reserve, pending, err := p.Accounting()
	debit := math.LegacyNewDecFromInt(amount)
	if err != nil {
		return types.NewAgreementSettlementError(cache.ID(), "invalid_reserve")
	}
	if reserve.LT(debit) {
		if !p.ReserveSetAside {
			return types.NewAgreementSettlementError(cache.ID(), "invalid_reserve")
		}
		// An external repair can fund an exact refund after migration. Use
		// only what this refund needs, without booking donations as revenue.
		held := cache.CC.k.bankKeeper.SpendableCoin(cache.CC.ctx, provider.GetCollateralPoolLocation(), p.Rate.Denom).Amount
		if held.Sub(pending).LT(amount) {
			return types.NewAgreementSettlementError(cache.ID(), "invalid_reserve")
		}
		reserve = debit
	}
	coins := sdk.NewCoins(sdk.NewCoin(provider.GetRate().Denom, amount))

	if err := cache.CC.k.bankKeeper.SendCoins(cache.CC.ctx, cache.GetProvider().GetCollateralPoolLocation(), account, coins); err != nil {
		return types.NewAgreementSettlementError(cache.GetAgreementId(), "payout_failed").
			WithProvider(cache.GetProviderId()).
			WithPlayer(cache.GetOwnerId()).
			WithAddress(account.String()).
			WithAmount(coins.String())
	}

	provider.setReserve(reserve.Sub(debit))
	return nil
}

// Keep the full fractional holdback until the contract is settled or rebased.
func (cache *AgreementCache) holdback() math.LegacyDec {
	provider := cache.GetProvider().GetProvider()
	served := provider.ServiceCost(cache.GetCapacity(), cache.GetDurationPast())
	return math.LegacyNewDecFromInt(served).Mul(provider.ProviderCancellationPenalty)
}

func (cache *AgreementCache) PayoutVoidedProviderCancellationPenalty() {
	provider := cache.GetProvider()
	// Expiry and zero-height export must not price an unverified legacy
	// contract. Any holdback stays in the reserve until the last removal.
	if provider.GetProvider().ReserveSetAside {
		return
	}
	provider.releaseRevenue(cache.holdback(), cache.ID())
}

func (cache *AgreementCache) PayoutConsumerCancellationPenaltyAndReturnCollateral() error {
	return cache.settleConsumerCancellation(cache.GetRemainingCollateral())
}

// Closing cancels all unused service. A resize cancels only what no longer
// buys a whole block. Round up on each cancellation so splitting the amount
// cannot reduce the fee, and pay the consumer before releasing any revenue.
func (cache *AgreementCache) settleConsumerCancellation(cancelled math.Int) error {
	if cancelled.IsZero() {
		return nil
	}
	provider := cache.GetProvider()
	penalty := math.LegacyNewDecFromInt(cancelled).Mul(provider.GetConsumerCancellationPenalty()).Ceil().TruncateInt()
	if penalty.GT(cancelled) {
		penalty = cancelled
	}
	if err := cache.payConsumer(cancelled.Sub(penalty)); err != nil {
		return err
	}
	if penalty.IsPositive() {
		provider.releaseRevenue(math.LegacyNewDecFromInt(penalty), cache.ID())
	}
	return nil
}

// PayoutProviderCancellationPenaltyAndReturnCollateral pays the consumer the
// provider's forfeited cancellation penalty together with the consumer's
// remaining collateral in one transfer. Both are the consumer's first-claim
// money paid from the same pool to the same account, so combining them makes
// the payout all-or-nothing: on a pool too short to cover both, neither leg
// settles and teardown fails cleanly. Paid separately, the penalty could commit
// and the collateral abort, leaving the agreement alive to re-pay the penalty
// on a later teardown (TearingDown is per-operation only).
func (cache *AgreementCache) PayoutProviderCancellationPenaltyAndReturnCollateral() error {
	holdback := cache.holdback()
	if err := cache.payConsumer(holdback.TruncateInt().Add(cache.GetRemainingCollateral())); err != nil {
		return err
	}
	// The consumer receives whole coins. Only the unused fraction is released.
	cache.GetProvider().releaseRevenue(holdback.Sub(holdback.TruncateDec()), cache.ID())
	return nil
}

// beginTeardown claims the single settlement this agreement is entitled to in
// this operation. A false return means settlement is already underway and the
// caller is the reciprocal leg of it, so it must not pay out again.
func (cache *AgreementCache) beginTeardown() bool {
	if cache.TearingDown {
		return false
	}
	cache.TearingDown = true
	return true
}

// IsTearingDown reports whether settlement of this agreement has already begun.
func (cache *AgreementCache) IsTearingDown() bool {
	return cache.TearingDown
}

// destroyAllocation tears down the allocation backing this agreement. The
// allocation's own Destroy would normally settle its agreement, but the
// TearingDown flag set by beginTeardown stops it re-entering here.
//
// A missing allocation is already torn down, not an error. Expiry gets only one
// attempt, so absence must not prevent the agreement's load and record cleanup.
func (cache *AgreementCache) destroyAllocation() error {
	allocation, found := cache.GetAllocation()
	if !found {
		return nil
	}
	if !allocation.LoadAllocation() {
		return nil
	}
	return allocation.Destroy()
}

// removeAgreement drops the agreement and its indexes from the store.
//
// The removal is immediate because the rest of the operation must not see the
// agreement any more: ProviderCache.Delete walks the provider index, and
// AllocationCache.Destroy looks the agreement up out of the store.
//
// Deleted is set but Changed deliberately is not. RemoveAgreement already emits
// the EventDelete, and EventDelete is a public API, so forcing Changed would
// make Commit clear the agreement a second time and emit a duplicate. Leaving
// Changed alone means Commit is a no-op in the normal case, and in the case that
// motivates the flag — something mutated the agreement earlier in the operation,
// which sets Changed itself — it takes the Deleted branch instead of writing the
// agreement back, so a settled agreement can never be resurrected.
func (cache *AgreementCache) removeAgreement() {
	cache.CC.k.RemoveAgreementExpirationIndex(cache.CC.ctx, cache.GetEndBlock(), cache.GetAgreementId())
	cache.CC.k.RemoveAgreement(cache.CC.ctx, cache.GetAgreement())

	cache.Deleted = true
	cache.GetProvider().releaseIdleReserve()

	cache.CC.ClearPermissionsForObject(cache.ID())
}

// checkpointProvider sweeps the revenue the provider has earned up to now. It
// must run while this agreement still counts toward the provider's load and
// before any load change, because Checkpoint bills the current load across the
// whole span since the last checkpoint. Every teardown path calls it, rather
// than trusting each caller to: the allocation-driven paths (grid brownout,
// struct destruction, allocation delete) have no natural place to do so.
func (cache *AgreementCache) checkpointProvider() error {
	return cache.GetProvider().Checkpoint()
}

// assertConsumerPayable resolves the consumer's payout destination before
// settlement touches anything.
//
// Teardown is not transactional. Half of these paths run in block hooks that
// cannot abort, so an error raised partway through leaves the bank transfers and
// load changes already made behind with no retry. Everything that can fail on
// data alone is therefore checked up front, which leaves only a genuinely short
// collateral pool able to fail late — the case the solvency invariant and the
// shortfall event exist to surface.
func (cache *AgreementCache) assertConsumerPayable() error {
	// A set-aside provider may still owe an exact refund. Verify the
	// individual contract before destroying the allocation or doing any
	// unchecked service-cost arithmetic on a legacy record.
	p := cache.GetProvider().GetProvider()
	if p.ReserveSetAside {
		if cache.GetEndBlock() <= cache.GetStartBlock() || p.ValidateTerms() != nil {
			return types.NewAgreementSettlementError(cache.ID(), "invalid_terms")
		}
		if _, err := p.Quote(cache.GetCapacity(), cache.GetDuration()); err != nil {
			return err
		}
	}
	_, err := cache.consumerAccount()
	return err
}

func (cache *AgreementCache) PrematureCloseByProvider() (err error) {
	if !cache.beginTeardown() {
		return nil
	}
	// A failed attempt is retryable in this same context. Only a completed
	// settlement may keep the recursion guard claimed.
	defer func() {
		if err != nil { cache.TearingDown = false }
	}()

	if err := cache.assertConsumerPayable(); err != nil {
		return err
	}

	// Destroy the Allocation. Nothing about allocation teardown touches provider
	// load or the bank, so doing it before the settlement keeps every fallible
	// step ahead of every mutation.
	if err := cache.destroyAllocation(); err != nil {
		return err
	}

	if err := cache.checkpointProvider(); err != nil {
		return err
	}

	// Payout the cancellation penalty and remaining collateral together, so a
	// short pool fails both legs rather than paying the penalty and stranding
	// the collateral.
	if err := cache.PayoutProviderCancellationPenaltyAndReturnCollateral(); err != nil {
		return err
	}

	// Decrease the Load on the Provider
	cache.GetProvider().AgreementLoadDecrease(cache.GetCapacity())

	// Destroy the Agreement
	cache.removeAgreement()

	return nil
}

func (cache *AgreementCache) PrematureCloseByConsumer() (err error) {
	if cache.GetProvider().GetProvider().Closing {
		return cache.PrematureCloseByProvider()
	}
	if !cache.beginTeardown() {
		return nil
	}
	// A failed attempt is retryable in this same context. Only a completed
	// settlement may keep the recursion guard claimed.
	defer func() {
		if err != nil { cache.TearingDown = false }
	}()

	if err := cache.assertConsumerPayable(); err != nil {
		return err
	}

	// Destroy the Allocation before settling, so a failure cannot leave the bank
	// transfers half done. See PrematureCloseByProvider.
	if err := cache.destroyAllocation(); err != nil {
		return err
	}

	if err := cache.checkpointProvider(); err != nil {
		return err
	}

	if err := cache.PayoutConsumerCancellationPenaltyAndReturnCollateral(); err != nil {
		return err
	}

	// The provider did not cancel. Release the earned holdback only after the
	// consumer is whole, before deleting the agreement that prices that revenue.
	cache.PayoutVoidedProviderCancellationPenalty()

	// Decrease the Load on the Provider
	cache.GetProvider().AgreementLoadDecrease(cache.GetCapacity())

	// Destroy the Agreement
	cache.removeAgreement()

	return nil

}

// PrematureCloseByAllocation settles an agreement before its allocation is
// torn down. It must not destroy the allocation itself: AllocationCache.Destroy
// is the only caller.
//
// This is the teardown that runs in block hooks — grid brownout, struct
// destruction, batched allocation teardown — so it is the one that most needs its
// fallible work done before it mutates anything.
func (cache *AgreementCache) PrematureCloseByAllocation() (err error) {
	if !cache.beginTeardown() {
		return nil
	}
	// A failed attempt is retryable in this same context. Only a completed
	// settlement may keep the recursion guard claimed.
	defer func() {
		if err != nil { cache.TearingDown = false }
	}()

	if err := cache.assertConsumerPayable(); err != nil {
		return err
	}

	if err := cache.checkpointProvider(); err != nil {
		return err
	}

	// Payout the cancellation penalty and remaining collateral together, so a
	// short pool fails both legs rather than paying the penalty and stranding
	// the collateral. This path runs in block hooks that cannot abort, so a
	// surviving agreement here would re-pay the penalty on the next teardown.
	if err := cache.PayoutProviderCancellationPenaltyAndReturnCollateral(); err != nil {
		return err
	}

	// Decrease the Load on the Provider
	cache.GetProvider().AgreementLoadDecrease(cache.GetCapacity())

	// Destroy the Agreement
	cache.removeAgreement()

	return nil

}

// Expire settles an agreement that ran its full term. The consumer is owed
// nothing: they received the service they paid for, and the cancellation penalty
// is the provider's because they did not cancel.
//
// This runs in the EndBlocker, where a caller can only log and move on, so the
// allocation is destroyed first: it is the one step that can fail, and doing it
// before the settlement means a failure cannot leave revenue swept and load
// released against an agreement that is still in the store.
func (cache *AgreementCache) Expire() (err error) {
	if !cache.beginTeardown() {
		return nil
	}
	// A failed attempt is retryable in this same context. Only a completed
	// settlement may keep the recursion guard claimed.
	defer func() {
		if err != nil { cache.TearingDown = false }
	}()

	// Destroy the Allocation
	if err := cache.destroyAllocation(); err != nil {
		return err
	}

	// This guard is inert and has to stay that way: Checkpoint cannot fail, and
	// the two statements below are the ones an expiry gets a single chance to
	// perform. Returning here would not defer the teardown, it would cancel it,
	// leaving the agreement holding capacity in the provider's load that every
	// later checkpoint bills against other consumers' escrow. If Checkpoint ever
	// becomes fallible, this call site has to stop propagating rather than start.
	if err := cache.checkpointProvider(); err != nil {
		return err
	}

	cache.PayoutVoidedProviderCancellationPenalty()

	// Decrease the Load on the Provider
	cache.GetProvider().AgreementLoadDecrease(cache.GetCapacity())

	// Destroy the Agreement
	cache.removeAgreement()

	return nil

}

/* Setters - SET DOES NOT COMMIT()
 */

func (cache *AgreementCache) ResetStartBlock() {
	uctx := sdk.UnwrapSDKContext(cache.CC.ctx)
	startBlock := uint64(uctx.BlockHeight())
	cache.SetStartBlock(startBlock)
}

func (cache *AgreementCache) SetStartBlock(startBlock uint64) {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}
	cache.Agreement.StartBlock = startBlock

	cache.DurationLoaded = false
	cache.DurationPastLoaded = false
	cache.DurationRemainingLoaded = false

	cache.Changed = true
}

func (cache *AgreementCache) SetEndBlock(endBlock uint64) {
	if !cache.AgreementLoaded {
		cache.LoadAgreement()
	}

	// Retain the height actually indexed in storage, even when this context
	// changes the end more than once before committing.
	if !cache.EndBlockChanged {
		cache.PreviousEndBlock = cache.Agreement.EndBlock
	}
	cache.Agreement.EndBlock = endBlock
    cache.EndBlockChanged = true

	cache.DurationLoaded = false
	cache.DurationPastLoaded = false
	cache.DurationRemainingLoaded = false

	cache.Changed = true
}

// rescaledDuration re-prices the unearned span for a new capacity: the
// collateral left over buys proportionally less time at a higher capacity and
// more at a lower one.
//
// The multiply happens in math.Int because remaining * capacity overflows uint64
// well inside the range a provider may publish — SetDurationRange puts no
// ceiling on durationMaximum.
/* endBlockFor adds a duration to a start height and refuses a wrap.
 *
 * An agreement's end block is where its whole lifecycle hangs: the expiration
 * index is keyed by it, and AgreementExpirations reads that index at exactly the
 * current height. An addition that rolls over does not produce a far-future
 * agreement, it produces one whose end block is in the past - indexed at a
 * height the chain has already passed and will never revisit, so it never
 * expires, keeps its capacity in the provider's load, and goes on being billed.
 *
 * A provider publishes its own duration maximum and nothing bounds that, so the
 * duration reaching here is only ever as sane as whoever set the range. Checking
 * the addition states the invariant that actually matters - the window must move
 * forwards - without inventing a protocol-wide maximum that would be a game rule
 * rather than an arithmetic one.
 */
func endBlockFor(startBlock uint64, duration uint64) (uint64, error) {
	endBlock := startBlock + duration

	if endBlock < startBlock || endBlock > stdmath.MaxInt64 {
		return 0, types.NewParameterValidationError("duration", duration, "above_maximum")
	}

	return endBlock, nil
}

/* rescaledDuration re-prices the unearned span at the new capacity.
 *
 * Wide arithmetic, because the product of a duration and a capacity does not fit
 * a uint64 and wrapping here would buy a short window at a large capacity.
 *
 * A rescaled duration of zero is refused outright rather than left to the
 * provider's published minimum. The two are not the same check: an agreement
 * whose EndBlock lands on the current block is fully live for the rest of that
 * block - AgreementExpirations runs in the EndBlocker, after every message - so
 * the capacity, the provider load and the connected allocation's power are all
 * raised and usable, and only reaped once the block's transactions are done. The
 * collateral was locked against the old capacity, so that window is free.
 *
 * AgreementDurationVerify happens to catch this today, because every setter
 * floors DurationMinimum at 1. That is a provider policy standing in for a
 * safety property, and it is exactly one whole-record write away from being
 * absent: GenesisImportProvider assigns a Provider straight into the cache and
 * skips SetDurationRange. Refusing zero here is independent of what any provider
 * published, and covers a record already on disk.
 */
/* verifyExpirationHeight refuses an end block whose expiration bucket is full.
 *
 * Every path that moves an end block goes through here, because the bucket is
 * what the EndBlocker has to process in one go and a move is indistinguishable
 * from an open once it is indexed. See AgreementExpirationBucketCap.
 */
func (cache *AgreementCache) verifyExpirationHeight(endBlock uint64) error {
	if cache.CC.k.AgreementExpirationHeightHasRoomFor(cache.CC.ctx, endBlock, cache.GetAgreementId()) {
		return nil
	}

	return types.NewParameterValidationError("duration", endBlock, "expiration_height_full").
		WithRange(0, types.AgreementExpirationBucketCap)
}

func (cache *AgreementCache) rescaledDuration(newCapacity uint64) (uint64, error) {
	value := math.NewIntFromUint64(cache.GetDurationRemaining()).Mul(cache.GetCapacityInt())
	divisor := math.NewIntFromUint64(newCapacity)
	scaled := value.Quo(divisor)

	if !scaled.IsUint64() {
		return 0, types.NewParameterValidationError("capacity", newCapacity, "duration_overflow")
	}

	rescaled := scaled.Uint64()
	if rescaled == 0 {
		return 0, types.NewParameterValidationError("duration", rescaled, "below_minimum").WithRange(1, cache.GetProvider().GetDurationMaximum())
	}

	return rescaled, nil
}

// Price the discarded service against the old window before rebasing it.
func (cache *AgreementCache) settleResizeRemainder(newCapacity, newDuration uint64) error {
	kept := cache.GetProvider().GetProvider().ServiceCost(newCapacity, newDuration)
	return cache.settleConsumerCancellation(cache.GetRemainingCollateral().Sub(kept))
}

func (cache *AgreementCache) CapacityIncrease(amount uint64) error {
	if amount == 0 {
		return types.NewParameterValidationError("capacity", amount, "no_change")
	}

	if cache.GetProvider().GetSubstation().GetAvailableCapacity() < amount {
		return types.NewParameterValidationError("capacity", amount, "exceeds_available").WithSubstation(cache.GetProvider().GetSubstationId()).WithRange(0, cache.GetProvider().GetSubstation().GetAvailableCapacity())
	}

	newCapacity := cache.GetCapacity() + amount
	if newCapacity < cache.GetCapacity() {
		return types.NewParameterValidationError("capacity", amount, "above_maximum").WithRange(cache.GetProvider().GetCapacityMinimum(), cache.GetProvider().GetCapacityMaximum())
	}

	// A capacity change must land inside the terms the provider published, the
	// same range that gated the agreement being opened at all.
	if err := cache.GetProvider().AgreementCapacityVerify(newCapacity); err != nil {
		return err
	}

	newDuration, err := cache.rescaledDuration(newCapacity)
	if err != nil {
		return err
	}
	if err := cache.GetProvider().AgreementDurationVerify(newDuration); err != nil {
		return err
	}

	// The rescale re-bases the window on this block, so the new end block is
	// current + newDuration. Checked before the payout below, like everything
	// else that can refuse the change.
	newEndBlock, err := endBlockFor(cache.GetCurrentBlock(), newDuration)
	if err != nil {
		return err
	}

	if err := cache.verifyExpirationHeight(newEndBlock); err != nil {
		return err
	}

	// Settle the old load and any partial cancellation before the rebase.
	if err := cache.checkpointProvider(); err != nil {
		return err
	}
	if err := cache.settleResizeRemainder(newCapacity, newDuration); err != nil {
		return err
	}
	// Everything that can fail is behind us. The penalty has to be priced before
	// the mutations below, because SetStartBlock resets the elapsed span it is
	// measured over and the capacity write changes the rate it is charged at.
	cache.PayoutVoidedProviderCancellationPenalty()

	cache.SetStartBlock(cache.GetCurrentBlock())
	cache.SetEndBlock(newEndBlock)

	// Provider Load Increase
	cache.GetProvider().AgreementLoadIncrease(amount)

	cache.Agreement.Capacity = newCapacity

	// Increase the Allocation
	allocation, allocationFound := cache.GetAllocation()
	if allocationFound {
		// TODO error handling
		allocation.SetPower(cache.GetCapacity())
	}

	cache.Changed = true

	return nil
}

func (cache *AgreementCache) CapacityDecrease(amount uint64) error {
	if amount == 0 {
		return types.NewParameterValidationError("capacity", amount, "no_change")
	}

	if cache.GetCapacity() < amount {
		return types.NewParameterValidationError("capacity", amount, "below_minimum").WithRange(0, cache.GetCapacity())
	}

	newCapacity := cache.GetCapacity() - amount
    if newCapacity == 0 {
		return types.NewParameterValidationError("capacity", amount, "below_minimum").WithRange(0, cache.GetCapacity())
    }

	// A capacity change must land inside the terms the provider published, the
	// same range that gated the agreement being opened at all. Without this a
	// decrease toward capacity 1 stretches the remaining span by the old
	// capacity, far past the advertised duration maximum.
	if err := cache.GetProvider().AgreementCapacityVerify(newCapacity); err != nil {
		return err
	}

	newDuration, err := cache.rescaledDuration(newCapacity)
	if err != nil {
		return err
	}
	if err := cache.GetProvider().AgreementDurationVerify(newDuration); err != nil {
		return err
	}

	// The rescale re-bases the window on this block, so the new end block is
	// current + newDuration. Checked before the payout below, like everything
	// else that can refuse the change.
	newEndBlock, err := endBlockFor(cache.GetCurrentBlock(), newDuration)
	if err != nil {
		return err
	}

	if err := cache.verifyExpirationHeight(newEndBlock); err != nil {
		return err
	}

	// Settle the old load and any partial cancellation before the rebase.
	if err := cache.checkpointProvider(); err != nil {
		return err
	}
	if err := cache.settleResizeRemainder(newCapacity, newDuration); err != nil {
		return err
	}
	// Everything that can fail is behind us. The penalty has to be priced before
	// the mutations below, because SetStartBlock resets the elapsed span it is
	// measured over and the capacity write changes the rate it is charged at.
	cache.PayoutVoidedProviderCancellationPenalty()

	cache.SetStartBlock(cache.GetCurrentBlock())
	cache.SetEndBlock(newEndBlock)

	// Provider Load Decrease
	cache.GetProvider().AgreementLoadDecrease(amount)

	cache.Agreement.Capacity = newCapacity

	// Decrease the Allocation
	allocation, allocationFound := cache.GetAllocation()
	if allocationFound {
        allocation.SetPower(cache.GetCapacity())
	}

	cache.Changed = true

	return nil
}

func (cache *AgreementCache) DurationIncrease(amount uint64) error {
	if amount == 0 {
		return types.NewParameterValidationError("duration", amount, "no_change")
	}

	endBlock := cache.GetEndBlock()
	startBlock := cache.GetStartBlock()
	if endBlock < startBlock {
		return types.NewParameterValidationError("duration", amount, "invalid_window")
	}
	newEndBlock := endBlock + amount
	if newEndBlock < endBlock || newEndBlock > stdmath.MaxInt64 {
		return types.NewParameterValidationError("duration", amount, "above_maximum")
	}

	newDuration := newEndBlock - startBlock
	verifyError := cache.GetProvider().AgreementDurationVerify(newDuration)
	if verifyError != nil {
		return verifyError
	}

	if err := cache.verifyExpirationHeight(newEndBlock); err != nil {
		return err
	}

	// Even if the incremental charge fits, the full contract must remain
	// representable when computing refunds and cancellation penalties.
	if _, err := cache.GetProvider().GetProvider().Quote(cache.GetCapacity(), newDuration); err != nil {
		return err
	}

	cache.SetEndBlock(newEndBlock)
	cache.Changed = true

	return nil
}

// EndBlockForTest exposes the shared end-block arithmetic. It is the one piece
// common to AgreementOpen, CapacityIncrease and CapacityDecrease, and testing it
// through any of them is unreliable: each refuses a huge duration for its own
// unrelated reason before the addition is reached.
func EndBlockForTest(startBlock uint64, duration uint64) (uint64, error) {
	return endBlockFor(startBlock, duration)
}
