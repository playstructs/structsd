package keeper

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"cosmossdk.io/store/prefix"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func depotError(reason string) error {
	return types.NewFleetDepotError(reason)
}

func (k Keeper) depotStore(ctx context.Context, station string) prefix.Store {
	key := types.FleetDepotPrefix
	if station != "" {
		key = types.FleetDepotStationPrefix + station + "/"
	}
	return prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte(key))
}

func (k Keeper) skippedDepotStore(ctx context.Context) prefix.Store {
	return prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte(types.FleetDepotSkippedPrefix))
}

type FleetDepotCache struct {
	cc           *CurrentContext
	guild        *GuildCache
	depot        types.FleetDepot
	address      sdk.AccAddress
	dirty        bool
	vaultChecked bool
	// stored is the station link persisted in the index. The link is written
	// with the depot row at commit, so a context whose writes are dropped
	// drops both together.
	stored string
}

func (d *FleetDepotCache) ID() string { return d.depot.Id }

func (d *FleetDepotCache) GetOwnerId() string { return d.guild.ID() }

func (d *FleetDepotCache) GetOwner() *PlayerCache { return d.guild.GetOwner() }

func (d *FleetDepotCache) CanAllocateAsSourceBy(*PlayerCache) error {
	return depotError("not_grid_source")
}

func (d *FleetDepotCache) IsChanged() bool { return d.dirty }

func (d *FleetDepotCache) Commit() {
	if !d.dirty {
		return
	}
	d.cc.k.depotStore(d.cc.ctx, "").Set([]byte(d.ID()), d.cc.k.cdc.MustMarshal(&d.depot))
	if next := d.depot.SubstationId; next != d.stored {
		if d.stored != "" {
			d.cc.k.depotStore(d.cc.ctx, d.stored).Delete([]byte(d.ID()))
		}
		if next != "" {
			d.cc.k.depotStore(d.cc.ctx, next).Set([]byte(d.ID()), []byte{1})
		}
		d.stored = next
	}
	d.dirty = false
}

// linkedTo reads the station index through this cache, so an operation sees
// its own uncommitted connection change.
func (d *FleetDepotCache) linkedTo(station string) bool {
	if d.stored != d.depot.SubstationId {
		return station == d.depot.SubstationId
	}
	return d.cc.k.depotStore(d.cc.ctx, station).Has([]byte(d.ID()))
}

// pendingLink reports an uncommitted connection change in this context.
func (d *FleetDepotCache) pendingLink() bool { return d.stored != d.depot.SubstationId }

func (cc *CurrentContext) bindDepot(row types.FleetDepot) (*FleetDepotCache, error) {
	if err := row.Validate(); err != nil {
		return nil, err
	}
	owner, _ := types.DepotGuild(row.Id)
	g := cc.GetGuild(owner)
	if g.CheckGuild() != nil || g.Guild.Id != owner {
		return nil, depotError("missing_guild")
	}
	address, _ := types.VaultAddress(row.Id)
	d := &FleetDepotCache{cc: cc, guild: g, depot: row, address: address, stored: row.SubstationId}
	cc.fleetDepots[row.Id] = d
	return d, nil
}

func (cc *CurrentContext) GetExistingFleetDepot(id string) (*FleetDepotCache, error) {
	if cached := cc.fleetDepots[id]; cached != nil {
		return cached, nil
	}
	if _, err := types.DepotGuild(id); err != nil {
		return nil, err
	}
	bz := cc.k.depotStore(cc.ctx, "").Get([]byte(id))
	if bz == nil {
		return nil, types.NewObjectNotFoundError("fleet_depot", id)
	}
	var row types.FleetDepot
	if cc.k.cdc.Unmarshal(bz, &row) != nil || row.Id != id {
		return nil, depotError("corrupt_record")
	}
	return cc.bindDepot(row)
}

func (d *FleetDepotCache) snapshot() *types.EventFleetDepot {
	row := d.depot
	row.Listings = slices.Clone(row.Listings)
	return &types.EventFleetDepot{Depot: &row, GuildId: d.guild.ID(), Denom: d.guild.GetBankDenom()}
}

