package main

import (
	"fmt"
	"sort"
	"strings"

	"structs/x/structs/types"
)

type impact struct {
	IDs                   []string
	Addresses             []string
	Bank                  amounts
	Ore, Stake, Unbonding string
	Objects               map[string][]string
	OtherPlayers          map[string][]string
	Permissions           []string
	RankGrants            []rankGrant
	Infusions             []string
}

func (r *report) preview(g game, ids []string) error {
	excluded := map[string]bool{}
	for _, id := range ids {
		if r.Players[id] == nil || excluded[id] {
			return fmt.Errorf("unknown or duplicate exclusion %q", id)
		}
		excluded[id] = true
	}
	for _, addr := range r.fundedPools {
		id := r.Accounts[addr].Owner
		if r.ProviderHolds[id] != "" {
			continue
		}
		owner := r.providerOwner(id)
		switch {
		case r.Players[owner] == nil && r.Guilds[owner].ID == "":
			r.ProviderHolds[id] = fmt.Sprintf("unknown provider owner %q", owner)
		case excluded[owner]:
			r.ProviderHolds[id] = fmt.Sprintf("no retained vault for owner %q", owner)
		}
	}
	ship := types.CreateStructTypeGenesis()[types.CommandStructTypeId-1]
	plan := fleetPlan{Health: ship.MaxHealth, Draw: ship.PassiveDraw, Activation: "online only if supported after grid rebuild"}
	totals := amounts{"retained": "0", "excluded": "0", "stake": "0", "unbonding": "0"}
	for id, p := range r.Players {
		if excluded[id] {
			totals.add("excluded", p.Ore)
			continue
		}
		totals.add("retained", p.Ore)
		if p.FleetID == "" {
			plan.CreateFleets++
		} else {
			plan.ResetFleets++
		}
		plan.Ships++
	}
	plan.Ore = totals["retained"]
	r.Plan = plan
	if len(ids) == 0 {
		return nil
	}

	x := &impact{IDs: keys(excluded), Bank: amounts{}, Ore: totals["excluded"], Objects: map[string][]string{}, OtherPlayers: map[string][]string{}}
	r.Exclusions = x
	for addr, a := range r.Accounts {
		if !excluded[a.Owner] || (a.Class != "player_key" && a.Class != "player_vault") {
			continue
		}
		x.Addresses = append(x.Addresses, addr)
		x.Bank.merge(a.Bank)
		for _, p := range a.Delegations {
			totals.add("stake", p.FloorTokens)
		}
		for _, n := range a.Unbonding {
			totals.add("unbonding", n)
		}
	}
	sort.Strings(x.Addresses)
	x.Stake, x.Unbonding = totals["stake"], totals["unbonding"]
	x.dependencies(r, g, excluded)
	return nil
}

