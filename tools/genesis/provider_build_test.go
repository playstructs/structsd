package main

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Exercise the serialized bank and auth state through both application imports.
// The provider has a different creator, pending revenue, and an existing vault.
// A deleted provider has only a recovery row and needs a new guild vault.
func TestProviderPayoutBuild(t *testing.T) {
	raw, p := appFixture(t)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	state := doc["app_state"].(map[string]any)
	g := state["structs"].(map[string]any)
	player, err := types.VaultAddress("1-2")
	require.NoError(t, err)
	guild, err := types.VaultAddress("0-1")
	require.NoError(t, err)
	g["vaultOwnerList"] = []string{"1-2"}
	g["providerCount"] = "3"
	g["providerList"] = []any{map[string]any{
		"id": "10-1", "index": "1", "owner": "1-2", "creator": g["playerList"].([]any)[1].(map[string]any)["primaryAddress"],
		"rate": map[string]any{"amount": "1", "denom": "ualpha"}, "pendingEarnings": "3", "closing": true,
	}}
	g["providerRecoveries"] = []any{map[string]any{"providerId": "10-2", "ownerId": "0-1", "rateDenom": "uguild.0-1"}}
	bank := state["bank"].(map[string]any)
	coinRow := func(denom, amount string) map[string]any { return map[string]any{"denom": denom, "amount": amount} }
	add := func(address string, coins ...map[string]any) {
		bank["balances"] = append(bank["balances"].([]any), map[string]any{"address": address, "coins": coins})
	}
	add(player.String(), coinRow("ualpha", "10"))
	add(keeper.GetProviderCollateralPoolLocation("10-1").String(), coinRow("ualpha", "6"), coinRow("uguild.0-1", "12"))
	add(keeper.GetProviderEarningsPoolLocation("10-1").String(), coinRow("ualpha", "9"))
	add(keeper.GetProviderEarningsPoolLocation("10-2").String(), coinRow("uguild.0-1", "14"))
	for _, row := range bank["supply"].([]any) {
		c := row.(map[string]any)
		n, err := integer(c["amount"].(string))
		require.NoError(t, err)
		switch c["denom"] {
		case "ualpha":
			c["amount"] = n.Add(n, big.NewInt(25)).String()
		case "uguild.0-1":
			c["amount"] = n.Add(n, big.NewInt(26)).String()
		}
	}
	raw = encode(t, doc)
	p.Source, p.Limit, p.Distributions = digestOf(raw), "0", nil
	var src export
	require.NoError(t, json.Unmarshal(raw, &src))
	r, err := analyze(&src, nil)
	require.NoError(t, err)
	build := func() ([]byte, *audit) {
		e, err := model(r, p)
		require.NoError(t, err)
		a := &audit{Economy: e, Plan: r.Plan}
		out, err := buildCandidate(raw, p, r, a)
		require.NoError(t, err)
		return out, a
	}
	first, a := build()
	second, b := build()
	require.Equal(t, first, second)
	require.Equal(t, a, b)
	require.Empty(t, a.Economy.ProviderHolds)
	require.Empty(t, a.Economy.Unsettled)
	require.Len(t, a.Economy.Entries, 4)
	var result export
	require.NoError(t, json.Unmarshal(first, &result))
	after, err := analyze(&result, nil)
	require.NoError(t, err)
	require.Empty(t, after.Providers)
	require.Empty(t, after.RecoveryOwners)
	require.Equal(t, r.Supply, after.Supply)
	require.Equal(t, after.Supply, after.BankTotals)
	require.Equal(t, amounts{"ualpha": "25", "uguild.0-1": "12"}, after.Accounts[player.String()].Bank)
	require.Equal(t, amounts{"uguild.0-1": "14"}, after.Accounts[guild.String()].Bank)
	require.Equal(t, r.Custody["guild_collateral"], after.Custody["guild_collateral"])
	for addr, acct := range r.Accounts {
		switch acct.Class {
		case "player_key":
			require.Equal(t, acct.Bank, after.Accounts[addr].Bank)
		case "provider_earnings", "provider_collateral":
			require.NotContains(t, after.Accounts, addr)
		}
	}
	again, err := model(after, plan{Limit: "0"})
	require.NoError(t, err)
	require.Empty(t, again.Entries)
	require.Empty(t, again.Changed)
}