func (cc *CurrentContext) createDepot(row types.FleetDepot, publish bool) error {
	id := row.Id
	if cc.fleetDepots[id] != nil || cc.k.depotStore(cc.ctx, "").Has([]byte(id)) {
		return depotError("already_exists")
	}
	d, err := cc.bindDepot(row)
	if err != nil {
		return err
	}
	if _, err = d.draw(); err != nil {
		return err
	}
	if err = d.provision(); err != nil {
		return err
	}
	if row.SubstationId != "" {
		station, err := cc.GetExistingSubstation(row.SubstationId)
		if err != nil {
			return err
		}
		if station.GetConnectionCount() == math.MaxUint64 {
			return depotError("connection_overflow")
		}
		station.ConnectionCountIncrement(1)
	}
	d.stored = "" // A new depot has no link stored; Commit writes it.
	d.dirty = true
	if publish {
		cc.actionEvents = append(cc.actionEvents, d.snapshot())
	}
	return nil
}

func (k Keeper) ImportFleetDepots(ctx context.Context, gs types.GenesisState) error {
	return k.initFleetDepots(ctx, gs.GuildList, gs.FleetDepotList, gs.SkippedFleetDepotGuilds, false)
}

func (k Keeper) InitFleetDepots(ctx context.Context, guilds []types.Guild, rows []types.FleetDepot, publish bool) error {
	if err := k.initFleetDepots(ctx, guilds, rows, nil, publish); err != nil {
		return err
	}
	// An explicit repair clears the exception only after provisioning succeeds.
	store := k.skippedDepotStore(ctx)
	for _, g := range guilds {
		if store.Has([]byte(g.Id)) {
			store.Delete([]byte(g.Id))
		}
	}
	return nil
}

func (k Keeper) initFleetDepots(ctx context.Context, guilds []types.Guild, rows []types.FleetDepot, skippedGuilds []string, publish bool) error {
	byID := map[string]types.FleetDepot{}
	if covered := len(rows) + len(skippedGuilds); covered != 0 && covered != len(guilds) {
		return depotError("incomplete_export")
	}
	for _, r := range rows {
		if _, duplicate := byID[r.Id]; duplicate {
			return depotError("duplicate_depot")
		}
		byID[r.Id] = r
	}
	// Restore only the exceptions checked by ValidateDepots. Do not retry
	// provisioning on restart, even if the conflicting account has changed.
	skipped := make(map[string]bool, len(skippedGuilds))
	for _, id := range skippedGuilds {
		skipped[id] = true
	}
	ids := make([]string, 0, len(guilds)-len(skippedGuilds))
	for _, g := range guilds {
		if !skipped[g.Id] {
			ids = append(ids, g.Id)
		}
	}
	slices.Sort(ids)
	cc := k.NewCurrentContext(ctx)
	for _, g := range ids {
		row, ok := byID[types.DepotID(g)]
		if !ok {
			if len(rows) != 0 || len(skippedGuilds) != 0 {
				return depotError("missing_depot")
			}
			row = types.NewFleetDepot(g)
		}
		if err := cc.createDepot(row, publish); err != nil {
			return fmt.Errorf("guild %s: %w", g, err)
		}
	}
	if err := cc.CommitAll(); err != nil {
		return err
	}
	if len(skippedGuilds) != 0 {
		store := k.skippedDepotStore(ctx)
		for _, id := range skippedGuilds {
			store.Set([]byte(id), []byte{1})
		}
	}
	return nil
}

func (k Keeper) GetAllFleetDepots(ctx context.Context) (out []types.FleetDepot) {
	it := k.depotStore(ctx, "").Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		var d types.FleetDepot
		k.cdc.MustUnmarshal(it.Value(), &d)
		if d.Id != string(it.Key()) || d.Validate() != nil {
			panic("invalid fleet depot")
		}
		out = append(out, d)
	}
	return
}

func (k Keeper) GetSkippedFleetDepotGuilds(ctx context.Context) (guilds []string) {
	it := k.skippedDepotStore(ctx).Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		guilds = append(guilds, string(it.Key()))
	}
	return guilds
}

