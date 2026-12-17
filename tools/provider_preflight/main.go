// Command provider_preflight checks an unmodified structsd export before
// v0.24.0 activation. It never imports state, starts a node or moves tokens.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

type poolResult struct {
	ID, Denom, Held, Required, Deficit string
	Agreements                         int
	// SetAside is why the upgrade would set this provider aside: reserve its
	// whole pool and hold its revenue instead of pricing it.
	SetAside string `json:",omitempty"`
}

type report struct {
	Height   int64
	Pools    []poolResult
	Deficits int
	SetAside int
}

func inspect(data []byte) (report, error) {
	var doc struct {
		Height json.Number `json:"initial_height"`
		State  struct {
			Structs struct {
				ProviderList, AgreementList []json.RawMessage
				GridList                    []struct {
					AttributeID string
					Value       uint64 `json:"value,string"`
				}
				PlayerList, GuildList []struct{ ID string }
			}
			Bank struct {
				Balances []struct {
					Address string
					Coins   sdk.Coins
				}
			}
		} `json:"app_state"`
	}
	var r report
	if err := json.Unmarshal(data, &doc); err != nil {
		return r, err
	}
	g := doc.State.Structs
	height, err := doc.Height.Int64()
	if err != nil || height < 1 || g.ProviderList == nil || g.AgreementList == nil || g.GridList == nil || g.PlayerList == nil || g.GuildList == nil || doc.State.Bank.Balances == nil {
		return r, fmt.Errorf("expected a complete height-preserving structsd export")
	}
	r.Height = height
	owners := map[string]bool{}
	for _, o := range append(g.PlayerList, g.GuildList...) {
		owners[o.ID] = true
	}
	grid := map[string]uint64{}
	for _, row := range g.GridList {
		if _, ok := grid[row.AttributeID]; ok {
			return r, fmt.Errorf("duplicate grid row %s", row.AttributeID)
		}
		grid[row.AttributeID] = row.Value
	}
	balances := map[string]sdk.Coins{}
	for _, row := range doc.State.Bank.Balances {
		if _, ok := balances[row.Address]; ok || !row.Coins.IsValid() {
			return r, fmt.Errorf("invalid or duplicate bank row %s", row.Address)
		}
		balances[row.Address] = row.Coins
	}
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	var providers []types.Provider
	seen := map[string]bool{}
	for _, raw := range g.ProviderList {
		var p types.Provider
		if err := cdc.UnmarshalJSON(raw, &p); err != nil {
			return r, err
		}
		if p.Id == "" || seen[p.Id] {
			return r, fmt.Errorf("missing or duplicate provider id %q", p.Id)
		}
		seen[p.Id] = true
		providers = append(providers, p)
	}
	byProvider := map[string][]types.Agreement{}
	agreements := map[string]bool{}
	for _, raw := range g.AgreementList {
		var a types.Agreement
		if err := cdc.UnmarshalJSON(raw, &a); err != nil {
			return r, err
		}
		if a.Id == "" || agreements[a.Id] {
			return r, fmt.Errorf("missing or duplicate agreement id %q", a.Id)
		}
		agreements[a.Id] = true
		byProvider[a.ProviderId] = append(byProvider[a.ProviderId], a)
	}
	for id := range byProvider {
		if !seen[id] {
			return r, fmt.Errorf("agreement for missing provider %s", id)
		}
	}
	for _, p := range providers {
		rows := byProvider[p.Id]
		address, err := bech32.ConvertAndEncode("structs", keeper.GetProviderCollateralPoolLocation(p.Id))
		if err != nil {
			return r, err
		}
		held := balances[address].AmountOf(p.Rate.Denom)
		row := poolResult{ID: p.Id, Denom: p.Rate.Denom, Held: held.String(), Agreements: len(rows)}
		required, err := price(p, rows, owners, grid, uint64(height))
		if err != nil {
			row.SetAside = err.Error()
			r.SetAside++
			r.Pools = append(r.Pools, row)
			continue
		}
		deficit := math.ZeroInt()
		if held.LT(required) {
			deficit = required.Sub(held)
			r.Deficits++
		}
		row.Required, row.Deficit = required.String(), deficit.String()
		r.Pools = append(r.Pools, row)
	}
	return r, nil
}

// price applies the checks the upgrade applies to one provider. An idle one is
// not validated, because the chain does not price it either. An error is what
// would make the upgrade set the provider aside.
func price(p types.Provider, rows []types.Agreement, owners map[string]bool, grid map[string]uint64, height uint64) (math.Int, error) {
	zero := math.ZeroInt()
	if p.ReserveSetAside {
		return zero, fmt.Errorf("provider %s reserve already set aside", p.Id)
	}
	if err := (types.GenesisState{ProviderList: []types.Provider{p}}).ValidateProviderPricing(); err != nil {
		return zero, err
	}
	if len(rows) > 0 || p.PendingEarnings != "" {
		if !owners[p.Owner] {
			return zero, fmt.Errorf("missing provider owner %s", p.Owner)
		}
		if err := types.ValidateProviderRate(p.Rate); err != nil {
			return zero, err
		}
		if err := p.ValidatePenalties(); err != nil {
			return zero, err
		}
	}
	for _, a := range rows {
		if !owners[a.Owner] {
			return zero, fmt.Errorf("missing agreement owner %s", a.Owner)
		}
	}
	clock := grid[keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_checkpointBlock, p.Id)]
	reserve, load, err := p.ReserveAtCheckpoint(rows, clock, height)
	if err != nil {
		return zero, err
	}
	if grid[keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, p.Id)] != load {
		return zero, fmt.Errorf("provider %s load mismatch", p.Id)
	}
	stored, pending, err := p.Accounting()
	if err != nil {
		return zero, err
	}
	if p.CollateralReserve != "" && !stored.Equal(reserve) {
		return zero, fmt.Errorf("provider %s reserve mismatch", p.Id)
	}
	return reserve.Ceil().TruncateInt().SafeAdd(pending)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: provider_preflight <export.json>")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	r, err := inspect(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if r.Deficits != 0 || r.SetAside != 0 {
		os.Exit(1)
	}
}
