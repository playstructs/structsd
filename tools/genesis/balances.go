package main

import (
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"sort"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// All monetary quantities are base-ten strings in JSON, including totals
// across accounts. Never pass them through floating point or machine ints.
type amounts map[string]string

func (m amounts) String() string {
	if len(m) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(m))
	for _, denom := range keys(m) {
		parts = append(parts, m[denom]+" "+denom)
	}
	return strings.Join(parts, ", ")
}

type account struct {
	Class, Owner  string
	Bank          amounts
	Delegations   map[string]position `json:",omitempty"`
	Unbonding     amounts             `json:",omitempty"`
	Redelegations []string            `json:",omitempty"`
}
type position struct{ Shares, FloorTokens string }

func integer(s string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok || n.Sign() < 0 || n.String() != s {
		return nil, fmt.Errorf("invalid nonnegative integer %q", s)
	}
	return n, nil
}

// add only accepts validated amounts.
func (m amounts) add(k, s string) {
	n, _ := new(big.Int).SetString(s, 10)
	if old, ok := m[k]; ok {
		v, _ := new(big.Int).SetString(old, 10)
		n.Add(n, v)
	}
	m[k] = n.String()
}
func (m amounts) merge(b amounts) {
	for k, s := range b {
		m.add(k, s)
	}
}
func coins(list []coin) (amounts, error) {
	m := amounts{}
	for _, c := range list {
		n, err := integer(c.Amount)
		if err != nil || n.Sign() == 0 || n.BitLen() > 256 || sdk.ValidateDenom(c.Denom) != nil || m[c.Denom] != "" {
			return nil, fmt.Errorf("invalid or duplicate coin %q %q", c.Amount, c.Denom)
		}
		m[c.Denom] = c.Amount
	}
	return m, nil
}

func validAddress(s string) bool {
	hrp, raw, err := bech32.DecodeAndConvert(s)
	return err == nil && hrp == "structs" && strings.ToLower(s) == s && sdk.VerifyAddressFormat(raw) == nil
}

func (r *report) register(addr, class, owner string) error {
	if r.Accounts[addr] != nil || !validAddress(addr) {
		return fmt.Errorf("invalid or conflicting %s address %q for %s", class, addr, owner)
	}
	r.Accounts[addr] = &account{Class: class, Owner: owner, Bank: amounts{}}
	return nil
}
func (r *report) protocol(raw sdk.AccAddress, class, id string) error {
	addr, err := bech32.ConvertAndEncode("structs", raw)
	if err != nil {
		return err
	}
	return r.register(addr, class, id)
}
func (r *report) lookup(addr string) *account {
	if a := r.Accounts[addr]; a != nil {
		return a
	}
	class := "unattributed"
	if !validAddress(addr) {
		class = "invalid"
		r.flag("invalid account address %q", addr)
	}
	a := &account{Class: class, Bank: amounts{}}
	r.Accounts[addr] = a
	return a
}