func (k Keeper) recordSkippedFleetDepot(ctx context.Context, guild string) {
	id := types.DepotID(guild)
	address, err := types.VaultAddress(id)
	if err != nil || k.depotStore(ctx, "").Has([]byte(id)) {
		return
	}
	k.skippedDepotStore(ctx).Set([]byte(guild), []byte{1})

	// A reverse entry for a different derived address is already rejected by
	// GetVaultOwner and would otherwise make export impossible. Clear only that
	// stray key. Leave the real vault, the conflicting account and its funds alone.
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	key := append([]byte(types.VaultOwnerKey), address...)
	if raw := store.Get(key); raw != nil {
		owner := string(raw)
		if expected, err := types.VaultAddress(owner); err == nil && !expected.Equals(address) {
			k.Logger().Error("cleared mismatched vault index at skipped fleet depot", "guildId", guild, "ownerId", owner)
			store.Delete(key)
		}
	}
}

// Full scans are restricted to the coordinated migration. A Struct grant never
// authorizes a player-level action and must not become a broader grant.
//
// An upgrade handler's error halts the chain, so nothing here refuses: a row
// the depot rules cannot accept is repaired or left out and reported. The
// defense limit needs no check here, because a sale refuses a ship above it.
func (k Keeper) MigrateFleetDepots(ctx context.Context) {
	logger := k.Logger().With("phase", "fleet_depots")
	reserved := uint64(types.StructStateShippedIn | types.StructStateShippedOut)
	for _, a := range k.GetAllStructAttributeExport(ctx) {
		if strings.HasPrefix(a.AttributeId, "1-5-") && a.Value&reserved != 0 {
			// No release before this one set these bits, so they carry no meaning.
			logger.Error("cleared reserved depot status bits", "attributeId", a.AttributeId, "status", a.Value)
			if err := k.SetStructAttribute(ctx, a.AttributeId, a.Value&^reserved); err != nil {
				logger.Error("could not clear reserved depot status bits", "attributeId", a.AttributeId, "error", err)
			}
		}
	}
	// A grant on a depot that does not exist yet would hand authority over it
	// to whoever wrote the row, so a reserved row is cleared rather than kept.
	for _, r := range k.GetAllPermissionExport(ctx) {
		if types.IsDepot(r.PermissionId) {
			logger.Error("cleared permission on reserved depot id", "permissionId", r.PermissionId)
			k.PermissionClearAll(ctx, []byte(r.PermissionId))
		} else if strings.HasPrefix(r.PermissionId, "5-") {
			k.PermissionClearAll(ctx, []byte(r.PermissionId))
		}
	}
	for _, r := range k.GetAllGuildRankPermissionExport(ctx) {
		if types.IsDepot(r.ObjectId) {
			logger.Error("cleared rank permission on reserved depot id", "objectId", r.ObjectId)
			k.ClearPermissionGuildRankByObject(ctx, r.ObjectId, math.MaxInt)
		} else if strings.HasPrefix(r.ObjectId, "5-") {
			k.ClearPermissionGuildRankByObject(ctx, r.ObjectId, math.MaxInt)
		}
	}
	// One guild per branch, so a guild that cannot take a depot keeps none and
	// the others are unaffected. Sorting by id fixes the account numbers.
	guilds := k.GetAllGuild(ctx)
	slices.SortFunc(guilds, func(a, b types.Guild) int { return strings.Compare(a.Id, b.Id) })
	for _, g := range guilds {
		branch, write := sdk.UnwrapSDKContext(ctx).CacheContext()
		if err := k.InitFleetDepots(branch, []types.Guild{g}, nil, true); err != nil {
			logger.Error("guild left without a fleet depot", "guildId", g.Id, "error", err)
			k.recordSkippedFleetDepot(ctx, g.Id)
			continue
		}
		write()
	}
	if err := k.AuditFleetDepots(ctx); err != nil {
		logger.Error("fleet depot audit failed after migration", "error", err)
	}
}

