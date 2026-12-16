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
}

func (r report) needsReview() bool {
	return r.CircuitGrants+len(r.LegacyPauses)+len(r.VoucherEntries)+len(r.UnexpectedPoolDenoms) != 0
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
