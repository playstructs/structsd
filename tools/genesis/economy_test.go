package main

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
)

func scenario(t *testing.T) (*report, plan) {
	t.Helper()
	r, err := analyze(source(t), nil)
	require.NoError(t, err)
	return r, plan{Source: "pinned", Limit: "11", Distributions: []distribution{
		{"award", "mint", "11", []recipient{{"1-1", "1"}, {"1-2", "1"}, {"0-1", "1"}}},
		{"owed", "1-1", "7", []recipient{{"1-2", "1"}}},
	}}
}

func TestLedger(t *testing.T) {
	r, p := scenario(t)
	e, err := model(r, p)
	require.NoError(t, err)
	require.Equal(t, "11", e.Minted)
	require.Equal(t, "100000000000000000060", e.After["ualpha"])
	require.Equal(t, "4", e.After["uguild.0-1"])
	require.Len(t, e.Unsettled, 1)
	require.Equal(t, "4", e.Entries[0].Amount)
	require.Equal(t, "4", e.Entries[1].Amount)
	require.Equal(t, "3", e.Entries[2].Amount)
	require.Less(t, e.Entries[0].To, e.Entries[1].To)
	require.Less(t, e.Entries[1].To, e.Entries[2].To)
	require.Equal(t, "100000000000000000049", r.Supply["ualpha"])
	items := p.Distributions[0].Recipients
	items[2], items[0] = items[0], items[2]
	again, err := model(r, p)
	require.NoError(t, err)
	require.Equal(t, e, again)

	p.Distributions[0].Recipients = []recipient{{"1-1", "2"}, {"1-2", "1"}}
	e, err = model(r, p)
	require.NoError(t, err)
	got := map[string]string{}
	for _, v := range e.Entries {
		if v.From == "mint" {
			got[v.To] = v.Amount
		}
	}
	vault, err := types.VaultAddress("1-1")
	require.NoError(t, err)
	require.Equal(t, "7", got[vault.String()])
	require.Equal(t, "7", r.Accounts[vault.String()].Bank["ualpha"])
}

func TestRejectUnsafeDistributions(t *testing.T) {
	for name, alter := range map[string]func(*report, *plan){
		"no limit":            func(_ *report, p *plan) { p.Limit = "" },
		"over limit":          func(_ *report, p *plan) { p.Limit = "10" },
		"negative amount":     func(_ *report, p *plan) { p.Distributions[0].Amount = "-5" },
		"decimal":             func(_ *report, p *plan) { p.Distributions[0].Amount = "1.2" },
		"zero weight":         func(_ *report, p *plan) { p.Distributions[0].Recipients[0].Weight = "0" },
		"zero payout":         func(_ *report, p *plan) { p.Distributions[0].Amount = "1" },
		"noncanonical":        func(_ *report, p *plan) { p.Distributions[0].Amount = "011" },
		"unknown owner":       func(_ *report, p *plan) { p.Distributions[0].Recipients[0].To = "1-777" },
		"duplicate entry":     func(_ *report, p *plan) { p.Distributions[0].ID = "owed" },
		"no recipients":       func(_ *report, p *plan) { p.Distributions[0].Recipients = nil },
		"duplicate recipient": func(_ *report, p *plan) { p.Distributions[0].Recipients[0].To = "1-2" },
		"excluded":            func(_ *report, p *plan) { p.Exclude = []string{"1-2"} },
		"self":                func(_ *report, p *plan) { p.Distributions[1].From = "1-2" },
		"spend mint":          func(_ *report, p *plan) { p.Distributions[1].Amount = "8" },
		"cumulative overspend": func(_ *report, p *plan) {
			p.Distributions = append(p.Distributions, distribution{"second", "1-1", "1", []recipient{{"0-1", "1"}}})
		},
		"module account": func(r *report, p *plan) {
			for addr, v := range r.Accounts {
				if v.Class == "module" {
					p.Distributions[0].Recipients[0].To = addr
				}
			}
		},
		"vault alias": func(r *report, p *plan) {
			for addr, v := range r.Accounts {
				if v.Class == "player_vault" {
					p.Distributions[0].Recipients[0].To = addr
				}
			}
		},
		"supply mismatch": func(r *report, p *plan) { r.Supply["uguild.0-1"] = "2" },
		"supply overflow": func(_ *report, p *plan) {
			n := new(big.Int).Lsh(big.NewInt(1), 256)
			p.Limit = n.Sub(n, big.NewInt(1)).String()
			p.Distributions[0].Amount = p.Limit
		},
	} {
		t.Run(name, func(t *testing.T) { r, p := scenario(t); alter(r, &p); _, err := model(r, p); require.Error(t, err) })
	}
}

