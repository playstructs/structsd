package keeper

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"math"
	"math/bits"

	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"structs/x/structs/types"
)

func emitHashSuccess(ctx sdk.Context, creator, category, id, planet string, work uint64) {
	emitProduction(ctx, hashSuccessEvent(creator, category, id, planet, work))
}

func hashSuccessEvent(creator, category, id, planet string, work uint64) *types.EventHashSuccess {
	limit := uint64(math.MaxUint64) / work
	required := uint32(bits.LeadingZeros64(limit))
	return &types.EventHashSuccess{EventHashSuccessDetail: &types.EventHashSuccessDetail{
		CallerAddress: creator, Category: category, ObjectId: id, PlanetId: planet, Difficulty: uint64(required / 4),
		ProofVersion: types.ProofVersion, RequiredBits: required, Work: work, Limit: limit,
	}}
}

func opening(ctx sdk.Context, start uint64) *types.WorkOpening {
	header := ctx.HeaderHash()
	if len(header) != 32 && ctx.ExecMode() == sdk.ExecModeSimulate {
		header = make([]byte, 32)
	}
	if len(header) != 32 || ctx.ChainID() == "" || ctx.BlockHeight() <= 0 || start == 0 || start > uint64(ctx.BlockHeight()) {
		return nil
	}
	return &types.WorkOpening{StartHeight: start, Header: bytes.Clone(header)}
}

func workView(ctx sdk.Context, category, id, planet string) *types.WorkView {
	return &types.WorkView{Category: category, ObjectId: id, PlanetId: planet, Height: uint64(max(ctx.BlockHeight(), 0)), ProofVersion: types.ProofVersion, OpeningBits: types.OpeningBits, Status: "closed"}
}

func priceWork(v *types.WorkView, o *types.WorkOpening, start uint64, challenge []byte, r uint64) {
	v.WorkRange = r
	v.StartHeight = start
	if !o.Valid() || o.StartHeight != start || len(challenge) != 32 || r < 2 || start > v.Height {
		v.Status = "invalid"
		return
	}
	v.Challenge = challenge
	v.FirstLegalHeight = types.FirstLegalHeight(start, r)
	v.RequiredBits, v.Work = types.TimedTarget(start, v.Height, r)
	v.Status = "waiting"
	if v.Work != 0 {
		v.Status = "eligible"
		v.Limit = math.MaxUint64 / v.Work
	}
}

// checkWork prices a submission exactly as the query reports the job, and says
// whether a refusal is about timing or about the proof itself.
func checkWork(v *types.WorkView, proof, nonce string) error {
	failure := types.NewWorkFailureError(v.Category, v.ObjectId, hex.EncodeToString(v.Challenge)).WithPlanet(v.PlanetId)
	switch {
	case v.Status == "waiting":
		failure.OpensAt = v.FirstLegalHeight
		return failure.WithReason("not_open")
	case v.Status != "eligible":
		return failure.WithReason("no_open_job")
	case !types.CheckWorkProof(v.Challenge, v.Work, proof, nonce):
		return failure.WithReason("proof_rejected")
	}
	return nil
}

func (u *StructCache) buildWork() *types.WorkView {
	ctx := sdk.UnwrapSDKContext(u.CC.ctx)
	v := workView(ctx, "build", u.ID(), "")
	if u.IsBuilt() || u.IsDestroyed() {
		return v
	}
	s := u.GetStruct()
	t, ok := u.CC.GetStructType(s.Type)
	if !ok {
		v.Status = "invalid"
		return v
	}
	priceWork(v, s.BuildOpening, u.GetBlockStartBuild(), s.BuildChallenge(ctx.ChainID()), t.StructType.BuildDifficulty)
	return v
}

func (p *PlanetCache) raidWork(id string) *types.WorkView {
	ctx := sdk.UnwrapSDKContext(p.CC.ctx)
	v := workView(ctx, "raid", id, p.ID())
	v.DisplayedShield = p.GetPlanetaryShield()
	v.WorkRange = types.RaidRange(v.DisplayedShield)
	if id == "" || p.GetLocationListStart() != id || p.GetBlockStartRaid() == 0 {
		return v
	}
	planet := p.GetPlanet()
	priceWork(v, planet.RaidOpening, p.GetBlockStartRaid(), planet.RaidChallenge(ctx.ChainID(), id), v.WorkRange)
	return v
}

func (k Keeper) BuildWork(ctx context.Context, r *types.QueryBuildWorkRequest) (*types.WorkView, error) {
	if r == nil || !types.IsCanonicalObjectID(r.StructId, types.ObjectType_struct) {
		return nil, status.Error(codes.InvalidArgument, "invalid struct")
	}
	u := k.NewCurrentContext(ctx).GetStruct(r.StructId)
	if !u.LoadStruct() {
		return nil, status.Error(codes.NotFound, "unknown struct")
	}
	return u.buildWork(), nil
}

