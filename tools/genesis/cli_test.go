package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	path, list := filepath.Join(dir, "export.json"), filepath.Join(dir, "players.json")
	data := []byte(fixture(t))
	require.NoError(t, os.WriteFile(path, data, 0600))
	require.NoError(t, os.WriteFile(list, []byte(`["1-1"]`), 0600))
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	var summary bytes.Buffer
	require.NoError(t, run([]string{"analyze", path}, &summary))
	require.Contains(t, summary.String(), hash)
	require.Contains(t, summary.String(), "Retain 13 Ore")
	args := []string{"exclusions", "--players", list, "--json", "--sha256", hash, path}
	var a, b bytes.Buffer
	require.NoError(t, run(args, &a))
	require.NoError(t, run(args, &b))
	require.Equal(t, a.String(), b.String())
	var r report
	require.NoError(t, json.Unmarshal(a.Bytes(), &r))
	require.Equal(t, "55", r.Height)
	require.Equal(t, hash, r.SHA256)
	require.Equal(t, "3", r.Exclusions.Stake)
	require.Equal(t, "100000000000000000012", r.Exclusions.Bank["ualpha"])
	for _, invalid := range [][]string{nil, {"build", path}, {"exclusions", path}, {"analyze", "--players", list, path}, {"analyze", "--sha256", "bad", path}, {"analyze", list}} {
		var out bytes.Buffer
		require.Error(t, run(invalid, &out))
		require.Empty(t, out.String())
	}
	for _, bad := range []string{`null`, `[]`, `["1-1","1-1"]`, `["1-3"]`, `["1-01"]`, `["0-1"]`, `{"players":["1-1"]}`, `["1-1"][]`} {
		require.NoError(t, os.WriteFile(list, []byte(bad), 0600))
		var out bytes.Buffer
		require.Error(t, run(args, &out), bad)
		require.Empty(t, out.String())
	}
	unchanged, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, unchanged)
}

func TestRejectAmbiguousInput(t *testing.T) {
	for name, change := range map[string]func(*export){
		"missing bank":            func(d *export) { d.State.Bank.Balances = nil },
		"missing grid":            func(d *export) { d.State.Structs.GridList = nil },
		"incomplete modern":       func(d *export) { d.State.Structs.ProductionVersion = new(uint32) },
		"wrong bond":              func(d *export) { d.State.Staking.Params.Bond = "stake" },
		"duplicate account":       func(d *export) { d.State.Bank.Balances[1].Address = d.State.Bank.Balances[0].Address },
		"duplicate player":        func(d *export) { d.State.Structs.PlayerList[1] = d.State.Structs.PlayerList[0] },
		"duplicate grant":         func(d *export) { d.State.Structs.PermissionList[1] = d.State.Structs.PermissionList[0] },
		"duplicate station":       func(d *export) { d.State.Structs.SubstationList[1] = d.State.Structs.SubstationList[0] },
		"duplicate balance denom": func(d *export) { d.State.Bank.Balances[1].Coins[1].Denom = "ualpha" },
		"duplicate grid":          func(d *export) { d.State.Structs.GridList[1] = d.State.Structs.GridList[0] },
		"duplicate delegation":    func(d *export) { d.State.Staking.Delegations[1] = d.State.Staking.Delegations[0] },
		"duplicate vault":         func(d *export) { d.State.Structs.VaultOwnerList[1] = "1-1" },
		"duplicate infusion":      func(d *export) { d.State.Structs.InfusionList[1] = d.State.Structs.InfusionList[0] },
		"missing player":          func(d *export) { d.State.Structs.AddressList[0].PlayerIndex = "5" },
		"conflicting primary": func(d *export) {
			d.State.Structs.PlayerList[1].PrimaryAddress = d.State.Structs.PlayerList[0].PrimaryAddress
		},
		"two key owners":     func(d *export) { d.State.Structs.AddressList[0].Address = d.State.Structs.AddressList[2].Address },
		"vault as key":       func(d *export) { d.State.Structs.AddressList[0].Address = d.State.Bank.Balances[2].Address },
		"missing fleet":      func(d *export) { d.State.Structs.PlayerList[1].FleetID = "9-2" },
		"wrong fleet":        func(d *export) { d.State.Structs.FleetList[0].Owner = "1-2" },
		"negative amount":    func(d *export) { d.State.Bank.Supply[0].Amount = "-3" },
		"fractional coins":   func(d *export) { d.State.Bank.Balances[0].Coins[0].Amount = "1.5" },
		"unknown validator":  func(d *export) { d.State.Staking.Delegations[0].Validator = "unknown" },
		"bad shares":         func(d *export) { d.State.Staking.Delegations[0].Shares = "0.0000000000000000001" },
		"malformed shares":   func(d *export) { d.State.Staking.Validators[0].Shares = "2/3" },
		"negative unbonding": func(d *export) { d.State.Staking.Unbonding[0].Entries[0].Balance = "-1" },
	} {
		t.Run(name, func(t *testing.T) {
			d := source(t)
			change(d)
			r, err := analyze(d, nil)
			require.Error(t, err)
			require.Nil(t, r)
		})
	}
}
