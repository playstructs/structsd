package main

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func providerSource(t *testing.T) *export {
	t.Helper()
	d := source(t)
	g := &d.State.Structs
	g.AgreementList = []agreement{}
	g.AllocationList = g.AllocationList[:1]
	return d
}

func fundPool(d *export, addr string, coins ...coin) {
	b := &d.State.Bank
	b.Balances = append(b.Balances, struct {
		Address string
		Coins   []coin
	}{addr, coins})
	total := amounts{}
	for _, c := range append(slices.Clone(b.Supply), coins...) {
		total.add(c.Denom, c.Amount)
	}
	b.Supply = nil
	for _, denom := range keys(total) {
		b.Supply = append(b.Supply, coin{denom, total[denom]})
	}
}

func TestProviderPayouts(t *testing.T) {
	d := providerSource(t)
	g := &d.State.Structs
	g.ProviderList = append(g.ProviderList, provider{ID: "10-2", Owner: "1-1"}, provider{ID: "10-3", Owner: "1-2"})
	g.ProviderRecoveries = append(g.ProviderRecoveries, struct{ ProviderID, OwnerID string }{"10-4", "0-1"})
	earnings := keeper.GetProviderEarningsPoolLocation("10-1").String()
	fundPool(d, earnings, coin{"uguild.0-1", "8"}, coin{"ualpha", "100000000000000000000"})
	fundPool(d, keeper.GetProviderCollateralPoolLocation("10-2").String(), coin{"ualpha", "4"})
	fundPool(d, keeper.GetProviderCollateralPoolLocation("10-4").String(), coin{"uguild.0-1", "9"})
	fundPool(d, keeper.GetProviderEarningsPoolLocation("10-4").String(), coin{"ualpha", "11"}, coin{"foreign", "21"})
	runModel := func() *economy {
		r, err := analyze(d, nil)
		require.NoError(t, err)
		require.Empty(t, r.Findings)
		e, err := model(r, plan{Limit: "0"})
		require.NoError(t, err)
		require.Equal(t, "100000000000000000000", r.Accounts[earnings].Bank["ualpha"])
		return e
	}
	e := runModel()
	require.Empty(t, e.ProviderHolds)
	require.Empty(t, e.Unsettled)
	require.Equal(t, e.Before, e.After)
	require.Equal(t, "0", e.Minted)
	require.Equal(t, "0", e.Burned)
	require.Len(t, e.Entries, 7)
	require.Len(t, e.Changed, 7)
	player, err := types.VaultAddress("1-1")
	require.NoError(t, err)
	guild, err := types.VaultAddress("0-1")
	require.NoError(t, err)
	require.Equal(t, amounts{"ualpha": "100000000000000000017", "uguild.0-1": "8"}, e.Changed[player.String()])
	require.Equal(t, amounts{"ualpha": "21", "uguild.0-1": "9", "foreign": "21"}, e.Changed[guild.String()])
	for _, m := range e.Entries {
		require.Empty(t, e.Changed[m.From])
		require.Contains(t, e.Changed, m.From)
		require.Equal(t, "provider-"+m.ProviderID+"-"+m.Pool, m.ID)
		switch m.Pool {
		case "earnings":
			require.Equal(t, keeper.GetProviderEarningsPoolLocation(m.ProviderID).String(), m.From)
		case "collateral":
			require.Equal(t, keeper.GetProviderCollateralPoolLocation(m.ProviderID).String(), m.From)
		default:
			t.Fatalf("unknown pool %q", m.Pool)
		}
		require.Equal(t, m.ProviderID == "10-4", m.Recovery)
		if m.Recovery {
			require.Equal(t, "0-1", m.OwnerID)
			require.Equal(t, guild.String(), m.To)
		} else {
			require.Contains(t, []string{"10-1", "10-2"}, m.ProviderID)
			require.Equal(t, "1-1", m.OwnerID)
			require.Equal(t, player.String(), m.To)
		}
	}
	slices.Reverse(g.ProviderList)
	slices.Reverse(d.State.Bank.Balances)
	for _, row := range d.State.Bank.Balances {
		slices.Reverse(row.Coins)
	}
	require.Equal(t, e, runModel())
}

