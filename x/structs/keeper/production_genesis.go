package keeper

import (
	"fmt"
	"math"
	"time"

	"cosmossdk.io/store/prefix"
	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

// InitProduction runs after entity reconstruction. Producer flags and power
// are derived from the typed bookings, never generic GoOnline.
func (k Keeper) InitProduction(ctx sdk.Context, gs types.GenesisState) error {
	if err := gs.ValidateProduction(); err != nil {
		return err
	}
	cc := k.NewCurrentContext(ctx)
	rules := gs.Params.Production.WithDefaults()
	day, err := rules.WindowIndex(ctx.BlockTime())
	if gs.ProductionVersion == 0 {
		// Headerless genesis fixtures have no usable UTC day. A real InitChain
		// provides a chain ID and time. Defer an absent timestamp to first block.
		if ctx.ChainID() == "" {
			return nil
		}
		if err != nil {
			day = 0
		}
		cc.initProduction(day, ctx.ChainID(), rules)
		cc.CommitAll()
		return nil
	}
	c := *gs.ProductionClock
	c.Rules = rules
	if !ctx.BlockTime().IsZero() && (err != nil || day < c.Day) {
		return fmt.Errorf("production day rewind")
	}
	reset := ctx.BlockHeight() <= 1 || ctx.ChainID() != c.ChainId
	c.ChainId = ctx.ChainID()
	if !c.Valid() {
		return types.ErrProductionClockUnavailable
	}
	cc.setProduction(&c)
	for _, o := range gs.ProductionOwners {
		owner, err := cc.GetExistingPlayer(o.PlayerId)
		if err != nil {
			return err
		}
		p := cc.productionOwner(o.PlayerId)
		row := *o
		p.ProductionOwner = &row
		p.dirty = true
		for _, kind := range types.ProductionKinds {
			s := p.Slot(kind)
			if s.StructId == "" {
				continue
			}
			u := cc.GetStruct(s.StructId)
			planet := cc.GetPlanet(s.PlanetId)
			if u.CheckStruct() != nil || u.IsDestroyed() || !u.IsBuilt() ||
				u.GetLocationType() != types.ObjectType_planet || u.GetOwnerId() != o.PlayerId ||
				u.GetLocationId() != s.PlanetId || owner.GetPlanetId() != s.PlanetId || !planet.IsActive() ||
				planet.GetOwnerId() != owner.ID() || !planetSlotMatches(planet.GetPlanet(), u.GetStruct()) ||
				!types.ValidProductionType(u.GetStructType()) || types.ProductionKind(u.GetStructType()) != kind {
				return fmt.Errorf("invalid production owner for %s", s.StructId)
			}
			j := s.Job
			if j == nil {
				continue
			}
			if j.Draw != u.GetStructType().PassiveDraw {
				return fmt.Errorf("invalid production draw")
			}
			if reset {
				copySlot := *s
				copySlot.Job = nil
				if kind == types.MineKind {
					p.Mine = &copySlot
				} else {
					p.Refine = &copySlot
				}
				continue
			}
			if j.StartHeight > uint64(ctx.BlockHeight()) ||
				!ctx.BlockTime().IsZero() && ctx.BlockTime().Before(time.Unix(j.StartSeconds, int64(j.StartNanos))) {
				return fmt.Errorf("future production start")
			}
			raw := cc.GetGridAttribute(owner.StructsLoadAttributeId)
			if j.Draw > math.MaxUint64-raw {
				return fmt.Errorf("invalid production load")
			}
			cc.SetGridAttribute(owner.StructsLoadAttributeId, raw+j.Draw)
			start, qty := p.mirror(kind, s)
			cc.SetPlanetAttribute(start, j.StartHeight)
			cc.SetPlanetAttribute(qty, 1)
			u.StatusAddOnline()
		}
	}
	cc.CommitAll()
	return nil
}

func (k Keeper) allProductionOwners(ctx sdk.Context) []*types.ProductionOwner {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte(types.ProductionOwnerKeyPrefix))
	it := store.Iterator(nil, nil)
	defer it.Close()
	var out []*types.ProductionOwner
	for ; it.Valid(); it.Next() {
		p := &types.ProductionOwner{}
		k.cdc.MustUnmarshal(it.Value(), p)
		if string(it.Key()) != p.PlayerId {
			panic("production owner index mismatch")
		}
		out = append(out, p)
	}
	return out
}

