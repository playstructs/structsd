package main

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

type playerReview struct {
	player
	Addresses   []string
	Ore         string
	LaunchFleet string
	Bank        amounts
}
type fleetPlan struct {
	Ore                              string
	ResetFleets, CreateFleets, Ships int
	Health, Draw                     uint64
	Activation                       string
}
type report struct {
	StakingIssues              []string `json:",omitempty"`
	Schema                     int
	Chain, Height, SHA256      string
	Players                    map[string]*playerReview
	Guilds                     map[string]guild
	Stations                   map[string]station
	Reactors                   map[string]reactor
	Allocations                map[string]allocation
	AllocationPowerMW          map[string]string
	Providers                  map[string]provider
	RecoveryOwners             map[string]string
	ProviderHolds              map[string]string
	fundedPools                []string
	Agreements                 map[string]agreement
	Permissions                map[string]string
	RankGrants                 []rankGrant
	Planets, Structs           int
	DepotUnits                 uint64
	GeneratorFuel              string
	Infusions                  map[string]infusion
	Accounts                   map[string]*account
	BankTotals, Supply         amounts
	Custody                    map[string]amounts
	UnassociatedAddresses      int
	Validators                 map[string]validator
	ValidatorTokens, Unbonding string
	Plan                       fleetPlan
	Exclusions                 *impact `json:",omitempty"`
	Findings                   []string
	Rules, Pending             []string
}

func (r *report) flag(format string, args ...any) {
	r.Findings = append(r.Findings, fmt.Sprintf(format, args...))
}

func analyze(d *export, ids []string) (*report, error) {
	if err := d.validate(); err != nil {
		return nil, err
	}
	g := d.State.Structs
	r := &report{Schema: 1, Chain: d.Chain, Height: d.Height.String(), Planets: len(g.PlanetList), Structs: len(g.StructList),
		Players: map[string]*playerReview{}, Permissions: map[string]string{}, RankGrants: g.GuildRankPermissionList,
		AllocationPowerMW: map[string]string{}, RecoveryOwners: map[string]string{}, Infusions: map[string]infusion{},
		Accounts: map[string]*account{}, Custody: map[string]amounts{}, BankTotals: amounts{}, Validators: map[string]validator{}, Findings: []string{},
		Rules: []string{
			"Preserve retained players, keys, valid permissions, bank balances, staked Alpha and player Ore.",
			"Preserve guilds and substations. Recheck allocations after the grid rebuild.",
			"Transfer settled provider collateral and earnings to the recorded owner vault before reset.",
			"Reset planets, structs, depot stock, production, providers and agreements. No generator fuel refund.",
			"Reset or create one unlocated fleet with one full-health Command Ship per retained player.",
			"No new vesting.",
		},
		Pending: []string{"cutoff and exclusion list", "validator and reactor mapping", "Alpha distributions", "post-reset grid and ship activation"}}
	var err error
	if r.Guilds, err = index(g.GuildList, types.ObjectType_guild, func(v guild) string { return v.ID }); err != nil {
		return nil, err
	}
	if r.Reactors, err = index(g.ReactorList, types.ObjectType_reactor, func(v reactor) string { return v.ID }); err != nil {
		return nil, err
	}
	if r.Stations, err = index(g.SubstationList, types.ObjectType_substation, func(v station) string { return v.ID }); err != nil {
		return nil, err
	}
	if r.Allocations, err = index(g.AllocationList, types.ObjectType_allocation, func(v allocation) string { return v.ID }); err != nil {
		return nil, err
	}
	if r.Providers, err = index(g.ProviderList, types.ObjectType_provider, func(v provider) string { return v.ID }); err != nil {
		return nil, err
	}
	if r.Agreements, err = index(g.AgreementList, types.ObjectType_agreement, func(v agreement) string { return v.ID }); err != nil {
		return nil, err
	}
	if err = r.inventory(g); err != nil {
		return nil, err
	}
	if err = r.custody(d); err != nil {
		return nil, err
	}
	if err = r.staking(d); err != nil {
		return nil, err
	}
	r.reviewLinks()
	if err = r.preview(g, ids); err != nil {
		return nil, err
	}
	for id, reason := range r.ProviderHolds {
		r.flag("%s provider payout blocked: %s", id, reason)
	}
	sort.Strings(r.StakingIssues)
	sort.Strings(r.Findings)
	return r, nil
}

