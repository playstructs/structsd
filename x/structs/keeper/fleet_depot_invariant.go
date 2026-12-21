package keeper

import (
	"context"
	"fmt"

	"cosmossdk.io/store/prefix"
	"github.com/cosmos/cosmos-sdk/runtime"

	"structs/x/structs/types"
)

// AuditFleetDepots is a full-state check for the upgrade and on-demand
// invariants only. An empty depot still needs an account and a connected
// empty depot still occupies a share. A brownout is valid.
func (k Keeper) AuditFleetDepots(ctx context.Context) error {
	cc := k.NewCurrentContext(ctx)
	owners, err := k.GetVaultOwnersForExport(ctx)
	if err != nil {
		return err
	}
	// A restart can preserve an unresolved migration exception. Keep it
	// visible to operators until the depot and its vault have been repaired.
	skipped := k.skippedDepotStore(ctx).Iterator(nil, nil)
	defer skipped.Close()
	if skipped.Valid() {
		return fmt.Errorf("guild %s: fleet depot skipped at migration", skipped.Key())
	}
	vaults := map[string]bool{}
	for _, id := range owners {
		if types.IsDepot(id) {
			vaults[id] = true
		}
	}
	connections := map[string]uint64{}
	links := map[string]bool{}
	guilds := k.GetAllGuild(ctx)
	for _, g := range guilds {
		id := types.DepotID(g.Id)
		d, err := cc.GetExistingFleetDepot(id)
		if err != nil {
			return fmt.Errorf("guild %s: %w", g.Id, err)
		}
		if !vaults[id] || d.GetOwnerId() != g.Id {
			return fmt.Errorf("missing fleet depot vault for %s", g.Id)
		}
		if _, err := d.draw(); err != nil {
			return err
		}
		if station := d.depot.SubstationId; station != "" {
			if _, err := d.supply(); err != nil {
				return err
			}
			links[station+"/"+id] = true
			connections[station]++
		}
	}
	rows := k.depotStore(ctx, "").Iterator(nil, nil)
	defer rows.Close()
	for ; rows.Valid(); rows.Next() {
		if cc.fleetDepots[string(rows.Key())] == nil {
			return fmt.Errorf("unexpected fleet depot %s", rows.Key())
		}
	}
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte(types.FleetDepotStationPrefix))
	it := store.Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		if !links[string(it.Key())] {
			return fmt.Errorf("unexpected fleet depot index %s", it.Key())
		}
	}
	for _, s := range k.GetAllSubstation(ctx) {
		want := connections[s.Id] + uint64(len(k.GetAllPlayerIdBySubstationIndex(ctx, s.Id)))
		if got := cc.GetSubstation(s.Id).GetConnectionCount(); got != want {
			return fmt.Errorf("station %s has %d connections, expected %d", s.Id, got, want)
		}
	}
	return nil
}
