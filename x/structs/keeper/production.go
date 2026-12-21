package keeper

import (
	"bytes"
	"encoding/hex"
	"math"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

// planetSlotMatches reports whether the struct occupies the planet slot it
// claims, which is what makes a rig "on" a planet for production.
func planetSlotMatches(p types.Planet, u types.Struct) bool {
	var slots []string
	switch u.OperatingAmbit {
	case types.Ambit_land:
		slots = p.Land
	case types.Ambit_water:
		slots = p.Water
	case types.Ambit_space:
		slots = p.Space
	case types.Ambit_air:
		slots = p.Air
	}
	return u.Slot < uint64(len(slots)) && slots[u.Slot] == u.Id
}

// validateProducer checks the conditions both activation and submission
// share: a built producer of this kind, on its owner's active home planet, with
// ore to work. A visiting raid fleet blocks submission only, so a player can
// still start the day's puzzle under blockade.
func (u *StructCache) validateProducer(kind uint32, submit bool) error {
	cc := u.CC
	t, ok := cc.GetStructType(u.GetTypeId())
	if !ok || !types.ValidProductionType(t.StructType) || types.ProductionKind(t.StructType) != kind {
		return types.NewStructCapabilityError(u.ID(), "production")
	}
	if u.IsDestroyed() || !u.IsBuilt() || u.GetLocationType() != types.ObjectType_planet {
		return types.NewStructStateError(u.ID(), "unavailable", "built", "production")
	}
	owner, err := cc.GetExistingPlayer(u.GetOwnerId())
	if err != nil {
		return err
	}
	planet := cc.GetPlanet(u.GetLocationId())
	row := planet.GetPlanet()
	if !planet.PlanetLoaded || row.Id != owner.GetPlanetId() || row.Owner != owner.ID() || !planet.IsActive() ||
		!planetSlotMatches(row, u.GetStruct()) {
		return types.NewPlanetStateError(row.Id, "invalid_location", "production")
	}
	if submit && planet.GetLocationListStart() != "" {
		return types.NewPlanetStateError(row.Id, "under_raid", "submit production proof")
	}
	if kind == types.MineKind && planet.IsEmptyOfOre() {
		return types.NewPlanetStateError(row.Id, "empty", "mine")
	}
	if kind == types.RefineKind && !owner.HasStoredOre() {
		return types.NewPlayerAffordabilityError(owner.ID(), "refine", "ore")
	}
	return nil
}

// startProduction is activation for a producer. It settles any expired job,
// books the rig's draw for the current window, mirrors the job onto the planet
// and issues a challenge bound to this block's header and a fresh attempt
// number, so a proof cannot be mined before activation commits and a
// reactivation never reuses a challenge.
func (u *StructCache) startProduction(kind uint32) error {
	cc := u.CC
	c, err := cc.productionTime()
	if err != nil {
		return err
	}
	if err = u.validateProducer(kind, false); err != nil {
		return err
	}
	p := cc.productionOwner(u.GetOwnerId())
	if p.readErr != nil {
		return p.readErr
	}
	s := p.Slot(kind)
	if s.Solved(c.Day) {
		return types.NewStructStateError(u.ID(), "solved_today", "next_window", "activate")
	}
	if s.Attempt == math.MaxUint64 || s.StructId != "" && (s.StructId != u.ID() ||
		s.PlanetId != u.GetLocationId()) || s.Job != nil && s.Job.Day >= c.Day {
		return types.NewStructStateError(u.ID(), "occupied", "idle", "activate")
	}
	ctx := sdk.UnwrapSDKContext(cc.ctx)
	header := ctx.HeaderHash()
	if len(header) != 32 && ctx.ExecMode() == sdk.ExecModeSimulate {
		header = make([]byte, 32)
	}
	if len(header) != 32 {
		return types.ErrProductionClockUnavailable.Wrap("missing activation header")
	}
	owner := u.GetOwner()
	if err = owner.settleProduction(); err != nil {
		return err
	}
	draw := u.GetStructType().PassiveDraw
	raw := cc.GetGridAttribute(owner.StructsLoadAttributeId)
	if draw > math.MaxUint64-raw {
		return types.NewPlayerPowerError(owner.ID(), "capacity_exceeded")
	}
	s.StructId, s.PlanetId = u.ID(), u.GetLocationId()
	s.Progress = s.Steps(c.Day)
	s.Attempt++
	now := ctx.BlockTime()
	j := &types.ProductionJob{
		Day: c.Day, StartHeight: uint64(ctx.BlockHeight()),
		StartSeconds: now.Unix(), StartNanos: int32(now.Nanosecond()),
		Draw: draw, Step: s.Progress + 1, Work: c.Rules.Work,
		Header: bytes.Clone(header), Version: c.Version,
	}
	s.Job = j
	j.Challenge, err = c.Rules.Challenge(c.ChainId, p.PlayerId, kind, s)
	if err != nil {
		return err
	}
	start, qty := p.mirror(kind, s)
	cc.SetGridAttribute(owner.StructsLoadAttributeId, raw+draw)
	cc.SetPlanetAttribute(start, j.StartHeight)
	cc.SetPlanetAttribute(qty, 1)
	u.StatusAddOnline()
	p.dirty = true
	u.productionEvent(kind, "activated", 0)
	return nil
}

func (u *StructCache) productionEvent(kind uint32, action string, step uint32) *types.ProductionResult {
	cc := u.CC
	result := &types.ProductionResult{Window: cc.window(), Production: cc.productionOwner(u.GetOwnerId()).view(kind, u), CreditedStep: step, Payout: step == cc.clock().Rules.Required(kind), Action: action}
	if action == "destroyed" {
		result.Production.ActivationBlocker = "destroyed"
	}
	emitProduction(cc.ctx, &types.EventProduction{Production: result})
	return result
}

// jobIsLive reports whether the slot holds a job this rig may submit a proof
// for now: bound to this rig and planet, not already solved today, issued in
// this window at the current version and work, for the next step of the
// streak, and activated in an earlier block (the challenge commits to that
// block's header, so a same-block proof would have been mined blind).
func jobIsLive(ctx sdk.Context, c *types.ProductionClock, u *StructCache, s *types.ProductionSlot, required uint32) bool {
	j := s.Job
	if s.StructId != u.ID() || s.PlanetId != u.GetLocationId() || s.Solved(c.Day) || j == nil {
		return false
	}
	if j.Day != c.Day || j.Version != c.Version || j.Work != c.Rules.Work {
		return false
	}
	if j.Step != 1+s.Steps(c.Day) || j.Step > required {
		return false
	}
	return j.StartHeight != 0 && j.StartHeight < uint64(ctx.BlockHeight()) &&
		!ctx.BlockTime().Before(time.Unix(j.StartSeconds, int64(j.StartNanos)))
}

// completeProduction checks a proof for the rig's live job, credits the step,
// pays out on the final one and takes the rig offline until it is activated
// again. One step per operation per owner per window.
func (u *StructCache) completeProduction(kind uint32, creator, proof, nonce string) (*types.ProductionResult, error) {
	cc := u.CC
	c, err := cc.productionTime()
	if err != nil {
		return nil, err
	}
	if err = u.validateProducer(kind, true); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(cc.ctx)
	p := cc.productionOwner(u.GetOwnerId())
	if p.readErr != nil {
		return nil, p.readErr
	}
	s := p.Slot(kind)
	j := s.Job
	required := c.Rules.Required(kind)
	if !jobIsLive(ctx, c, u, s, required) {
		return nil, types.NewStructStateError(u.ID(), "stale", "live", "production")
	}
	// A corrupt challenge can only be cancelled. Never pay it,
	// even if the submitted digest would satisfy that stored challenge.
	if !validJobChallenge(c, p.PlayerId, kind, s) {
		return nil, types.ErrProductionRecordInconsistent.Wrapf("invalid challenge on %s", u.ID())
	}
	category := "mine"
	if kind == types.RefineKind {
		category = "refine"
	}
	if !types.CheckProductionProof(j, proof, nonce) {
		return nil, types.NewWorkFailureError(category, u.ID(), hex.EncodeToString(j.Challenge)).WithReason("proof_rejected")
	}
	owner := u.GetOwner()
	if err = owner.settleProduction(); err != nil {
		return nil, err
	}
	if j.Step == required {
		if kind == types.MineKind {
			if owner.GetStoredOre() == math.MaxUint64 {
				return nil, types.ErrProductionAccountingInconsistent.Wrap("ore balance overflow")
			}
			owner.StoredOreIncrement(1)
			u.GetPlanet().BuriedOreDecrement(1)
			emitProduction(ctx, &types.EventOreMine{EventOreMineDetail: &types.EventOreMineDetail{PlayerId: owner.ID(), PrimaryAddress: owner.GetPrimaryAddress(), Amount: 1}})
		} else {
			vault, err := cc.GetVault(owner.ID())
			if err != nil {
				return nil, err
			}
			if err = owner.DepositRefinedAlpha(); err != nil {
				return nil, err
			}
			owner.StoredOreDecrement(1)
			emitProduction(ctx, &types.EventAlphaRefine{EventAlphaRefineDetail: &types.EventAlphaRefineDetail{PlayerId: owner.ID(), PrimaryAddress: owner.GetPrimaryAddress(), Amount: 1, VaultAddress: vault.Address().String()}})
		}
	}
	s.SolvedDay, s.HasSolved, s.Progress = c.Day, true, j.Step%required
	if err = p.release(kind); err != nil {
		return nil, err
	}
	emitHashSuccess(ctx, creator, category, u.ID(), "", c.Rules.Work)
	return u.productionEvent(kind, "credited", j.Step), nil
}
