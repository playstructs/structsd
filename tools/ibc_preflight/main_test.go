package main

import (
	"encoding/json"
	"testing"

	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
)

func TestInspect(t *testing.T) {
	pool := address(keeper.GetProviderEarningsPoolLocation("10-2"))
	state := map[string]any{
		"ibc":          json.RawMessage(`{"client_genesis":{"params":{"allowed_clients":["*"]},"clients":[{"client_id":"09-localhost"}]},"connection_genesis":{"connections":[{"id":"connection-localhost"}]},"channel_genesis":{"channels":[],"commitments":[]}}`),
		"structs":      map[string]any{"providerList": []any{map[string]any{"id": "10-2", "rate": map[string]string{"denom": "ibc/RATE"}}}},
		"bank":         map[string]any{"balances": []any{}},
		"circuit":      map[string]any{"account_permissions": []any{}, "disabled_type_urls": []string{"/ibc.applications.transfer.v1.MsgTransfer"}},
		"distribution": map[string]any{"fee_pool": map[string]any{"community_pool": []any{}}, "outstanding_rewards": []any{}, "validator_accumulated_commissions": []any{}, "validator_current_rewards": []any{}, "validator_historical_rewards": []any{}},
	}
	run := func(data any) report {
		raw, err := json.Marshal(data)
		require.NoError(t, err)
		r, err := inspect(raw)
		require.NoError(t, err)
		return r
	}
	require.False(t, run(state).needsReview())
	vouchers := []map[string]string{{"denom": "ibc/VOUCHER", "amount": "1"}}
	state["bank"] = map[string]any{"balances": []any{
		map[string]any{"address": address(authtypes.NewModuleAddress(authtypes.FeeCollectorName)), "coins": vouchers},
		map[string]any{"address": address(authtypes.NewModuleAddress(distrtypes.ModuleName)), "coins": vouchers},
		map[string]any{"address": pool, "coins": []any{map[string]string{"denom": "ualpha"}, map[string]string{"denom": "ibc/RATE"}, map[string]string{"denom": "uguild.0-1"}, vouchers[0]}},
	}}
	state["circuit"] = map[string]any{"account_permissions": []any{map[string]string{"address": "operator"}}, "disabled_type_urls": []string{"/cosmos.gov.v1.MsgVote"}}
	state["distribution"] = map[string]any{
		"fee_pool":                          map[string]any{"community_pool": vouchers},
		"outstanding_rewards":               []any{map[string]any{"validator_address": "v", "outstanding_rewards": vouchers}},
		"validator_accumulated_commissions": []any{map[string]any{"validator_address": "v", "accumulated": map[string]any{"commission": vouchers}}},
		"validator_current_rewards":         []any{map[string]any{"validator_address": "v", "rewards": map[string]any{"rewards": vouchers}}},
		"validator_historical_rewards":      []any{map[string]any{"validator_address": "v", "rewards": map[string]any{"cumulative_reward_ratio": vouchers}}},
	}
	r := run(map[string]any{"app_state": state})
	require.True(t, r.needsReview())
	require.Equal(t, 1, r.CircuitGrants)
	require.Equal(t, []string{"/cosmos.gov.v1.MsgVote"}, r.LegacyPauses)
	require.Equal(t, map[string]int{pool: 2}, r.UnexpectedPoolDenoms)
	require.Equal(t, map[string]int{"distribution": 1, "fee_collector": 1, "community_pool": 1, "current/v": 1, "historical/v": 1, "commission/v": 1, "outstanding/v": 1}, r.VoucherEntries)
	delete(state["distribution"].(map[string]any), "validator_historical_rewards")
	raw, err := json.Marshal(state)
	require.NoError(t, err)
	_, err = inspect(raw)
	require.ErrorContains(t, err, "missing distribution.validator_historical_rewards")
}

func TestInspectPaths(t *testing.T) {
	var r report
	require.Error(t, r.inspectPaths([]byte("{}")))
	require.NoError(t, r.inspectPaths([]byte(`{
		"client_genesis":{"params":{"allowed_clients":["*"]},"clients":[{"client_id":"06-solomachine-1"},{"client_id":"07-tendermint-2"}]},
		"connection_genesis":{"connections":[{"id":"connection-0"}]},
		"channel_genesis":{"channels":[{"port_id":"transfer","channel_id":"channel-1"}],"commitments":[{}]}
	}`)))
	require.True(t, r.needsReview())
	require.Equal(t, []string{"*"}, r.AllowedClients)
	require.Equal(t, []string{"06-solomachine-1", "07-tendermint-2"}, r.ExternalClients)
	require.Equal(t, []string{"connection-0"}, r.ExternalConnections)
	require.Equal(t, []string{"channel-1"}, r.TransferChannels)
	require.Equal(t, 1, r.PendingPackets)
}
