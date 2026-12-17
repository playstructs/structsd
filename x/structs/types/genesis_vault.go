package types

import (
	"fmt"
	"strconv"
	"strings"
)

// ValidateVaultOwners checks vault and recovery ownership so direct module imports
// can enforce it even when callers have not run the full genesis validator.
func (gs GenesisState) ValidateVaultOwners() error {
	if len(gs.VaultOwnerList) == 0 && len(gs.ProviderRecoveries) == 0 {
		return nil
	}
	owners := make(map[string]bool, len(gs.PlayerList)+len(gs.GuildList))
	for _, player := range gs.PlayerList {
		kind, _, err := ParseAssetOwnerID(player.Id)
		owners[player.Id] = err == nil && kind == ObjectType_player
	}
	for _, guild := range gs.GuildList {
		kind, _, err := ParseAssetOwnerID(guild.Id)
		owners[guild.Id] = err == nil && kind == ObjectType_guild
	}
	seen := make(map[string]bool, len(gs.VaultOwnerList))
	for _, id := range gs.VaultOwnerList {
		owner := id
		if IsDepot(id) {
			guild, err := DepotGuild(id)
			if err != nil { return err }
			owner = guild
		} else if _, _, err := ParseAssetOwnerID(id); err != nil {
			return err
		}
		if !owners[owner] {
			return NewObjectNotFoundError("vault_owner", id)
		}
		if seen[id] {
			return NewParameterValidationError("vault_owner", 0, "duplicate")
		}
		seen[id] = true
	}
	if len(gs.ProviderRecoveries) != 0 {
		used := make(map[string]bool)
		for _, p := range gs.ProviderList {
			used[p.Id] = true
		}
		for _, r := range gs.ProviderRecoveries {
			_, suffix, _ := strings.Cut(r.ProviderId, "-")
			index, err := strconv.ParseUint(suffix, 10, 64)
			if err != nil || index == 0 || index >= gs.ProviderCount ||
				r.ProviderId != fmt.Sprintf("%d-%d", ObjectType_provider, index) ||
				used[r.ProviderId] || !owners[r.OwnerId] {
				return NewParameterValidationError("provider_recovery", index, "invalid_owner_or_provider")
			}
			used[r.ProviderId] = true
		}
	}
	return nil
}
