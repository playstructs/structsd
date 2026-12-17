package main

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	pool := keys(r.Accounts)
	var source string
	for _, v := range pool {
		if r.Accounts[v].Class == "provider_collateral" {
			source = v
		}
	}
	r.Accounts[""] = &account{Class: "invalid", Bank: amounts{"ualpha": "2"}}
	r.Supply.add("ualpha", "2")
	r.BankTotals.add("ualpha", "2")
	p.Settlements = []settlement{{"pool", source, "1-2", "ualpha", "6"}, {"invalid", "invalid:", "burn", "ualpha", "2"}}
	e, err := model(r, p)
	require.NoError(t, err)
	require.Empty(t, e.Unsettled)
	require.Equal(t, "2", e.Burned)
	require.Equal(t, "100000000000000000060", e.After["ualpha"])
	p.Settlements[0].To = "burn"
	_, err = model(r, p)
	require.Error(t, err)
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
	require.ErrorContains(t, run([]string{"build", "--plan", input, "--out", target, path}, &out), "unresolved balances")
	require.NoDirExists(t, target)
}