func (d *FleetDepotCache) listing(id uint64) (*types.FleetDepotListing, error) {
	if types.DepotWork(id) == 0 {
		return nil, depotError("unsupported_type")
	}
	return &d.depot.Listings[id-2], nil
}

func (d *FleetDepotCache) unit(id uint64) (uint64, error) {
	t, ok := d.cc.GetStructType(id)
	if !ok || types.DepotWork(id) == 0 || t.StructType.Id != id || t.StructType.Category != types.ObjectType_fleet ||
		t.StructType.PassiveDraw == 0 || t.StructType.PassiveDraw > math.MaxUint64/4 {
		return 0, depotError("invalid_catalog")
	}
	return t.StructType.PassiveDraw * 4, nil
}

func (d *FleetDepotCache) draw() (uint64, error) {
	var sum uint64
	for _, r := range d.depot.Listings {
		if r.Stock == 0 {
			continue
		}
		unit, err := d.unit(r.TypeId)
		if err != nil {
			return 0, err
		}
		if r.Stock > (math.MaxUint64-sum)/unit {
			return 0, depotError("draw_overflow")
		}
		sum += unit * r.Stock
	}
	return sum, nil
}

func (d *FleetDepotCache) supply() (uint64, error) {
	id := d.depot.SubstationId
	if id == "" {
		return 0, nil
	}
	station, err := d.cc.GetExistingSubstation(id)
	if err != nil || station.GetConnectionCount() == 0 || !d.linkedTo(id) {
		return 0, depotError("broken_station_link")
	}
	return station.GetConnectionCapacity(), nil
}

func deficit(draw, supply uint64) uint64 {
	if supply >= draw {
		return 0
	}
	return draw - supply
}

func (d *FleetDepotCache) connect(next, reason, actor string) error {
	cc := d.cc
	old := d.depot.SubstationId
	if old == next {
		return depotError("unchanged_station")
	}
	before, err := d.supply()
	if err != nil {
		return err
	}
	var dest *SubstationCache
	if next != "" {
		dest, err = cc.GetExistingSubstation(next)
		if err != nil {
			return err
		}
		if err = dest.CheckAcceptingConnections(); err != nil {
			return err
		}
		if dest.GetConnectionCount() == math.MaxUint64 || d.linkedTo(next) {
			return depotError("invalid_destination")
		}
	}
	if old != "" {
		cc.GetSubstation(old).ConnectionCountDecrement(1)
	}
	var after uint64
	if dest != nil {
		dest.ConnectionCountIncrement(1)
		after = dest.GetConnectionCapacity()
	}
	d.depot.SubstationId = next
	d.dirty = true
	caller := ""
	if actor != "" {
		caller = cc.SignerAddress()
	}
	cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotConnection{
		EventFleetDepotConnectionDetail: &types.EventFleetDepotConnectionDetail{
			DepotId: d.ID(), GuildId: d.guild.ID(), Reason: reason, PlayerId: actor,
			CallerAddress: caller, OldSubstationId: old, NewSubstationId: next, SupplyBefore: before,
			SupplyAfter: after,
		},
	})
	return nil
}

func (s *SubstationCache) detachDepots(limit int) (int, bool) {
	cc := s.CC
	store := cc.k.depotStore(cc.ctx, s.ID())
	it := store.Iterator(nil, nil)
	var ids []string
	for ; it.Valid() && len(ids) < limit; it.Next() {
		ids = append(ids, string(it.Key()))
	}
	more := it.Valid()
	it.Close()
	for i, id := range ids {
		d, err := cc.GetExistingFleetDepot(id)
		if err != nil {
			if !cc.k.depotStore(cc.ctx, "").Has([]byte(id)) {
				store.Delete([]byte(id))
				continue
			}
			return i + 1, true
		}
		if d.depot.SubstationId != s.ID() {
			// A change pending in this context removes the row at commit.
			if !d.pendingLink() {
				store.Delete([]byte(id))
			}
			continue
		}
		if err = d.connect("", "stationClosed", ""); err != nil {
			return i + 1, true
		}
	}
	return len(ids), more
}