func TestProviderHolds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*game, *plan)
		reason string
	}{
		{"agreement", func(g *game, _ *plan) { g.AgreementList = []agreement{{ID: "11-1", ProviderID: "10-1"}} }, "active agreements"},
		{"load", func(g *game, _ *plan) { g.GridList[0].AttributeID = "3-10-1" }, "agreement load"},
		{"reserve", func(g *game, _ *plan) { g.ProviderList[0].CollateralReserve = "0.000000000000000001" }, "reserve"},
		{"legacy reserve", func(g *game, _ *plan) { g.ProviderList[0].ReserveSetAside = true }, "reserve"},
		{"missing owner", func(g *game, _ *plan) { g.ProviderList[0].Owner = "1-999" }, "unknown provider owner"},
		{"address as owner", func(g *game, _ *plan) { g.ProviderList[0].Owner = g.PlayerList[0].PrimaryAddress }, "unknown provider owner"},
		{"excluded", func(_ *game, p *plan) { p.Exclude = []string{"1-1"} }, "no retained vault"},
		{"recovery", func(g *game, _ *plan) {
			g.ProviderList = []provider{}
			g.ProviderRecoveries = append(g.ProviderRecoveries, struct{ ProviderID, OwnerID string }{"10-1", "0-999"})
		}, "unknown provider owner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := providerSource(t)
			p := plan{Limit: "0"}
			tc.change(&d.State.Structs, &p)
			d.State.Structs.ProviderList = append(d.State.Structs.ProviderList, provider{ID: "10-2", Owner: "1-2"})
			fundPool(d, keeper.GetProviderEarningsPoolLocation("10-1").String(), coin{"uguild.0-1", "4"})
			fundPool(d, keeper.GetProviderCollateralPoolLocation("10-2").String(), coin{"ualpha", "3"})
			r, err := analyze(d, p.Exclude)
			require.NoError(t, err)
			require.Contains(t, r.ProviderHolds["10-1"], tc.reason)
			e, err := model(r, p)
			require.NoError(t, err)
			require.Contains(t, e.ProviderHolds["10-1"], tc.reason)
			require.Equal(t, amounts{"ualpha": "6"}, e.Unsettled[keeper.GetProviderCollateralPoolLocation("10-1").String()])
			require.Equal(t, amounts{"uguild.0-1": "4"}, e.Unsettled[keeper.GetProviderEarningsPoolLocation("10-1").String()])
			require.Len(t, e.Entries, 1)
			require.Equal(t, "10-2", e.Entries[0].ProviderID)
			out, err := buildCandidate(nil, p, r, &audit{Economy: e})
			require.ErrorContains(t, err, tc.reason)
			require.Nil(t, out)
		})
	}
}

func TestUnfundedProviderWithReserveBlocksReset(t *testing.T) {
	d := providerSource(t)
	g := &d.State.Structs
	g.ProviderList = append(g.ProviderList, provider{ID: "10-2", Owner: "1-1", ReserveSetAside: true})
	r, err := analyze(d, nil)
	require.NoError(t, err)
	p := plan{Limit: "0"}
	e, err := model(r, p)
	require.NoError(t, err)
	require.Empty(t, e.Unsettled)
	require.Contains(t, e.ProviderHolds, "10-2")
	_, err = buildCandidate(nil, p, r, &audit{Economy: e})
	require.ErrorContains(t, err, "unsettled collateral reserve")
}

func TestProviderVaultCannotAliasSigningKey(t *testing.T) {
	d := providerSource(t)
	g := &d.State.Structs
	g.ProviderList[0].Owner = "1-2"
	vault, err := types.VaultAddress("1-2")
	require.NoError(t, err)
	g.AddressList = append(g.AddressList, struct{ Address, PlayerIndex string }{vault.String(), "2"})
	r, err := analyze(d, nil)
	require.NoError(t, err)
	_, err = model(r, plan{Limit: "0"})
	require.ErrorContains(t, err, "vault collision")
}

func TestProviderPayoutCannotBeOverridden(t *testing.T) {
	pool := keeper.GetProviderCollateralPoolLocation("10-1").String()
	for _, d := range []*export{source(t), providerSource(t)} {
		r, err := analyze(d, nil)
		require.NoError(t, err)
		for _, to := range []string{"burn", "1-1", "1-2", "0-1"} {
			_, err := model(r, plan{Limit: "0", Settlements: []settlement{{"manual", pool, to, "ualpha", "6"}}})
			require.ErrorContains(t, err, "automatic")
		}
	}
	r, err := analyze(providerSource(t), nil)
	require.NoError(t, err)
	for _, tc := range []struct {
		row  distribution
		want string
	}{
		{distribution{"spend-credit", "1-1", "8", []recipient{{"1-2", "1"}}}, "insufficient"},
		{distribution{"provider-10-1-collateral", "1-1", "1", []recipient{{"1-2", "1"}}}, "duplicate"},
		{distribution{"spend-pool", pool, "1", []recipient{{"1-2", "1"}}}, "restricted"},
		{distribution{"pay-pool", "1-1", "1", []recipient{{pool, "1"}}}, "restricted"},
	} {
		_, err := model(r, plan{Limit: "0", Distributions: []distribution{tc.row}})
		require.ErrorContains(t, err, tc.want)
	}
	d := providerSource(t)
	d.State.Structs.ProviderRecoveries = append(d.State.Structs.ProviderRecoveries, struct{ ProviderID, OwnerID string }{"10-1", "1-2"})
	_, err = analyze(d, nil)
	require.ErrorContains(t, err, "duplicate recovery")
}