func (k Keeper) RaidWork(ctx context.Context, r *types.QueryRaidWorkRequest) (*types.WorkView, error) {
	if r == nil || !types.IsCanonicalObjectID(r.FleetId, types.ObjectType_fleet) {
		return nil, status.Error(codes.InvalidArgument, "invalid fleet")
	}
	cc := k.NewCurrentContext(ctx)
	// FleetCache.LoadFleet provisions a new fleet on a miss. Queries never do that.
	f, found := k.GetFleet(ctx, r.FleetId)
	if !found {
		return nil, status.Error(codes.NotFound, "unknown fleet")
	}
	v := workView(sdk.UnwrapSDKContext(ctx), "raid", f.Id, f.LocationId)
	if f.Status != types.FleetStatus_away || f.LocationType != types.ObjectType_planet {
		return v, nil
	}
	p := cc.GetPlanet(f.LocationId)
	if !p.LoadPlanet() || p.Planet.Owner == f.Owner || !p.IsActive() || p.GetOwner().GetPlanetId() != p.ID() {
		return v, nil
	}
	// Shown while queued or shielded too, so a raider can price the job early.
	v.DisplayedShield = p.GetPlanetaryShield()
	v.WorkRange = types.RaidRange(v.DisplayedShield)
	if f.LocationListForward != "" || p.GetLocationListStart() != f.Id {
		v.Status = "queued"
		return v, nil
	}
	if !p.IsDefenderCommandStructVulnerable() {
		return v, nil
	}
	return p.raidWork(f.Id), nil
}

func announceWork(ctx context.Context, action string, v *types.WorkView) {
	emitProduction(ctx, &types.EventWork{Action: action, Job: v})
}

func (u *StructCache) openBuild(start uint64, action string) error {
	ctx := sdk.UnwrapSDKContext(u.CC.ctx)
	o := opening(ctx, start)
	if o == nil || u.Structure.Type == 0 || !types.IsCanonicalObjectID(u.ID(), types.ObjectType_struct) || !types.IsCanonicalObjectID(u.GetOwnerId(), types.ObjectType_player) {
		return types.ErrInvalidParameters.Wrap("invalid build opening header")
	}
	u.Structure.BuildOpening = o
	u.Changed = true
	u.CC.SetStructAttribute(u.BlockStartBuildAttributeId, start)
	announceWork(ctx, action, u.buildWork())
	return nil
}

func (u *StructCache) closeBuild(action string) {
	if u.Structure.BuildOpening != nil {
		u.Structure.BuildOpening = nil
		u.Changed = true
		announceWork(u.CC.ctx, action, workView(sdk.UnwrapSDKContext(u.CC.ctx), "build", u.ID(), ""))
	}
	u.CC.ClearStructAttribute(u.BlockStartBuildAttributeId)
}

func (p *PlanetCache) announceRaid(action string) {
	if p.GetPlanet().RaidOpening != nil && p.Planet.LocationListStart != "" {
		announceWork(p.CC.ctx, action, p.raidWork(p.Planet.LocationListStart))
	}
}

// InitChain has no authenticated block hash. Only genesis import can enqueue
// these ids. Consume the ordered list once, even at a non-one initial height.
var pendingBuildKey = []byte("Work/genesisBuilds")

func (k Keeper) RestartGenesisBuilds(ctx sdk.Context) error {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	ids := store.Get(pendingBuildKey)
	if len(ids) == 0 {
		return nil
	}
	cc := k.NewCurrentContext(ctx)
	for _, id := range bytes.Split(ids, []byte{0}) {
		u := cc.GetStruct(string(id))
		if !u.LoadStruct() || u.IsDestroyed() || u.IsBuilt() {
			return fmt.Errorf("invalid pending build %s", id)
		}
		if err := u.openBuild(uint64(ctx.BlockHeight()), "restarted"); err != nil {
			return err
		}
	}
	cc.CommitAll()
	store.Delete(pendingBuildKey)
	return nil
}

func (k Keeper) QueueGenesisBuilds(ctx sdk.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	var b bytes.Buffer
	for i, id := range ids {
		if !types.IsCanonicalObjectID(id, types.ObjectType_struct) {
			panic("invalid genesis build id")
		}
		if i != 0 {
			b.WriteByte(0)
		}
		b.WriteString(id)
	}
	runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)).Set(pendingBuildKey, b.Bytes())
}

// The upgrade handler's cache makes these replacements atomic with producer
// conversion. No visitor moves. Only proof material changes for a live job.
func (k Keeper) migrateRaidOpenings(ctx sdk.Context) error {
	cc := k.NewCurrentContext(ctx)
	for _, planet := range k.GetAllPlanet(ctx) {
		if planet.LocationListStart == "" || planet.Status != types.PlanetStatus_active {
			continue
		}
		p := cc.GetPlanet(planet.Id)
		p.Planet, p.PlanetLoaded, p.storedOwner = planet, true, planet.Owner
		start := p.GetBlockStartRaid()
		if start == 0 {
			continue
		}
		action := "replaced"
		if height := uint64(ctx.BlockHeight()); start > height {
			k.logger.Warn("raid start is in the future; restarting it at the upgrade",
				"planetId", planet.Id, "start", start, "assigned", height)
			start, action = height, "restarted"
			cc.SetPlanetAttribute(p.BlockStartRaidAttributeId, start)
		}
		p.Planet.RaidOpening = opening(ctx, start)
		if !p.Planet.RaidOpening.Valid() || p.Planet.RaidChallenge(ctx.ChainID(), planet.LocationListStart) == nil {
			return fmt.Errorf("invalid raid opening for %s", planet.Id)
		}
		p.Changed = true
		p.announceRaid(action)
	}
	cc.CommitAll()
	return nil
}
