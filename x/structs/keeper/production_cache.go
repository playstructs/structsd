package keeper

import (
	"bytes"
	"context"
	"math"
	"math/bits"

	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

type ProductionCache struct {
	*types.ProductionOwner
	cc      *CurrentContext
	dirty   bool
	readErr error
}

func (cc *CurrentContext) productionOwner(id string) *ProductionCache {
	if p := cc.production[id]; p != nil {
		return p
	}
	p := &ProductionCache{cc: cc, ProductionOwner: &types.ProductionOwner{}}
	store := runtime.KVStoreAdapter(cc.k.storeService.OpenKVStore(cc.ctx))
	b := store.Get([]byte(types.ProductionOwnerKeyPrefix + id))
	if b != nil {
		if err := cc.k.cdc.Unmarshal(b, p.ProductionOwner); err != nil || p.PlayerId != id || p.Mine == nil || p.Refine == nil {
			p.readErr = types.ErrProductionRecordInconsistent.Wrapf("unreadable owner %s", id)
		}
	}
	// Keep projection callers safe without ever persisting a replacement for
	// an unreadable record. In particular its daily locks are unknown.
	if p.readErr != nil || b == nil {
		p.ProductionOwner = &types.ProductionOwner{PlayerId: id, Mine: &types.ProductionSlot{}, Refine: &types.ProductionSlot{}}
	}
	cc.production[id] = p
	return p
}

func (p *ProductionCache) snapshot() {
	load := p.cc.GetGridAttribute(GetGridAttributeIDByObjectId(types.GridAttributeType_structsLoad, p.PlayerId))
	emitProduction(p.cc.ctx, &types.EventProductionOwner{Snapshot: &types.ProductionSnapshot{Owner: p.ProductionOwner, StructsLoad: load}})
}

func (p *ProductionCache) Commit() {
	if !p.dirty || p.readErr != nil {
		return
	}
	runtime.KVStoreAdapter(p.cc.k.storeService.OpenKVStore(p.cc.ctx)).Set([]byte(types.ProductionOwnerKeyPrefix+p.PlayerId), p.cc.k.cdc.MustMarshal(p.ProductionOwner))
	p.snapshot()
	p.dirty = false
}

func emitProduction(ctx context.Context, event sdk.Msg) {
	c := sdk.UnwrapSDKContext(ctx)
	if err := c.EventManager().EmitTypedEvent(event); err != nil {
		c.Logger().Error("Production event emission failed", "error", err, "height", c.BlockHeight())
	}
}

func (cc *CurrentContext) clock() *types.ProductionClock {
	if !cc.clockLoaded {
		cc.clockLoaded = true
		store := runtime.KVStoreAdapter(cc.k.storeService.OpenKVStore(cc.ctx))
		if b := store.Get([]byte(types.ProductionClockKey)); b != nil {
			cc.productionClock = &types.ProductionClock{}
			if err := cc.k.cdc.Unmarshal(b, cc.productionClock); err != nil {
				// Invalid, distinct from the absent legacy marker. Never use a
				// partially decoded clock for a debit or a window transition.
				cc.productionClock = &types.ProductionClock{}
			}
			cc.productionClock.Rules = cc.productionClock.Rules.WithDefaults()
		} else if store.Has([]byte(types.ProductionVersionKey)) {
			cc.productionClock = &types.ProductionClock{Rules: types.DefaultProductionRules()}
		}
	}
	return cc.productionClock
}

func (cc *CurrentContext) commitProduction() {
	if !cc.clockDirty {
		return
	}
	store := runtime.KVStoreAdapter(cc.k.storeService.OpenKVStore(cc.ctx))
	if cc.installClock {
		store.Set([]byte(types.ProductionVersionKey), []byte{types.ProductionVersion})
	}
	store.Set([]byte(types.ProductionClockKey), cc.k.cdc.MustMarshal(cc.productionClock))
	// Block one publishes the day with the full genesis snapshot.
	if sdk.UnwrapSDKContext(cc.ctx).BlockHeight() != 1 {
		emitProduction(cc.ctx, &types.EventProductionDay{Clock: cc.productionClock})
	}
}

func (cc *CurrentContext) setProduction(c *types.ProductionClock) {
	cc.productionClock = c
	cc.installClock = true
	cc.clockLoaded, cc.clockDirty = true, true
}

func (cc *CurrentContext) initProduction(day uint64, chain string, rules *types.ProductionRules) {
	cc.setProduction(&types.ProductionClock{Version: types.ProductionVersion, ChainId: chain, Day: day, Rules: rules})
}

// AdvanceProduction rolls only the clock, however many days the chain
// skipped and however many players are mid-job: expired jobs are settled
// lazily by settleProduction, never here.
//
// An error means the clock is unusable. BeginBlock logs it rather than halting,
// because productionTime re-checks the same conditions and refuses every
// activation and proof while they hold: the feature stops, the chain does not.
// A missing clock is the pre-v0.24 state and is not an error.
func (k Keeper) AdvanceProduction(ctx sdk.Context) error {
	cc := k.NewCurrentContext(ctx)
	c := cc.clock()
	if c == nil {
		return nil
	}
	if !c.Valid() {
		return types.ErrProductionClockUnavailable
	}
	day, err := c.Rules.WindowIndex(ctx.BlockTime())
	if err != nil {
		return types.ErrProductionClockUnavailable.Wrap(err.Error())
	}
	if c.ChainId != ctx.ChainID() || day < c.Day {
		return types.ErrProductionClockUnavailable.Wrap("chain or window mismatch")
	}
	if day == c.Day {
		return nil
	}
	c.Day = day
	cc.clockDirty = true
	cc.CommitAll()
	return nil
}

func (cc *CurrentContext) productionTime() (*types.ProductionClock, error) {
	c := cc.clock()
	ctx := sdk.UnwrapSDKContext(cc.ctx)
	if !c.Valid() {
		return nil, types.ErrProductionClockUnavailable
	}
	day, err := c.Rules.WindowIndex(ctx.BlockTime())
	if err != nil || c.Day != day || c.ChainId != ctx.ChainID() || ctx.BlockHeight() <= 0 {
		return nil, types.ErrProductionClockUnavailable
	}
	return c, nil
}

func (p *ProductionCache) mirror(kind uint32, s *types.ProductionSlot) (string, string) {
	planet := p.cc.GetPlanet(s.PlanetId)
	if kind == types.MineKind {
		return planet.BlockStartOreMineAttributeId, planet.OreMiningActiveQuantityAttributeId
	}
	return planet.BlockStartOreRefineAttributeId, planet.OreRefiningActiveQuantityAttributeId
}

// A read can project a recoverable booking, but only settlement may execute
// repairs. Validate both slots against the same outstanding load first.
type bookingPlan struct {
	load               uint64
	fixMirrors, cancel uint32 // bit masks indexed by production kind
}

func validJobChallenge(c *types.ProductionClock, owner string, kind uint32, s *types.ProductionSlot) bool {
	j := s.Job
	if j == nil || !c.Valid() || j.StartSeconds < 0 || j.StartNanos < 0 || j.StartNanos >= 1e9 ||
		uint64(j.StartSeconds)/uint64(c.Rules.WindowSeconds) != j.Day ||
		j.Step != 1+s.Steps(j.Day) || s.Solved(j.Day) || (j.Day == c.Day && j.Work != c.Rules.Work) {
		return false
	}
	expected, err := c.Rules.Challenge(c.ChainId, owner, kind, s)
	return err == nil && bytes.Equal(expected, j.Challenge)
}

func (p *ProductionCache) inspect(raw uint64) (bookingPlan, error) {
	var plan bookingPlan
	if p.readErr != nil {
		return plan, p.readErr
	}
	c := p.cc.clock()
	plan.load = raw
	if !c.Valid() {
		// An unbooked player has no production draw to project. A clock
		// fault must not shut down the rest of that player's grid.
		if p.Mine.Job == nil && p.Refine.Job == nil {
			return plan, nil
		}
		return plan, types.ErrProductionClockUnavailable
	}
	remaining := raw
	for _, kind := range types.ProductionKinds {
		s := p.Slot(kind)
		if s == nil || s.SolvedDay > c.Day || s.Progress >= c.Rules.Required(kind) ||
			(!s.HasSolved && (s.SolvedDay != 0 || s.Progress != 0)) || (s.HasSolved && s.Attempt == 0) {
			return plan, types.ErrProductionRecordInconsistent.Wrapf("invalid slot %d for %s", kind, p.PlayerId)
		}
		j := s.Job
		if j == nil {
			continue
		}
		if j.Day > c.Day || s.Attempt == 0 || !types.IsCanonicalObjectID(s.StructId, types.ObjectType_struct) ||
			!types.IsCanonicalObjectID(s.PlanetId, types.ObjectType_planet) {
			return plan, types.ErrProductionRecordInconsistent.Wrapf("invalid booking for %s", p.PlayerId)
		}
		rig := p.cc.GetStruct(s.StructId)
		if rig.CheckStruct() != nil || rig.GetOwnerId() != p.PlayerId || rig.GetLocationId() != s.PlanetId ||
			rig.GetLocationType() != types.ObjectType_planet || types.ProductionKind(rig.GetStructType()) != kind ||
			!types.ValidProductionType(rig.GetStructType()) {
			return plan, types.ErrProductionRecordInconsistent.Wrapf("invalid binding on %s", s.StructId)
		}
		// Raw on purpose. GetStatus projects through production state.
		status := types.StructState(p.cc.GetStructAttribute(rig.StatusAttributeId))
		if status&types.StructStateOnline == 0 || status&types.StructStateBuilt == 0 ||
			rig.GetStructType().PassiveDraw != j.Draw || j.Draw > remaining || remaining-j.Draw < types.PlayerPassiveDraw {
			return plan, types.ErrProductionAccountingInconsistent.Wrapf("unconfirmed draw on %s", s.StructId)
		}
		remaining -= j.Draw
		if j.Day < c.Day {
			plan.load -= j.Draw
		}
		start, qty := p.mirror(kind, s)
		drift := p.cc.GetPlanetAttribute(start) != j.StartHeight || p.cc.GetPlanetAttribute(qty) != 1
		valid := validJobChallenge(c, p.PlayerId, kind, s)
		if drift || !valid {
			// A second, independent source must establish the booking. Never
			// guess when the job and the planet are both inconsistent.
			planet := p.cc.GetPlanet(s.PlanetId)
			if (drift && !valid) || planet.GetOwnerId() != p.PlayerId || !planet.IsActive() ||
				p.cc.GetPlayer(p.PlayerId).GetPlanetId() != s.PlanetId || !planetSlotMatches(planet.GetPlanet(), rig.GetStruct()) {
				return plan, types.ErrProductionRecordInconsistent.Wrapf("ambiguous booking on %s", s.StructId)
			}
			if drift {
				plan.fixMirrors |= 1 << kind
			} else {
				plan.cancel |= 1 << kind
			}
		}
	}
	return plan, nil
}

func (p *ProductionCache) discounted(raw uint64) (uint64, error) {
	plan, err := p.inspect(raw)
	return plan.load, err
}

func (p *ProductionCache) repairEvent(kind uint32, reason string) {
	emitProduction(p.cc.ctx, &types.EventProductionRepair{PlayerId: p.PlayerId, StructId: p.Slot(kind).StructId, Kind: kind, Reason: reason})
	p.dirty = true
}

func (cache *PlayerCache) productionLoad() (uint64, error) {
	raw := cache.CC.GetGridAttribute(cache.StructsLoadAttributeId)
	if cache.CC.clock() == nil {
		return raw, nil
	}
	return cache.CC.productionOwner(cache.ID()).discounted(raw)
}

// release is called only after inspect has reserved both draws.
func (p *ProductionCache) release(kind uint32) error {
	s := p.Slot(kind)
	if s.Job == nil {
		return nil
	}
	cc := p.cc
	key := cc.GetPlayer(p.PlayerId).StructsLoadAttributeId
	raw := cc.GetGridAttribute(key)
	if raw < s.Job.Draw {
		return types.ErrProductionAccountingInconsistent.Wrapf("invalid debit on %s", s.StructId)
	}
	cc.SetGridAttribute(key, raw-s.Job.Draw)
	cc.SetStructAttributeFlagRemove(cc.GetStruct(s.StructId).StatusAttributeId, uint64(types.StructStateOnline))
	start, qty := p.mirror(kind, s)
	cc.ClearPlanetAttribute(start)
	cc.ClearPlanetAttribute(qty)
	s.Job = nil
	p.dirty = true
	return nil
}

// settleProduction releases any job from an earlier window. Every change to
// the owner's load calls it first, which is what keeps lazy expiry exact: a
// job's draw is removed before anything else is added or subtracted.
func (cache *PlayerCache) settleProduction() error {
	cc := cache.CC
	c := cc.clock()
	if c == nil {
		return nil
	}
	p := cc.productionOwner(cache.ID())
	if p.readErr != nil {
		return p.readErr
	}
	if p.Mine.Job == nil && p.Refine.Job == nil {
		return nil
	}
	if _, err := cc.productionTime(); err != nil {
		return err
	}
	plan, err := p.inspect(cc.GetGridAttribute(cache.StructsLoadAttributeId))
	if err != nil {
		return err
	}
	for _, kind := range types.ProductionKinds {
		s := p.Slot(kind)
		if s.Job == nil {
			continue
		}
		if plan.fixMirrors&(1<<kind) != 0 {
			start, qty := p.mirror(kind, s)
			cc.SetPlanetAttribute(start, s.Job.StartHeight)
			cc.SetPlanetAttribute(qty, 1)
			p.repairEvent(kind, "planet_mirrors")
		}
		expired := s.Job.Day < c.Day
		cancel := plan.cancel&(1<<kind) != 0
		if expired || cancel {
			if cancel && (s.Job.Step != 1+s.Steps(s.Job.Day) || s.Solved(s.Job.Day)) {
				// Conflicting progress cannot advance a later payout. The
				// owner-level success lock and attempt counter are separate.
				s.Progress = 0
			}
			if err := p.release(kind); err != nil {
				return err
			}
			s.Progress = s.Steps(c.Day)
			if cancel {
				p.repairEvent(kind, "invalid_challenge")
				cc.GetStruct(s.StructId).productionEvent(kind, "cancelled", 0)
			} else {
				cc.GetStruct(s.StructId).productionEvent(kind, "expired", 0)
			}
		}
	}
	return nil
}

// stopProduction is GoOffline for a producer, and with destroy set it also
// unbinds the slot and drops the streak. It cannot return an error to combat or
// teardown, so a settlement failure goes to cc.productionErr.
func (u *StructCache) stopProduction(destroy bool) {
	cc := u.CC
	kind := types.ProductionKind(u.GetStructType())
	if kind == 0 || cc.clock() == nil {
		return
	}
	p := cc.productionOwner(u.GetOwnerId())
	if p.readErr != nil {
		cc.productionErr = p.readErr
		return
	}
	s := p.Slot(kind)
	if s.StructId != u.ID() || s.PlanetId != u.GetLocationId() {
		if cc.GetStructAttribute(u.StatusAttributeId)&uint64(types.StructStateOnline) != 0 {
			cc.productionErr = types.ErrProductionAccountingInconsistent.Wrapf("unbound online rig %s", u.ID())
		}
		return
	}
	if _, err := cc.productionTime(); err != nil {
		cc.productionErr = err
		return
	}
	hadJob := s.Job != nil
	if !hadJob && cc.GetStructAttribute(u.StatusAttributeId)&uint64(types.StructStateOnline) != 0 {
		cc.productionErr = types.ErrProductionAccountingInconsistent.Wrapf("missing job on %s", u.ID())
		return
	}
	if err := u.GetOwner().settleProduction(); err != nil {
		cc.productionErr = err
		return
	}
	if !destroy && hadJob && s.Job == nil {
		return // already expired or cancelled during settlement
	}
	if err := p.release(kind); err != nil {
		cc.productionErr = err
		return
	}
	action := "cancelled"
	if destroy {
		s.StructId, s.PlanetId, s.Progress = "", "", 0
		action = "destroyed"
	}
	p.dirty = true
	u.productionEvent(kind, action, 0)
}

func (cc *CurrentContext) window() *types.ProductionWindow {
	c := cc.clock()
	if !c.Valid() {
		return nil
	}
	return &types.ProductionWindow{
		ChainId: c.ChainId, Version: c.Version, Height: uint64(sdk.UnwrapSDKContext(cc.ctx).BlockHeight()),
		Day: c.Day, Rules: c.Rules, Deadline: (c.Day + 1) * uint64(c.Rules.WindowSeconds),
		Work: c.Rules.Work, Limit: math.MaxUint64 / c.Rules.Work, RequiredBits: uint32(bits.LeadingZeros64(math.MaxUint64 / c.Rules.Work)),
	}
}
