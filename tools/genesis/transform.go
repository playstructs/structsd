package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	genutil "github.com/cosmos/cosmos-sdk/x/genutil/types"
	"structs/x/structs/types"
)

// Start with a new Structs module and explicitly carry durable records.
// New queue or job types cannot leak into a reset via a copied genesis.
func resetGame(src *types.GenesisState, r *report, p plan, a *audit) (*types.GenesisState, error) {
	g := types.DefaultGenesis()
	g.AllocationCount, g.PlayerCount, g.GuildCount = src.AllocationCount, src.PlayerCount, src.GuildCount
	g.PlanetCount, g.StructCount, g.ProviderCount = src.PlanetCount, src.StructCount, src.ProviderCount
	g.ReactorCount, g.SubstationCount = src.ReactorCount, src.SubstationCount
	g.StakingUnbondingId = src.StakingUnbondingId
	g.ReactorStakeCapActive = src.ReactorStakeCapActive
	g.InfusionMaturitySweepQueue = src.InfusionMaturitySweepQueue
	g.AddressNonceList = src.AddressNonceList
	g.GuildList, g.ReactorList, g.SubstationList = src.GuildList, src.ReactorList, src.SubstationList
	if len(src.AgreementList) != 0 {
		return nil, fmt.Errorf("settle active agreements before the cutoff")
	}
	if len(src.IbcAlphaWindows) != 0 {
		return nil, fmt.Errorf("review existing IBC activity before changing chain ID")
	}
	excluded, drop, keep := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range p.Exclude {
		excluded[id] = true
	}
	for _, id := range p.Drop {
		if r.Allocations[id].ID == "" || drop[id] {
			return nil, fmt.Errorf("unknown or duplicate drop_allocations entry %q", id)
		}
		drop[id] = true
	}
	for addr, v := range r.Accounts {
		if excluded[v.Owner] && (len(v.Delegations)+len(v.Redelegations)+len(v.Unbonding) > 0) {
			return nil, fmt.Errorf("excluded account %s has staking positions", addr)
		}
	}
	for _, v := range src.PlayerList {
		if excluded[v.Id] {
			continue
		}
		if v.GuildId != "" && r.Guilds[v.GuildId].ID == "" || v.SubstationId != "" && r.Stations[v.SubstationId].ID == "" {
			return nil, fmt.Errorf("unresolved membership or connection on %s", v.Id)
		}
		v.PlanetId, v.FleetId = "", ""
		g.PlayerList = append(g.PlayerList, v)
		keep[v.Id] = true
		keep[types.CanonicalFleetId(v.Index)] = true
		g.VaultOwnerList = append(g.VaultOwnerList, v.Id)
	}
	sort.Slice(g.PlayerList, func(i, j int) bool { return g.PlayerList[i].Index < g.PlayerList[j].Index })
	for _, v := range g.GuildList {
		if !keep[v.Owner] || v.EntrySubstationId != "" && r.Stations[v.EntrySubstationId].ID == "" || v.PrimaryReactorId != "" && r.Reactors[v.PrimaryReactorId].ID == "" {
			return nil, fmt.Errorf("resolve ownership or infrastructure of %s", v.Id)
		}
		keep[v.Id] = true
		g.VaultOwnerList = append(g.VaultOwnerList, v.Id, types.DepotID(v.Id))
		g.FleetDepotList = append(g.FleetDepotList, types.NewFleetDepot(v.Id))
		keep[types.DepotID(v.Id)] = true
	}
	sort.Strings(g.VaultOwnerList)
	for _, v := range g.ReactorList {
		if v.Owner != "" && !keep[v.Owner] || v.GuildId != "" && !keep[v.GuildId] || r.Validators[v.Validator].Operator == "" {
			return nil, fmt.Errorf("resolve reactor %s before build", v.Id)
		}
		keep[v.Id] = true
	}
	for _, v := range g.SubstationList {
		if !keep[v.Owner] || v.DeletionPending {
			return nil, fmt.Errorf("resolve substation ownership or deletion %s", v.Id)
		}
		keep[v.Id] = true
	}
	for _, v := range src.GuildMembershipApplicationList {
		if keep[v.PlayerId] && keep[v.GuildId] && (v.SubstationId == "" || keep[v.SubstationId]) && !excluded[v.Proposer] {
			g.GuildMembershipApplicationList = append(g.GuildMembershipApplicationList, v)
		}
	}
	for _, v := range src.InfusionList {
		if v.DestinationType == types.ObjectType_struct {
			continue
		}
		if v.DestinationType != types.ObjectType_reactor || !keep[v.DestinationId] || !keep[v.AssetOwnerID()] {
			return nil, fmt.Errorf("unresolved infusion %s at %s", v.Address, v.DestinationId)
		}
		g.InfusionList = append(g.InfusionList, v)
	}
	for _, v := range src.AllocationList {
		if drop[v.Id] {
			a.RemovedAllocations = append(a.RemovedAllocations, v.Id)
			continue
		}
		if v.Type == types.AllocationType_providerAgreement || !keep[v.SourceObjectId] || !keep[v.Controller] || r.Players[v.Controller] == nil || v.DestinationId != "" && r.Stations[v.DestinationId].ID == "" {
			return nil, fmt.Errorf("resolve allocation %s or explicitly list in drop_allocations", v.Id)
		}
		keep[v.Id] = true
		g.AllocationList = append(g.AllocationList, v)
	}
	for _, v := range src.AddressList {
		if keep[fmt.Sprintf("1-%d", v.PlayerIndex)] {
			g.AddressList = append(g.AddressList, v)
			keep["8-"+v.Address] = true
		}
	}
	for _, v := range src.PermissionList {
		obj, subject, _ := strings.Cut(v.PermissionId, "@")
		valid := strings.HasPrefix(obj, "8-") && subject == "0" || !strings.HasPrefix(obj, "8-") && r.Players[subject] != nil && keep[subject]
		if keep[obj] && valid {
			g.PermissionList = append(g.PermissionList, v)
		} else {
			a.RemovedGrants = append(a.RemovedGrants, v.PermissionId)
		}
	}
	for _, v := range src.GuildRankPermissionList {
		if keep[v.ObjectId] && r.Guilds[v.GuildId].ID != "" {
			g.GuildRankPermissionList = append(g.GuildRankPermissionList, v)
		} else {
			a.RemovedGrants = append(a.RemovedGrants, fmt.Sprintf("%s@%s/%d", v.ObjectId, v.GuildId, v.Rank))
		}
	}
	for _, v := range src.GridList {
		prefix, id, _ := strings.Cut(v.AttributeId, "-")
		if !keep[id] {
			continue
		}
		n, err := strconv.ParseInt(prefix, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("bad grid key %s", v.AttributeId)
		}
		switch types.GridAttributeType(n) {
		case types.GridAttributeType_nonce, types.GridAttributeType_proxyNonce:
		case types.GridAttributeType_ore:
			if r.Players[id] == nil {
				continue
			}
		case types.GridAttributeType_connectionCapacityMaximum:
			if r.Stations[id].ID == "" {
				continue
			}
		case types.GridAttributeType_power:
			if r.Allocations[id].ID == "" {
				continue
			}
		default:
			continue
		}
		g.GridList = append(g.GridList, v)
	}
	if g.StructCount == 0 {
		g.StructCount = 1
	}
	for _, v := range src.StructList {
		if v.Id != fmt.Sprintf("5-%d", v.Index) || v.Index == 0 {
			return nil, fmt.Errorf("inconsistent struct identity %s", v.Id)
		}
		if v.Index == math.MaxUint64 {
			return nil, fmt.Errorf("exhausted struct IDs")
		}
		if v.Index >= g.StructCount {
			g.StructCount = v.Index + 1
		}
	}
	if uint64(len(g.PlayerList)) > math.MaxUint64-g.StructCount {
		return nil, fmt.Errorf("exhausted struct IDs")
	}
	return g, g.Validate()
}