func TestSettlement(t *testing.T) {
	r, p := scenario(t)
	r.Accounts[""] = &account{Class: "invalid", Bank: amounts{"ualpha": "2"}}
	r.Supply.add("ualpha", "2")
	r.BankTotals.add("ualpha", "2")
	p.Settlements = []settlement{{"invalid", "invalid:", "burn", "ualpha", "2"}}
	e, err := model(r, p)
	require.NoError(t, err)
	require.Len(t, e.Unsettled, 1)
	require.NotContains(t, e.Unsettled, "")
	require.Equal(t, "2", e.Burned)
	require.Equal(t, "100000000000000000060", e.After["ualpha"])
	p.Settlements[0].From = r.Players["1-1"].PrimaryAddress
	_, err = model(r, p)
	require.Error(t, err)
}

func TestPlan(t *testing.T) {
	for _, s := range []string{
		`{"source_sha256":"pinned","extra":false}`,
		`{"source_sha256":"pinned","mint_limit_ualpha":"0","mint_limit_ualpha":"7"}`,
		`{"source_sha256":"pinned","MINT_LIMIT_UALPHA":"7"}`,
		`{"source_sha256":"pinned","distributions":[{"id":"a","id":"b"}]}`,
		`{"source_sha256":"wrong"}`, `{} []`, strings.Repeat("[", 40),
	} {
		_, err := parsePlan([]byte(s), "pinned")
		require.Error(t, err)
	}
	dir := t.TempDir()
	raw := []byte(fixture(t))
	path := filepath.Join(dir, "export.json")
	require.NoError(t, os.WriteFile(path, raw, 0600))
	_, p := scenario(t)
	p.Source = digestOf(raw)
	data, err := json.Marshal(p)
	require.NoError(t, err)
	input := filepath.Join(dir, "plan.json")
	require.NoError(t, os.WriteFile(input, data, 0600))
	var out bytes.Buffer
	require.NoError(t, run([]string{"model", "--plan", input, path}, &out))
	var a audit
	require.NoError(t, json.Unmarshal(out.Bytes(), &a))
	require.Equal(t, "11", a.Economy.Minted)
	require.Equal(t, digestOf(data), a.PlanSHA256)
	target := filepath.Join(dir, "candidate")
	require.ErrorContains(t, run([]string{"build", "--plan", input, "--out", target, path}, &out), "settle active agreements")
	require.NoDirExists(t, target)
}

func TestProtectGuildHoldings(t *testing.T) {
	d := source(t)
	d.State.Structs.AgreementList = []agreement{}
	r, err := analyze(d, nil)
	require.NoError(t, err)
	const denom = "uguild.0-1"
	var key, vault, pool, backing string
	for addr, a := range r.Accounts {
		switch a.Class {
		case "player_key":
			if a.Bank[denom] != "" {
				key = addr
			}
		case "player_vault":
			vault = addr
		case "provider_collateral":
			pool = addr
		case "guild_collateral":
			backing = addr
		}
	}
	for _, addr := range []string{vault, pool} {
		r.Accounts[addr].Bank.add(denom, "3")
		r.Supply.add(denom, "3")
		r.BankTotals.add(denom, "3")
	}
	p := plan{Limit: "0", Exclude: []string{"1-1"}}
	e, err := model(r, p)
	require.NoError(t, err)
	require.Equal(t, amounts{"ualpha": "5"}, e.Unsettled[key])
	require.Equal(t, "3", e.Unsettled[vault][denom])
	for _, addr := range []string{key, vault} {
		p.Settlements = []settlement{{"redirect", addr, "1-2", denom, "1"}}
		_, err = model(r, p)
		require.ErrorContains(t, err, "cannot redirect")
	}
	p = plan{Limit: "0"}
	e, err = model(r, p)
	require.NoError(t, err)
	require.Equal(t, e.Before, e.After)
	require.Equal(t, "6", e.balances[vault][denom])
	require.Equal(t, "4", e.balances[key][denom])
	require.Equal(t, r.Accounts[backing].Bank, e.balances[backing])
	require.Empty(t, e.Unsettled)
	require.Empty(t, e.balances[pool])
	outside := sdk.AccAddress(bytes.Repeat([]byte{26}, 20)).String()
	r.Accounts[""] = &account{Class: "invalid", Bank: amounts{denom: "3"}}
	r.Supply.add(denom, "3")
	r.BankTotals.add(denom, "3")
	p.Settlements = []settlement{{"invalid", "invalid:", outside, denom, "3"}}
	_, err = model(r, p)
	require.ErrorContains(t, err, "guild token recipient")
	for _, addr := range []string{backing, pool} {
		p = plan{Limit: "0", Distributions: []distribution{{"attempt", addr, "1", []recipient{{"1-2", "1"}}}}}
		_, err = model(r, p)
		require.Error(t, err)
	}
}