func (k Keeper) ExportProduction(ctx sdk.Context, g *types.GenesisState) {
	cc := k.NewCurrentContext(ctx)
	c := cc.clock()
	if c == nil {
		return
	}
	g.ProductionVersion = types.ProductionVersion
	g.ProductionClock = c
	g.ProductionOwners = k.allProductionOwners(ctx)
	// Normalize the export copy only. Live event replay uses raw records.
	expired := map[string]bool{}
	mirrors := map[string]bool{}
	discount := map[string]uint64{}
	for _, o := range g.ProductionOwners {
		for _, kind := range types.ProductionKinds {
			s := o.Slot(kind)
			s.Progress = s.Steps(c.Day)
			if s.Job != nil && s.Job.Day < c.Day {
				expired["1-"+s.StructId] = true
				start, qty := (&ProductionCache{cc: cc}).mirror(kind, s)
				mirrors[start], mirrors[qty] = true, true
				key := "4-" + o.PlayerId
				if s.Job.Draw > math.MaxUint64-discount[key] {
					panic("production export overflow")
				}
				discount[key] += s.Job.Draw
				s.Job = nil
			}
		}
	}
	for _, a := range g.StructAttributeList {
		if expired[a.AttributeId] {
			a.Value &^= uint64(types.StructStateOnline)
		}
	}
	for _, a := range g.PlanetAttributeList {
		if mirrors[a.AttributeId] {
			a.Value = 0
		}
	}
	for _, a := range g.GridList {
		if d := discount[a.AttributeId]; d != 0 {
			if d > a.Value {
				panic("production export underflow")
			}
			a.Value -= d
			delete(discount, a.AttributeId)
		}
	}
	if err := g.ValidateProduction(); err != nil {
		panic(err)
	}
}

// clearProductionAttributes deletes every attribute row under root whose id
// starts with one of the prefixes, in batches so no iterator is open while the
// store is written.
func (k Keeper) clearProductionAttributes(ctx sdk.Context, root string, prefixes []string) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(root))
	for _, idPrefix := range prefixes {
		for {
			it := storetypes.KVStorePrefixIterator(store, []byte(idPrefix))
			var keys []string
			for ; it.Valid() && len(keys) < 256; it.Next() {
				keys = append(keys, string(it.Key()))
			}
			it.Close()
			for _, key := range keys {
				if root == types.PlanetAttributeKey {
					k.ClearPlanetAttribute(ctx, key)
				} else {
					k.ClearStructAttribute(ctx, key)
				}
			}
			if len(keys) < 256 {
				break
			}
		}
	}
}

// MigrateProduction runs once inside the upgrade cache. It refuses partial
// production state, then lets auditProductionLoad take every producer offline
// and assign each owner its recomputed load, before installing the clock.
func (k Keeper) MigrateProduction(ctx sdk.Context) error {
	cc := k.NewCurrentContext(ctx)
	params := k.GetParams(ctx)
	rules := params.Production.WithDefaults()
	if err := rules.Validate(); err != nil {
		return err
	}
	day, err := rules.WindowIndex(ctx.BlockTime())
	if err != nil || ctx.ChainID() == "" {
		return fmt.Errorf("invalid upgrade header")
	}
	if c := cc.clock(); c != nil {
		if !c.Valid() || !c.Rules.Equal(rules) || c.ChainId != ctx.ChainID() || c.Day > day {
			return fmt.Errorf("inconsistent production version")
		}
		return nil
	}
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	it := storetypes.KVStorePrefixIterator(store, []byte(types.ProductionOwnerKeyPrefix))
	ownerExists := it.Valid()
	it.Close()
	if ownerExists {
		return fmt.Errorf("partial production state")
	}
	if err = k.auditProductionLoad(ctx, true); err != nil {
		return err
	}
	if err := k.migrateRaidOpenings(ctx); err != nil {
		return err
	}
	// The planet ore mirrors are re-derived from jobs from now on, and the
	// per-struct ore clocks have no reader left.
	k.clearProductionAttributes(ctx, types.PlanetAttributeKey, []string{
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreMine, ""),
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreRefine, ""),
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreMiningActiveQuantity, ""),
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreRefiningActiveQuantity, ""),
	})
	k.clearProductionAttributes(ctx, types.StructAttributeKey, []string{
		GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartOreMine, ""),
		GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartOreRefine, ""),
	})
	params.Production = rules
	if err := k.SetParams(ctx, params); err != nil {
		return err
	}
	cc.initProduction(day, ctx.ChainID(), rules)
	cc.CommitAll()
	return nil
}

/* auditProductionLoad recomputes every player's structsLoad from the structs
 * themselves: PlayerPassiveDraw, plus BuildDraw for each unbuilt struct, plus
 * PassiveDraw for each online one, ignoring destroyed structs. It is the same
 * derivation v0.21.0's MigrateStructPhantomAggregates used, because the load is
 * derived state and the structs are the only record of what it should be.
 *
 * With repair set it is the v0.24.0 conversion. Every online producer goes
 * offline, and each player's load is assigned the recomputed total less those
 * producers' draw. A player whose booked load already disagreed with the
 * recomputation is logged and corrected rather than aborting the upgrade: the
 * drift predates production, the recomputation is the authority for it, and
 * refusing would halt the chain at the upgrade height over a value the upgrade
 * is about to overwrite anyway. An unfinished build whose start height is zero
 * or in the future cannot carry an opening, so it restarts at the upgrade
 * height for the same reason. Missing source records, invalid producer types
 * and overflowing totals abort before the upgrade cache commits.
 *
 * Without repair it is the production-accounting invariant and reports any
 * difference, including flags and bookings that disagree with the owner rows.
 */