// Walk shared dependencies once across the whole proposed exclusion set.
// Other players are endpoints, never implicit exclusions. In particular,
// controlling a guild does not make its treasury the controller's property.
func (x *impact) dependencies(r *report, g game, excluded map[string]bool) {
	type link struct{ to, reason string }
	edges := map[string][]link{}
	add := func(from, to, reason string) {
		if from != "" && to != "" {
			edges[from] = append(edges[from], link{to, reason})
		}
	}
	for id, p := range r.Players {
		add(p.GuildID, id, "member")
		add(p.SubstationID, id, "connected player")
		add(id, p.FleetID, "fleet")
	}
	for id, v := range r.Guilds {
		add(v.Owner, id, "guild owner")
		add(id, v.Owner, "guild owner")
		add(v.PrimaryReactorID, id, "primary reactor")
		add(v.EntrySubstationID, id, "entry substation")
	}
	for _, v := range g.FleetDepotList {
		guild, _ := types.DepotGuild(v.ID)
		add(guild, v.ID, "depot")
		add(v.SubstationID, v.ID, "depot power")
	}
	byValidator := map[string]string{}
	for _, id := range keys(r.Reactors) {
		v := r.Reactors[id]
		add(v.Owner, id, "reactor owner")
		add(id, v.Owner, "reactor owner")
		add(v.GuildID, id, "guild reactor")
		byValidator[v.Validator] = id
	}
	for _, a := range r.Accounts {
		for op := range a.Delegations {
			add(a.Owner, byValidator[op], "delegation")
			add(byValidator[op], a.Owner, "delegator")
		}
	}
	for _, v := range r.Infusions {
		add(v.OwnerID, v.DestinationID, "infusion")
		add(v.DestinationID, v.OwnerID, "infusion owner")
	}
	for id, v := range r.Stations {
		add(v.Owner, id, "substation owner")
		add(id, v.Owner, "substation owner")
	}
	// Include a legacy generator only if it still supplies an allocation.
	sources := map[string]bool{}
	for _, v := range r.Allocations {
		sources[v.SourceObjectID] = true
	}
	for _, v := range g.StructList {
		if sources[v.ID] {
			add(v.Owner, v.ID, "generator owner")
		}
	}
	for id, v := range r.Allocations {
		add(v.Controller, id, "controller")
		add(v.SourceObjectID, id, "power source")
		add(v.DestinationID, id, "incoming allocation")
		add(id, v.DestinationID, "power destination")
		add(id, v.Controller, "allocation controller")
		if r.Players[v.SourceObjectID] != nil {
			add(id, v.SourceObjectID, "allocation source")
		}
	}
	for id, v := range r.Providers {
		add(v.Owner, id, "provider owner")
		add(id, v.Owner, "provider owner")
		add(v.SubstationID, id, "provider substation")
	}
	for id, owner := range r.RecoveryOwners {
		add(owner, id, "recovery owner")
	}
	for id, v := range r.Agreements {
		add(v.Owner, id, "agreement owner")
		add(v.ProviderID, id, "provider")
		add(v.AllocationID, id, "contract allocation")
		add(id, v.AllocationID, "agreement")
		add(id, v.Owner, "consumer")
		add(id, v.ProviderID, "settlement")
	}
	seen := map[string]bool{}
	queue := append([]string(nil), x.IDs...)
	for _, id := range queue {
		seen[id] = true
	}
	for i := 0; i < len(queue); i++ {
		from := queue[i]
		for _, e := range edges[from] {
			reason := from + " " + e.reason
			if r.Players[e.to] != nil {
				if !excluded[e.to] {
					x.OtherPlayers[e.to] = append(x.OtherPlayers[e.to], reason)
				}
				continue
			}
			x.Objects[e.to] = append(x.Objects[e.to], reason)
			if !seen[e.to] {
				seen[e.to] = true
				queue = append(queue, e.to)
			}
		}
	}
	for _, addr := range x.Addresses {
		seen["8-"+addr] = true
	}
	for id := range r.Permissions {
		obj, subject, _ := strings.Cut(id, "@")
		if seen[obj] || excluded[subject] {
			x.Permissions = append(x.Permissions, id)
			if r.Players[subject] != nil && !excluded[subject] {
				x.OtherPlayers[subject] = append(x.OtherPlayers[subject], id+" grant")
			}
			if r.Players[obj] != nil && !excluded[obj] {
				x.OtherPlayers[obj] = append(x.OtherPlayers[obj], id+" grant")
			}
		}
	}
	for _, v := range r.RankGrants {
		if seen[v.ObjectID] || seen[v.GuildID] {
			x.RankGrants = append(x.RankGrants, v)
		}
	}
	for key, v := range r.Infusions {
		if seen[v.OwnerID] || seen[v.DestinationID] {
			x.Infusions = append(x.Infusions, key)
		}
	}
	sort.Strings(x.Permissions)
	sort.Strings(x.Infusions)
	for _, reasons := range x.Objects {
		sort.Strings(reasons)
	}
	for _, reasons := range x.OtherPlayers {
		sort.Strings(reasons)
	}
}
