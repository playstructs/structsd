package keeper

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"structs/x/structs/types"
)

/* A production job that outlives its window is settled lazily, the next time
 * its owner's load changes, never by a block hook. Until then three kinds of
 * stored value still describe it: the rig's online bit, the planet's four ore
 * mirrors (12-15) and the owner's raw structsLoad. The project* helpers return
 * what those values mean now. Every getter and query reads through them;
 * TestArch_ProductionMirrorsReadThroughProjection keeps raw reads confined to
 * the production files.
 */

// Attribute ids are "<attribute type>-<object id>", so these prefixes pick out
// the rows a production job mirrors without hardcoding the enum values.
var (
	structStatusIdPrefix      = GetStructAttributeIDByObjectId(types.StructAttributeType_status, fmt.Sprintf("%d-", types.ObjectType_struct))
	playerStructsLoadIdPrefix = GetGridAttributeIDByObjectId(types.GridAttributeType_structsLoad, fmt.Sprintf("%d-", types.ObjectType_player))
	planetMirrorKind          = map[string]uint32{
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreMine, ""):   types.MineKind,
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreMiningActiveQuantity, ""):   types.MineKind,
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreRefine, ""): types.RefineKind,
		GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreRefiningActiveQuantity, ""): types.RefineKind,
	}
)

// projectStatus clears the online bit of a producer whose job is not for the
// current window.
func (cc *CurrentContext) projectStatus(id string, raw uint64) uint64 {
	if raw&uint64(types.StructStateOnline) == 0 || cc.clock() == nil {
		return raw
	}
	rig := cc.GetStruct(id)
	if rig.CheckStruct() != nil {
		return raw
	}
	kind := types.ProductionKind(rig.GetStructType())
	if kind == 0 {
		return raw
	}
	slot := cc.productionOwner(rig.GetOwnerId()).Slot(kind)
	if slot.StructId != id || slot.PlanetId != rig.GetLocationId() || slot.Job == nil || slot.Job.Day != cc.clock().Day {
		return raw &^ uint64(types.StructStateOnline)
	}
	return raw
}

func (cc *CurrentContext) projectStructKey(key string, value uint64) uint64 {
	if !strings.HasPrefix(key, structStatusIdPrefix) {
		return value
	}
	return cc.projectStatus(strings.TrimPrefix(key, GetStructAttributeIDByObjectId(types.StructAttributeType_status, "")), value)
}

// projectPlanetKey zeroes a planet ore mirror unless the owner's job for that
// operation is on this planet and in the current window.
func (cc *CurrentContext) projectPlanetKey(key string, value uint64) uint64 {
	dash := strings.IndexByte(key, '-')
	if dash < 0 {
		return value
	}
	kind, mirrored := planetMirrorKind[key[:dash+1]]
	planetId := key[dash+1:]
	if !mirrored || !ObjectIdHasType(planetId, types.ObjectType_planet) || cc.clock() == nil {
		return value
	}
	planet := cc.GetPlanet(planetId)
	slot := cc.productionOwner(planet.GetOwnerId()).Slot(kind)
	if slot.PlanetId != planetId || slot.Job == nil || slot.Job.Day != cc.clock().Day {
		return 0
	}
	if key == planet.BlockStartOreMineAttributeId || key == planet.BlockStartOreRefineAttributeId {
		return slot.Job.StartHeight
	}
	return 1
}

// projectGridKey discounts expired jobs from a player's raw structsLoad. An
// inconsistent booking reads as saturated load, the same fail-closed answer
// getPowerHeadroom gives.
func (cc *CurrentContext) projectGridKey(key string, value uint64) uint64 {
	if !strings.HasPrefix(key, playerStructsLoadIdPrefix) || cc.clock() == nil {
		return value
	}
	playerId := strings.TrimPrefix(key, GetGridAttributeIDByObjectId(types.GridAttributeType_structsLoad, ""))
	load, err := cc.productionOwner(playerId).discounted(value)
	if err != nil {
		return ^uint64(0)
	}
	return load
}