type modules map[string]json.RawMessage

func rebuildBank(state modules, e *economy) error {
	var bank, auth modules
	if err := json.Unmarshal(state["bank"], &bank); err != nil {
		return err
	}
	if err := json.Unmarshal(state["auth"], &auth); err != nil {
		return err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(auth["accounts"], &rows); err != nil {
		return err
	}
	accounts := []json.RawMessage{}
	seen := map[string]bool{}
	var next uint64
	numbers := map[uint64]bool{}
	for _, raw := range rows {
		var row struct {
			Type    string `json:"@type"`
			Address string
			Number  uint64 `json:"account_number,string"`
			Base    struct {
				Address string
				Number  uint64 `json:"account_number,string"`
			} `json:"base_account"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return err
		}
		switch row.Type {
		case "/cosmos.auth.v1beta1.ModuleAccount":
			row.Address, row.Number = row.Base.Address, row.Base.Number
		case "/cosmos.auth.v1beta1.BaseAccount":
		default:
			return fmt.Errorf("unsupported auth account %s, resolve before building", row.Type)
		}
		if !validAddress(row.Address) {
			if _, settled := e.Changed[row.Address]; settled && len(e.balances[row.Address]) == 0 {
				continue
			}
			return fmt.Errorf("unresolved auth address %q", row.Address)
		}
		if seen[row.Address] || numbers[row.Number] || row.Number == math.MaxUint64 {
			return fmt.Errorf("duplicate or invalid auth account %q", row.Address)
		}
		seen[row.Address] = true
		numbers[row.Number] = true
		if row.Number >= next {
			next = row.Number + 1
		}
		accounts = append(accounts, raw)
	}
	type token struct {
		Denom  string `json:"denom"`
		Amount string `json:"amount"`
	}
	tokens := func(coins amounts) []token {
		out := []token{}
		for _, denom := range keys(coins) {
			out = append(out, token{denom, coins[denom]})
		}
		return out
	}
	balances := []map[string]any{}
	for _, addr := range keys(e.balances) {
		b := e.balances[addr]
		if len(b) == 0 {
			continue
		}
		if !validAddress(addr) {
			return fmt.Errorf("unresolved bank address %q", addr)
		}
		balances = append(balances, map[string]any{"address": addr, "coins": tokens(b)})
		if !seen[addr] {
			if next == math.MaxUint64 {
				return fmt.Errorf("auth number exhaustion")
			}
			raw, err := json.Marshal(map[string]any{"@type": "/cosmos.auth.v1beta1.BaseAccount", "address": addr, "pub_key": nil, "account_number": strconv.FormatUint(next, 10), "sequence": "0"})
			if err != nil {
				return err
			}
			accounts = append(accounts, raw)
			next++
		}
	}
	bank["balances"], _ = json.Marshal(balances)
	bank["supply"], _ = json.Marshal(tokens(e.After))
	auth["accounts"], _ = json.Marshal(accounts)
	state["bank"], _ = json.Marshal(bank)
	state["auth"], _ = json.Marshal(auth)
	return nil
}

func buildCandidate(data []byte, p plan, r *report, a *audit) (output []byte, err error) {
	// Several SDK genesis validators panic on malformed input. No candidate is
	// published until the isolated application has imported the final bytes.
	defer func() {
		if v := recover(); v != nil {
			output = nil
			err = fmt.Errorf("candidate import failed: %v", v)
		}
	}()
	if len(a.Economy.ProviderHolds) > 0 {
		id := keys(a.Economy.ProviderHolds)[0]
		return nil, fmt.Errorf("provider %q payout blocked: %s, see model ProviderHolds", id, a.Economy.ProviderHolds[id])
	}
	if len(a.Economy.Unsettled) > 0 {
		return nil, fmt.Errorf("unresolved balances at %q, see model Unsettled", keys(a.Economy.Unsettled))
	}
	if len(r.StakingIssues) > 0 {
		return nil, fmt.Errorf("staking reconciliation failed: %s", r.StakingIssues[0])
	}
	var doc genutil.AppGenesis
	if err = json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	when, err := time.Parse(time.RFC3339Nano, p.Time)
	if err != nil || when.Unix() <= 0 || !strings.HasSuffix(p.Time, "Z") {
		return nil, fmt.Errorf("explicit UTC genesis_time ending in Z required")
	}
	if !entryID.MatchString(p.Chain) || p.Chain == doc.ChainID {
		return nil, fmt.Errorf("choose a distinct chain_id for rehearsal")
	}
	if doc.Consensus == nil || doc.Consensus.Params == nil || len(doc.Consensus.Validators) == 0 {
		return nil, fmt.Errorf("expected exported consensus and validators")
	}
	doc.GenesisTime, doc.ChainID, doc.AppHash = when, p.Chain, nil
	doc.AppName, doc.AppVersion = "structsd", "v0.24.0"
	if err = doc.ValidateAndComplete(); err != nil {
		return nil, err
	}
	var state modules
	if err = json.Unmarshal(doc.AppState, &state); err != nil {
		return nil, err
	}
	// Non-exported staking fires account-creation hooks ahead of Structs.
	// Combining that with existing player IDs can attribute power twice.
	var st struct{ Exported bool }
	var tx struct {
		Txs []json.RawMessage `json:"gen_txs"`
	}
	if err = json.Unmarshal(state["staking"], &st); err != nil || !st.Exported {
		return nil, fmt.Errorf("expected exported staking state")
	}
	if err = json.Unmarshal(state["genutil"], &tx); err != nil || len(tx.Txs) > 0 {
		return nil, fmt.Errorf("unexpected genesis transactions")
	}
	if err = checkIBC(state); err != nil {
		return nil, err
	}
	var src types.GenesisState
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	if err = cdc.UnmarshalJSON(state["structs"], &src); err != nil {
		return nil, err
	}
	g, err := resetGame(&src, r, p, a)
	if err != nil {
		return nil, err
	}
	if err = rebuildBank(state, a.Economy); err != nil {
		return nil, err
	}
	for pass := 0; pass < 2; pass++ {
		if err = g.Validate(); err != nil {
			return nil, err
		}
		state["structs"], err = cdc.MarshalJSON(g)
		if err != nil {
			return nil, err
		}
		doc.AppState, err = json.Marshal(state)
		if err != nil {
			return nil, err
		}
		if pass == 1 {
			output, err = json.MarshalIndent(doc, "", "  ")
			if err != nil {
				return nil, err
			}
			output = append(output, '\n')
			var exact genutil.AppGenesis
			if err = json.Unmarshal(output, &exact); err != nil {
				return nil, err
			}
			doc = exact
		}
		if err = importCandidate(&doc, g, a, pass == 1); err != nil {
			return nil, fmt.Errorf("import %d: %w", pass+1, err)
		}
	}
	return output, nil
}

// Existing counterparty trust and escrow require an explicit migration policy
// when the chain ID changes. The SDK's built-in localhost connection is local.
func checkIBC(state modules) error {
	var ibc struct {
		Clients     struct{ Clients []json.RawMessage }         `json:"client_genesis"`
		Connections struct{ Connections []struct{ ID string } } `json:"connection_genesis"`
		Channels    struct{ Channels []json.RawMessage }        `json:"channel_genesis"`
		V2          struct {
			Peers []json.RawMessage `json:"counterparty_infos"`
		} `json:"client_v2_genesis"`
	}
	var transfer struct {
		Escrow []json.RawMessage `json:"total_escrowed"`
		Denoms []json.RawMessage
	}
	if err := json.Unmarshal(state["ibc"], &ibc); err != nil {
		return fmt.Errorf("read IBC state: %w", err)
	}
	if err := json.Unmarshal(state["transfer"], &transfer); err != nil {
		return fmt.Errorf("read transfer state: %w", err)
	}
	if len(ibc.Clients.Clients)+len(ibc.Channels.Channels)+len(ibc.V2.Peers)+len(transfer.Escrow)+len(transfer.Denoms) != 0 {
		return fmt.Errorf("existing IBC state needs review before changing chain ID")
	}
	for _, v := range ibc.Connections.Connections {
		if v.ID != "connection-localhost" {
			return fmt.Errorf("external IBC connection %s", v.ID)
		}
	}
	return nil
}