// References that cannot be copied literally need review even when every
// balance reconciles. Leave the original rows visible in the report.
func (r *report) reviewLinks() {
	for id, v := range r.Guilds {
		if r.Players[v.Owner] == nil {
			r.flag("%s unknown guild owner %q", id, v.Owner)
		}
		if v.EntrySubstationID != "" && r.Stations[v.EntrySubstationID].ID == "" {
			r.flag("%s unknown entry substation %s", id, v.EntrySubstationID)
		}
		if v.PrimaryReactorID != "" && r.Reactors[v.PrimaryReactorID].ID == "" {
			r.flag("%s unknown primary reactor %s", id, v.PrimaryReactorID)
		}
	}
	for id, v := range r.Stations {
		if r.Players[v.Owner] == nil && r.Guilds[v.Owner].ID == "" {
			r.flag("%s unknown substation owner %q", id, v.Owner)
		}
	}
	for id, v := range r.Reactors {
		if _, ok := r.Validators[v.Validator]; !ok {
			r.flag("%s missing validator %q", id, v.Validator)
		}
	}
	for id := range r.Permissions {
		obj, subject, _ := strings.Cut(id, "@")
		if strings.HasPrefix(obj, "8-") {
			a := r.Accounts[strings.TrimPrefix(obj, "8-")]
			if a == nil || a.Class != "player_key" || subject != "0" {
				r.flag("review address permission %s", id)
			}
		} else if r.Players[subject] == nil {
			r.flag("review permission %s with unknown player subject", id)
		}
	}
}