func (r *report) custody(d *export) error {
	g := d.State.Structs
	for _, a := range g.AddressList {
		id := "1-" + a.PlayerIndex
		p := r.Players[id]
		if p == nil {
			return fmt.Errorf("unknown player %s in address index", id)
		}
		if err := r.register(a.Address, "player_key", id); err != nil {
			return err
		}
		p.Addresses = append(p.Addresses, a.Address)
	}
	for id, p := range r.Players {
		a := r.Accounts[p.PrimaryAddress]
		if a == nil || a.Owner != id {
			return fmt.Errorf("primary address mismatch for %s", id)
		}
		sort.Strings(p.Addresses)
	}
	for _, v := range d.State.Auth.Accounts {
		switch v.Type {
		case "/cosmos.auth.v1beta1.ModuleAccount":
			raw := authtypes.NewModuleAddress(v.Name)
			addr, err := bech32.ConvertAndEncode("structs", raw)
			if err != nil || addr != v.Base.Address {
				return fmt.Errorf("module address mismatch for %q", v.Name)
			}
			if err := r.register(v.Base.Address, "module", v.Name); err != nil {
				return err
			}
		case "/cosmos.auth.v1beta1.BaseAccount":
		default:
			r.flag("review auth account %s %q before launch without vesting", v.Type, v.Vesting.Base.Address)
		}
	}
	for _, id := range g.VaultOwnerList {
		raw, err := types.VaultAddress(id)
		if err != nil {
			return err
		}
		class := "player_vault"
		if types.IsDepot(id) {
			guild, err := types.DepotGuild(id)
			if err != nil || r.Guilds[guild].ID == "" {
				return fmt.Errorf("unknown depot vault %s", id)
			}
			class = "depot_vault"
		} else if r.Guilds[id].ID != "" {
			class = "guild_vault"
		} else if r.Players[id] == nil {
			return fmt.Errorf("unknown vault owner %s", id)
		}
		if err = r.protocol(raw, class, id); err != nil {
			return err
		}
	}
	for id := range r.Guilds {
		if err := r.protocol(authtypes.NewModuleAddress(types.GuildBankCollateralPool+id), "guild_collateral", id); err != nil {
			return err
		}
	}
	pools := func(id string) error {
		if err := r.protocol(keeper.GetProviderCollateralPoolLocation(id), "provider_collateral", id); err != nil {
			return err
		}
		return r.protocol(keeper.GetProviderEarningsPoolLocation(id), "provider_earnings", id)
	}
	for id := range r.Providers {
		if err := pools(id); err != nil {
			return err
		}
	}
	for id := range r.RecoveryOwners {
		if err := pools(id); err != nil {
			return err
		}
	}
	var err error
	r.Supply, err = coins(d.State.Bank.Supply)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	unattributed := 0
	for _, b := range d.State.Bank.Balances {
		if seen[b.Address] || b.Coins == nil {
			return fmt.Errorf("duplicate or incomplete balance %q", b.Address)
		}
		seen[b.Address] = true
		a := r.lookup(b.Address)
		if a.Class == "unattributed" {
			unattributed++
		}
		a.Bank, err = coins(b.Coins)
		if err != nil {
			return fmt.Errorf("balance %q: %w", b.Address, err)
		}
		r.BankTotals.merge(a.Bank)
		if r.Custody[a.Class] == nil {
			r.Custody[a.Class] = amounts{}
		}
		r.Custody[a.Class].merge(a.Bank)
		if a.Class == "player_key" || a.Class == "player_vault" {
			r.Players[a.Owner].Bank.merge(a.Bank)
		}
		if strings.HasPrefix(a.Class, "provider_") && len(a.Bank) > 0 {
			r.flag("%s %s needs settlement %v", a.Owner, a.Class, a.Bank)
		}
	}
	if !maps.Equal(r.BankTotals, r.Supply) {
		r.flag("bank supply mismatch, reconcile every denomination")
	}
	if unattributed > 0 {
		r.flag("%d bank addresses outside recognized custody classes hold %v", unattributed, r.Custody["unattributed"])
	}
	for key, v := range r.Infusions {
		if a := r.Accounts[v.Address]; a == nil || a.Owner != v.OwnerID {
			r.flag("verify infusion ownership %s recorded as %s", key, v.OwnerID)
		}
	}
	return nil
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]{1,18})?$`)

func shares(s string) (*big.Rat, error) {
	if !decimal.MatchString(s) {
		return nil, fmt.Errorf("invalid staking shares %q", s)
	}
	v, _ := new(big.Rat).SetString(s)
	return v, nil
}

func (r *report) stakingIssue(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	r.StakingIssues = append(r.StakingIssues, message)
	r.Findings = append(r.Findings, message)
}

func (r *report) staking(d *export) error {
	s := d.State.Staking
	total, unbonding := new(big.Int), new(big.Int)
	bonded := new(big.Int)
	rates, remaining := map[string]*big.Rat{}, map[string]*big.Rat{}
	for _, v := range s.Validators {
		if v.Operator == "" || remaining[v.Operator] != nil {
			return fmt.Errorf("missing or duplicate validator %q", v.Operator)
		}
		t, err := integer(v.Tokens)
		if err != nil {
			return err
		}
		n, err := shares(v.Shares)
		if err != nil {
			return err
		}
		total.Add(total, t)
		switch v.Status {
		case stakingtypes.Bonded.String():
			bonded.Add(bonded, t)
		case stakingtypes.Unbonded.String(), stakingtypes.Unbonding.String():
		default:
			return fmt.Errorf("invalid validator status %q", v.Status)
		}
		r.Validators[v.Operator] = v
		remaining[v.Operator] = n
		if n.Sign() > 0 {
			rates[v.Operator] = new(big.Rat).Quo(new(big.Rat).SetInt(t), n)
		} else if t.Sign() > 0 {
			r.stakingIssue("validator %s has tokens without shares", v.Operator)
		}
	}
	for _, v := range s.Delegations {
		a := r.lookup(v.Delegator)
		if a.Delegations == nil {
			a.Delegations = map[string]position{}
		}
		n, err := shares(v.Shares)
		if err != nil || n.Sign() == 0 || rates[v.Validator] == nil || a.Delegations[v.Validator].Shares != "" {
			return fmt.Errorf("invalid or duplicate delegation %s to %s", v.Delegator, v.Validator)
		}
		remaining[v.Validator].Sub(remaining[v.Validator], n)
		value := new(big.Rat).Mul(n, rates[v.Validator])
		a.Delegations[v.Validator] = position{v.Shares, new(big.Int).Quo(value.Num(), value.Denom()).String()}
	}
	for id, n := range remaining {
		if n.Sign() != 0 {
			r.stakingIssue("delegation shares do not reconcile for %s", id)
		}
	}
	for _, v := range s.Unbonding {
		a := r.lookup(v.Delegator)
		if a.Unbonding == nil {
			a.Unbonding = amounts{}
		}
		for _, e := range v.Entries {
			n, err := integer(e.Balance)
			if err != nil {
				return err
			}
			unbonding.Add(unbonding, n)
			a.Unbonding.add(v.Validator, e.Balance)
		}
	}
	// Redelegated shares already appear at their destination.
	for _, v := range s.Redelegations {
		a := r.lookup(v.Delegator)
		a.Redelegations = append(a.Redelegations, v.Source+" -> "+v.Destination)
	}
	r.ValidatorTokens = total.String()
	r.Unbonding = unbonding.String()
	// Validator tokens and unbonding balances are claims on the SDK pools,
	// never an addition to supply. Unbonded validators still hold tokens.
	other := new(big.Int).Sub(total, bonded)
	other.Add(other, unbonding)
	for name, want := range map[string]*big.Int{stakingtypes.BondedPoolName: bonded, stakingtypes.NotBondedPoolName: other} {
		addr, err := bech32.ConvertAndEncode("structs", authtypes.NewModuleAddress(name))
		if err != nil {
			return err
		}
		held := "0"
		if a := r.Accounts[addr]; a != nil && a.Bank["ualpha"] != "" {
			held = a.Bank["ualpha"]
		}
		if held != want.String() {
			r.stakingIssue("%s holds %s ualpha, expected %s", name, held, want)
		}
	}
	return nil
}
