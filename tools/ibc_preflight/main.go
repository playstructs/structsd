// Command ibc_preflight checks an offline v0.23 export before scheduling v0.24.
// Never make upgrade liveness depend on someone else's unsolicited deposits.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	circuittypes "cosmossdk.io/x/circuit/types"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"

	"structs/app/ibcpolicy"
	"structs/x/structs/keeper"
)

type report struct {
	Providers     int
	CircuitGrants int
	LegacyPauses  []string
	// Occurrences, including repeated historical reward periods.
	VoucherEntries       map[string]int
	UnexpectedPoolDenoms map[string]int
	AllowedClients       []string
	ExternalClients      []string
	ExternalConnections  []string
	TransferChannels     []string
	PendingPackets       int
}

func (r report) needsReview() bool {
	return r.CircuitGrants+len(r.LegacyPauses)+len(r.VoucherEntries)+len(r.UnexpectedPoolDenoms)+
		len(r.ExternalClients)+len(r.ExternalConnections)+len(r.TransferChannels)+r.PendingPackets != 0
}

// v0.24.0 ships with no native export approvals. Inventory any pre-existing
// paths for human review before selecting an upgrade height. The presence
// of a client or channel never approves it.
func (r *report) inspectPaths(raw json.RawMessage) error {
	var g struct {
		Clients struct {
			Params struct {
				Allowed []string `json:"allowed_clients"`
			} `json:"params"`
			Clients []struct {
				ID string `json:"client_id"`
			} `json:"clients"`
		} `json:"client_genesis"`
		Connections struct {
			Connections []struct {
				ID string `json:"id"`
			} `json:"connections"`
		} `json:"connection_genesis"`
		Channels struct {
			Channels []struct {
				Port string `json:"port_id"`
				ID   string `json:"channel_id"`
			} `json:"channels"`
			Commitments []json.RawMessage `json:"commitments"`
		} `json:"channel_genesis"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return fmt.Errorf("ibc: %w", err)
	}
	if g.Clients.Params.Allowed == nil || g.Clients.Clients == nil || g.Connections.Connections == nil ||
		g.Channels.Channels == nil || g.Channels.Commitments == nil {
		return fmt.Errorf("incomplete IBC client, connection or channel genesis")
	}
	r.AllowedClients = g.Clients.Params.Allowed
	for _, c := range g.Clients.Clients {
		if c.ID == "" {
			return fmt.Errorf("missing IBC client ID")
		}
		if c.ID != exported.LocalhostClientID {
			r.ExternalClients = append(r.ExternalClients, c.ID)
		}
	}
	for _, c := range g.Connections.Connections {
		if c.ID == "" {
			return fmt.Errorf("missing IBC connection ID")
		}
		if c.ID != exported.LocalhostConnectionID {
			r.ExternalConnections = append(r.ExternalConnections, c.ID)
		}
	}
	for _, ch := range g.Channels.Channels {
		if ch.ID == "" || ch.Port == "" {
			return fmt.Errorf("missing IBC port or channel ID")
		}
		if ch.Port == "transfer" {
			r.TransferChannels = append(r.TransferChannels, ch.ID)
		}
	}
	r.PendingPackets = len(g.Channels.Commitments)
	return nil
}

func address(b sdk.AccAddress) string {
	s, err := bech32.ConvertAndEncode("structs", b)
	if err != nil {
		panic(err)
	}
	return s
}

func inspect(data []byte) (report, error) {
	r := report{VoucherEntries: map[string]int{}, UnexpectedPoolDenoms: map[string]int{}}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		return r, err
	}
	if inner, ok := state["app_state"]; ok {
		state = nil
		if err := json.Unmarshal(inner, &state); err != nil {
			return r, err
		}
	}
	for module, fields := range map[string][]string{
		"bank": {"balances"}, "structs": {"providerList"},
		"circuit":      {"account_permissions", "disabled_type_urls"},
		"distribution": {"fee_pool", "outstanding_rewards", "validator_current_rewards", "validator_historical_rewards", "validator_accumulated_commissions"},
	} {
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(state[module], &keys); err != nil {
			return r, fmt.Errorf("%s: %w", module, err)
		}
		for _, field := range fields {
			if len(keys[field]) == 0 || string(keys[field]) == "null" {
				return r, fmt.Errorf("missing %s.%s in SDK export", module, field)
			}
		}
	}
	if err := r.inspectPaths(state["ibc"]); err != nil {
		return r, err
	}
	var feePool struct {
		FeePool struct {
			CommunityPool []json.RawMessage `json:"community_pool"`
		} `json:"fee_pool"`
	}
	if err := json.Unmarshal(state["distribution"], &feePool); err != nil || feePool.FeePool.CommunityPool == nil {
		return r, fmt.Errorf("missing distribution.fee_pool.community_pool in SDK export")
	}
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	var circuit circuittypes.GenesisState
	if err := cdc.UnmarshalJSON(state["circuit"], &circuit); err != nil {
		return r, err
	}
	r.CircuitGrants = len(circuit.AccountPermissions)
	for _, url := range circuit.DisabledTypeUrls {
		if !ibcpolicy.Pausable(url) {
			r.LegacyPauses = append(r.LegacyPauses, url)
		}
	}
	var dist distrtypes.GenesisState
	if err := cdc.UnmarshalJSON(state["distribution"], &dist); err != nil {
		return r, err
	}
	rewards := func(key string, coins sdk.DecCoins) {
		for _, coin := range coins {
			if strings.HasPrefix(coin.Denom, "ibc/") {
				r.VoucherEntries[key]++
			}
		}
	}
	rewards("community_pool", dist.FeePool.CommunityPool)
	for _, v := range dist.OutstandingRewards {
		rewards("outstanding/"+v.ValidatorAddress, v.OutstandingRewards)
	}
	for _, v := range dist.ValidatorAccumulatedCommissions {
		rewards("commission/"+v.ValidatorAddress, v.Accumulated.Commission)
	}
	for _, v := range dist.ValidatorCurrentRewards {
		rewards("current/"+v.ValidatorAddress, v.Rewards.Rewards)
	}
	for _, v := range dist.ValidatorHistoricalRewards {
		rewards("historical/"+v.ValidatorAddress, v.Rewards.CumulativeRewardRatio)
	}

	type coin struct{ Denom string }
	var game struct {
		ProviderList []struct {
			ID   string
			Rate coin
		}
	}
	if err := json.Unmarshal(state["structs"], &game); err != nil {
		return r, err
	}
	r.Providers = len(game.ProviderList)
	pools := map[string]string{}
	for _, p := range game.ProviderList {
		if p.ID == "" || p.Rate.Denom == "" {
			return r, fmt.Errorf("incomplete provider %q", p.ID)
		}
		pools[address(keeper.GetProviderCollateralPoolLocation(p.ID))] = p.Rate.Denom
		pools[address(keeper.GetProviderEarningsPoolLocation(p.ID))] = p.Rate.Denom
	}
	protected := map[string]string{}
	for _, name := range []string{authtypes.FeeCollectorName, distrtypes.ModuleName} {
		protected[address(authtypes.NewModuleAddress(name))] = name
	}
	var bank struct {
		Balances []struct {
			Address string
			Coins   []coin
		}
	}
	if err := json.Unmarshal(state["bank"], &bank); err != nil {
		return r, err
	}
	for _, b := range bank.Balances {
		for _, c := range b.Coins {
			if name, ok := protected[b.Address]; ok && strings.HasPrefix(c.Denom, "ibc/") {
				r.VoucherEntries[name]++
			}
			if rate, ok := pools[b.Address]; ok && c.Denom != "ualpha" && c.Denom != rate {
				r.UnexpectedPoolDenoms[b.Address]++
			}
		}
	}
	return r, nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/ibc_preflight export.json")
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
	if r.needsReview() {
		os.Exit(1)
	}
}