func (r *report) inventory(g game) error {
	grid := map[string]uint64{}
	for _, a := range g.GridList {
		if _, ok := grid[a.AttributeID]; ok || a.AttributeID == "" {
			return fmt.Errorf("invalid or duplicate grid row %q", a.AttributeID)
		}
		grid[a.AttributeID] = a.Value
	}
	fleets := map[string]string{}
	for _, f := range g.FleetList {
		if !types.IsCanonicalObjectID(f.ID, types.ObjectType_fleet) || f.Owner != "1-"+strings.TrimPrefix(f.ID, "9-") || fleets[f.Owner] != "" {
			return fmt.Errorf("invalid or duplicate fleet %q for %s", f.ID, f.Owner)
		}
		fleets[f.Owner] = f.ID
	}
	for _, p := range g.PlayerList {
		_, n, err := types.ParseAssetOwnerID(p.ID)
		if err != nil || p.ID != "1-"+p.Index || r.Players[p.ID] != nil {
			return fmt.Errorf("invalid or duplicate player %q", p.ID)
		}
		if p.FleetID != fleets[p.ID] {
			return fmt.Errorf("fleet reference mismatch for %s", p.ID)
		}
		ore := grid[keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_ore, p.ID)]
		r.Players[p.ID] = &playerReview{player: p, LaunchFleet: types.CanonicalFleetId(n), Ore: strconv.FormatUint(ore, 10), Bank: amounts{}}
		if p.GuildID != "" && r.Guilds[p.GuildID].ID == "" {
			r.flag("%s missing guild %s", p.ID, p.GuildID)
		}
		if p.SubstationID != "" && r.Stations[p.SubstationID].ID == "" {
			r.flag("%s missing substation %s", p.ID, p.SubstationID)
		}
	}
	for owner := range fleets {
		if r.Players[owner] == nil {
			return fmt.Errorf("unknown fleet owner %s", owner)
		}
	}
	for key := range grid {
		if strings.HasPrefix(key, "0-1-") && r.Players[key[2:]] == nil {
			r.flag("orphaned player Ore row %s", key)
		}
	}
	for _, p := range g.PermissionList {
		if _, exists := r.Permissions[p.PermissionID]; exists || strings.Count(p.PermissionID, "@") != 1 {
			return fmt.Errorf("invalid or duplicate permission %q", p.PermissionID)
		}
		r.Permissions[p.PermissionID] = p.Value
	}
	for _, v := range g.ProviderRecoveries {
		if !types.IsCanonicalObjectID(v.ProviderID, types.ObjectType_provider) || v.OwnerID == "" || r.RecoveryOwners[v.ProviderID] != "" || r.Providers[v.ProviderID].ID != "" {
			return fmt.Errorf("invalid or duplicate recovery %q", v.ProviderID)
		}
		r.RecoveryOwners[v.ProviderID] = v.OwnerID
	}
	// A missing agreement alone doesn't establish that collateral is free.
	// Check both indicators used by provider deletion, even for empty pools.
	r.ProviderHolds = map[string]string{}
	for _, id := range append(keys(r.Providers), keys(r.RecoveryOwners)...) {
		v := r.Providers[id]
		switch {
		case v.CollateralReserve != "" || v.ReserveSetAside:
			r.ProviderHolds[id] = "unsettled collateral reserve"
		case grid[keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, id)] != 0:
			r.ProviderHolds[id] = "nonzero agreement load"
		}
	}
	contracts := map[string]string{}
	for _, a := range r.Agreements {
		r.ProviderHolds[a.ProviderID] = "settle active agreements"
		if r.Providers[a.ProviderID].ID == "" {
			r.flag("%s missing provider %s", a.ID, a.ProviderID)
		}
		if r.Allocations[a.AllocationID].Type != "providerAgreement" {
			r.flag("%s missing or invalid contract allocation %s", a.ID, a.AllocationID)
		}
		if contracts[a.AllocationID] != "" {
			return fmt.Errorf("multiple agreements for %s", a.AllocationID)
		}
		contracts[a.AllocationID] = a.ID
	}
	for id, a := range r.Allocations {
		if r.Players[a.Controller] == nil {
			r.flag("%s unknown controller %q", id, a.Controller)
		}
		r.AllocationPowerMW[id] = strconv.FormatUint(grid[keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_power, id)], 10)
		if a.Type == "providerAgreement" && contracts[id] == "" {
			r.flag("%s provider allocation without matching agreement", id)
		}
		if a.DestinationID != "" && r.Stations[a.DestinationID].ID == "" {
			r.flag("%s unknown destination %s", id, a.DestinationID)
		}
		if r.Players[a.SourceObjectID] == nil && r.Stations[a.SourceObjectID].ID == "" && r.Reactors[a.SourceObjectID].ID == "" && r.Guilds[a.SourceObjectID].ID == "" {
			r.flag("%s review power source %s", id, a.SourceObjectID)
		}
	}
	for _, s := range r.Stations {
		if s.Deleting {
			r.flag("%s deletion pending", s.ID)
		}
	}
	depots := map[string]bool{}
	for _, d := range g.FleetDepotList {
		guild, err := types.DepotGuild(d.ID)
		if err != nil || depots[d.ID] || r.Guilds[guild].ID == "" {
			return fmt.Errorf("invalid or duplicate depot %q", d.ID)
		}
		depots[d.ID] = true
		for _, l := range d.Listings {
			if l.Stock > math.MaxUint64-r.DepotUnits {
				return fmt.Errorf("depot stock overflow")
			}
			r.DepotUnits += l.Stock
		}
	}
	fuel := new(big.Int)
	for _, v := range g.InfusionList {
		owner := types.Infusion{OwnerId: v.OwnerID, PlayerId: v.PlayerID}
		if err := owner.ValidateAssetOwner(); err != nil {
			return err
		}
		v.OwnerID = owner.AssetOwnerID()
		k := v.DestinationID + "@" + v.Address
		if _, ok := r.Infusions[k]; ok {
			return fmt.Errorf("duplicate infusion %s", k)
		}
		r.Infusions[k] = v
		switch {
		case types.IsCanonicalObjectID(v.DestinationID, types.ObjectType_struct):
			fuel.Add(fuel, new(big.Int).SetUint64(v.Fuel))
		case r.Reactors[v.DestinationID].ID != "":
		default:
			r.flag("unknown infusion destination %s", k)
		}
	}
	r.GeneratorFuel = fuel.String()
	return nil
}