func (p *ProductionCache) view(kind uint32, u *StructCache) *types.ProductionView {
	cc := p.cc
	day := cc.clock().Day
	s := p.Slot(kind)
	v := &types.ProductionView{PlayerId: p.PlayerId, Kind: kind, Required: cc.clock().Rules.Required(kind), SolvedDay: s.SolvedDay, HasSolved: s.HasSolved, SolvedToday: s.Solved(day), Progress: s.Steps(day), Attempt: s.Attempt}
	if u == nil && s.StructId != "" {
		u = cc.GetStruct(s.StructId)
	}
	v.SubmissionBlocker = "inactive"
	if v.SolvedToday {
		v.ActivationBlocker = "solved_today"
	} else {
		v.NextStep = v.Progress + 1
	}
	if u == nil || u.CheckStruct() != nil {
		if !v.SolvedToday {
			v.ActivationBlocker = "unbound"
		}
		return v
	}
	v.StructId, v.PlanetId = u.ID(), u.GetLocationId()
	if u.ID() != s.StructId {
		v.Progress = 0
		if !v.SolvedToday {
			v.NextStep = 1
		}
	}
	if u.IsDestroyed() {
		v.ActivationBlocker = "destroyed"
		return v
	}
	if !u.IsBuilt() {
		v.ActivationBlocker = "building"
		return v
	}
	planet := cc.GetPlanet(v.PlanetId)
	v.UnderRaid = planet.GetLocationListStart() != ""
	if kind == types.MineKind {
		v.HasOre = !planet.IsEmptyOfOre()
	} else {
		v.HasOre = u.GetOwner().HasStoredOre()
	}
	if !planet.IsActive() || u.GetOwner().GetPlanetId() != v.PlanetId || planet.GetOwnerId() != p.PlayerId ||
		!planetSlotMatches(planet.GetPlanet(), u.GetStruct()) {
		v.ActivationBlocker = "invalid_location"
		return v
	}
	if v.SolvedToday {
		return v
	}
	if s.StructId != "" && s.StructId != u.ID() {
		v.ActivationBlocker = "bound_elsewhere"
		return v
	}
	if !v.HasOre {
		v.ActivationBlocker = "no_ore"
	}
	if u.IsOnline() && s.Job != nil && s.Job.Day == day {
		v.Online = true
		v.Job = s.Job
		v.FirstLegalHeight = s.Job.StartHeight + 1
		v.ActivationBlocker = "active"
		v.SubmissionBlocker = ""
		switch {
		case v.UnderRaid:
			v.SubmissionBlocker = "under_raid"
		case !v.HasOre:
			v.SubmissionBlocker = "no_ore"
		case !validJobChallenge(cc.clock(), p.PlayerId, kind, s):
			v.SubmissionBlocker = "invalid_challenge"
		case cc.window().Height <= s.Job.StartHeight:
			v.SubmissionBlocker = "activation_block"
		}
	}
	return v
}

func (k Keeper) productionQuery(ctx context.Context) (*CurrentContext, error) {
	cc := k.NewCurrentContext(ctx)
	if !cc.clock().Valid() {
		return nil, status.Error(codes.FailedPrecondition, "production clock unavailable at selected height")
	}
	return cc, nil
}

func (k Keeper) Production(ctx context.Context, r *types.QueryProductionRequest) (*types.QueryProductionResponse, error) {
	if r == nil || !types.IsCanonicalObjectID(r.StructId, types.ObjectType_struct) {
		return nil, status.Error(codes.InvalidArgument, "invalid struct id")
	}
	cc, err := k.productionQuery(ctx)
	if err != nil {
		return nil, err
	}
	u := cc.GetStruct(r.StructId)
	if u.CheckStruct() != nil {
		return nil, status.Error(codes.NotFound, "struct not found")
	}
	if !types.ValidProductionType(u.GetStructType()) {
		return nil, status.Error(codes.InvalidArgument, "not a producer")
	}
	p := cc.productionOwner(u.GetOwnerId())
	if p.readErr != nil {
		return nil, status.Error(codes.DataLoss, p.readErr.Error())
	}
	return &types.QueryProductionResponse{Window: cc.window(), Production: p.view(types.ProductionKind(u.GetStructType()), u)}, nil
}

func (k Keeper) ProductionByPlayer(ctx context.Context, r *types.QueryProductionByPlayerRequest) (*types.QueryProductionByPlayerResponse, error) {
	if r == nil || !types.IsCanonicalObjectID(r.PlayerId, types.ObjectType_player) {
		return nil, status.Error(codes.InvalidArgument, "invalid player id")
	}
	cc, err := k.productionQuery(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = cc.GetExistingPlayer(r.PlayerId); err != nil {
		return nil, status.Error(codes.NotFound, "player not found")
	}
	p := cc.productionOwner(r.PlayerId)
	if p.readErr != nil {
		return nil, status.Error(codes.DataLoss, p.readErr.Error())
	}
	return &types.QueryProductionByPlayerResponse{Window: cc.window(), Mine: p.view(types.MineKind, nil), Refine: p.view(types.RefineKind, nil)}, nil
}

func (k Keeper) ProductionWindow(ctx context.Context, r *types.QueryProductionWindowRequest) (*types.QueryProductionWindowResponse, error) {
	if r == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}
	cc, err := k.productionQuery(ctx)
	if err != nil {
		return nil, err
	}
	return &types.QueryProductionWindowResponse{Window: cc.window()}, nil
}