func (k Keeper) auditProductionLoad(ctx sdk.Context, repair bool) error {
	logger := k.logger.With("phase", "auditProductionLoad", "repair", repair)
	cc := k.NewCurrentContext(ctx)
	players := k.GetAllPlayer(ctx)
	expected := make(map[string]uint64, len(players))
	producerDraw := make(map[string]uint64)
	restarted := 0
	for _, player := range players {
		expected[player.Id] = types.PlayerPassiveDraw
	}
	for _, structure := range k.GetAllStruct(ctx) {
		structType, ok := cc.GetStructType(structure.Type)
		if !ok {
			return fmt.Errorf("missing type for %s", structure.Id)
		}
		statusId := GetStructAttributeIDByObjectId(types.StructAttributeType_status, structure.Id)
		status := k.GetStructAttribute(ctx, statusId)
		online := status&uint64(types.StructStateOnline) != 0
		destroyed := status&uint64(types.StructStateDestroyed) != 0
		kind := types.ProductionKind(structType.StructType)
		if kind != 0 {
			if !types.ValidProductionType(structType.StructType) {
				return fmt.Errorf("mixed production type %d", structure.Type)
			}
			if repair && online {
				k.SetStructAttribute(ctx, statusId, status&^uint64(types.StructStateOnline))
			}
			if !repair && online {
				slot := cc.productionOwner(structure.Owner).Slot(kind)
				if destroyed || slot.StructId != structure.Id || slot.Job == nil {
					return fmt.Errorf("orphan production flag %s", structure.Id)
				}
			}
		}
		total, exists := expected[structure.Owner]
		if !exists {
			return fmt.Errorf("missing owner for %s", structure.Id)
		}
		if destroyed {
			continue
		}
		if status&uint64(types.StructStateBuilt) == 0 {
			if repair {
				u := cc.GetStruct(structure.Id)
				u.Structure, u.StructureLoaded = structure, true
				start, action := u.GetBlockStartBuild(), "replaced"
				if height := uint64(ctx.BlockHeight()); start == 0 || start > height {
					logger.Warn("build has no usable start height; restarting it at the upgrade",
						"structId", structure.Id, "start", start, "assigned", height)
					start, action = height, "restarted"
					// Only the struct commits below, so write the attribute here.
					k.SetStructAttribute(ctx, u.BlockStartBuildAttributeId, start)
					restarted++
				}
				if err := u.openBuild(start, action); err != nil {
					return fmt.Errorf("build %s: %w", structure.Id, err)
				}
				u.Commit()
			}
			if structType.StructType.BuildDraw > math.MaxUint64-total {
				return fmt.Errorf("load overflow for %s", structure.Owner)
			}
			total += structType.StructType.BuildDraw
		}
		if online {
			if structType.StructType.PassiveDraw > math.MaxUint64-total {
				return fmt.Errorf("load overflow for %s", structure.Owner)
			}
			total += structType.StructType.PassiveDraw
			if kind != 0 {
				producerDraw[structure.Owner] += structType.StructType.PassiveDraw
			}
		}
		expected[structure.Owner] = total
	}

	repaired := 0
	for _, player := range players {
		loadId := GetGridAttributeIDByObjectId(types.GridAttributeType_structsLoad, player.Id)
		booked := k.GetGridAttribute(ctx, loadId)
		if !repair {
			if booked != expected[player.Id] {
				return fmt.Errorf("player %s booked %d, expected %d", player.Id, booked, expected[player.Id])
			}
			plan, err := cc.productionOwner(player.Id).inspect(booked)
			if err != nil {
				return err
			}
			if plan.fixMirrors != 0 || plan.cancel != 0 {
				return types.ErrProductionRecordInconsistent.Wrapf("pending repair for %s", player.Id)
			}
			continue
		}
		// producerDraw is part of expected by construction, so this cannot wrap.
		want := expected[player.Id] - producerDraw[player.Id]
		if booked != expected[player.Id] {
			logger.Warn("player load disagreed with its structs; assigning the recomputed value",
				"playerId", player.Id, "booked", booked, "expected", expected[player.Id], "assigned", want)
			repaired++
		}
		if booked != want {
			k.SetGridAttribute(ctx, loadId, want)
		}
	}
	if repair {
		logger.Info("production load conversion complete", "players", len(players), "drifted", repaired, "restartedBuilds", restarted)
	}
	return nil
}
