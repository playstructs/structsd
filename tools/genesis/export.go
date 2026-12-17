package main

import (
	"encoding/json"
	"fmt"

	"structs/x/structs/types"
)

// Project only the fields used in the inventory. Older exports predate vaults,
// depots and provider recoveries. An export, never this projection, is the
// source of truth for a subsequent build.
type export struct {
	Chain  string      `json:"chain_id"`
	Height json.Number `json:"initial_height"`
	State  struct {
		Structs game
		Bank    struct {
			Supply   []coin
			Balances []struct {
				Address string
				Coins   []coin
			}
		}
		Auth struct {
			Accounts []struct {
				Type    string `json:"@type"`
				Name    string
				Base    struct{ Address string } `json:"base_account"`
				Vesting struct {
					Base struct{ Address string } `json:"base_account"`
				} `json:"base_vesting_account"`
			}
		}
		Staking struct {
			Params struct {
				Bond string `json:"bond_denom"`
			}
			Validators  []validator
			Delegations []delegation
			Unbonding   []struct {
				Delegator string `json:"delegator_address"`
				Validator string `json:"validator_address"`
				Entries   []struct{ Balance string }
			} `json:"unbonding_delegations"`
			Redelegations []struct {
				Delegator   string `json:"delegator_address"`
				Source      string `json:"validator_src_address"`
				Destination string `json:"validator_dst_address"`
			}
		}
	} `json:"app_state"`
}

type coin struct{ Denom, Amount string }
type validator struct {
	Operator string `json:"operator_address"`
	Tokens   string
	Shares   string `json:"delegator_shares"`
	Status   string
	Jailed   bool
}
type delegation struct {
	Delegator string `json:"delegator_address"`
	Validator string `json:"validator_address"`
	Shares    string
}
type player struct {
	ID, Index, Name, PrimaryAddress, GuildID, GuildRank, SubstationID, FleetID string
}
type guild struct{ ID, Owner, PrimaryReactorID, EntrySubstationID, Name string }
type reactor struct{ ID, Owner, Validator, GuildID string }
type station struct {
	ID, Owner string
	Deleting  bool `json:"deletion_pending"`
}
type allocation struct{ ID, SourceObjectID, DestinationID, Controller, Type string }
type provider struct {
	ID, Owner, SubstationID string
	CollateralReserve       string
	ReserveSetAside         bool
}
type agreement struct{ ID, Owner, ProviderID, AllocationID, Capacity, StartBlock, EndBlock string }
type infusion struct {
	OwnerID, PlayerID, DestinationID, Address string
	Fuel                                      uint64 `json:",string"`
}
type rankGrant struct{ ObjectID, GuildID, Rank, Permissions string }
type game struct {
	ProductionVersion       *uint32
	PlayerList              []player
	GuildList               []guild
	FleetList               []struct{ ID, Owner string }
	PlanetList              []struct{ ID string }
	StructList              []struct{ ID, Owner string }
	AddressList             []struct{ Address, PlayerIndex string }
	VaultOwnerList          []string
	PermissionList          []struct{ PermissionID, Value string }
	GuildRankPermissionList []rankGrant
	GridList                []struct {
		AttributeID string
		Value       uint64 `json:",string"`
	}
	ReactorList        []reactor
	SubstationList     []station
	AllocationList     []allocation
	ProviderList       []provider
	AgreementList      []agreement
	ProviderRecoveries []struct{ ProviderID, OwnerID string }
	InfusionList       []infusion
	FleetDepotList     []struct {
		ID, SubstationID string
		Listings         []struct {
			Stock uint64 `json:",string"`
		}
	}
}

func (d *export) validate() error {
	g, b, s := d.State.Structs, d.State.Bank, d.State.Staking
	h, err := d.Height.Int64()
	if d.Chain == "" || err != nil || h < 1 || s.Params.Bond != "ualpha" ||
		d.State.Auth.Accounts == nil || b.Supply == nil || b.Balances == nil ||
		s.Validators == nil || s.Delegations == nil || s.Unbonding == nil || s.Redelegations == nil ||
		g.PlayerList == nil || g.GuildList == nil || g.FleetList == nil || g.PlanetList == nil || g.StructList == nil ||
		g.AddressList == nil || g.PermissionList == nil || g.GuildRankPermissionList == nil || g.GridList == nil ||
		g.ReactorList == nil || g.SubstationList == nil || g.AllocationList == nil ||
		g.ProviderList == nil || g.AgreementList == nil || g.InfusionList == nil ||
		(g.ProductionVersion != nil && (g.FleetDepotList == nil || g.ProviderRecoveries == nil || g.VaultOwnerList == nil)) {
		return fmt.Errorf("expected a complete structsd export with auth, bank, ualpha staking and structs lists")
	}
	return nil
}

func index[T any](list []T, kind types.ObjectType, id func(T) string) (map[string]T, error) {
	m := make(map[string]T, len(list))
	for _, v := range list {
		k := id(v)
		if _, ok := m[k]; ok || !types.IsCanonicalObjectID(k, kind) {
			return nil, fmt.Errorf("invalid or duplicate %s object %q", kind, k)
		}
		m[k] = v
	}
	return m, nil
}
