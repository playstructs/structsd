package main

import (
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"structs/x/structs/types"
)

type movement struct{ ID, From, To, Denom, Amount string }
type economy struct {
	Before, After             amounts
	Minted, Burned, MintLimit string
	Entries                   []movement
	Changed                   map[string]amounts
	Unsettled                 map[string]amounts
	balances                  map[string]amounts
}

type ledger struct {
	r               *report
	e               *economy
	excluded        map[string]bool
	vaults          map[string]string
	owners          map[string]string
	debits, credits map[string]amounts
	ids             map[string]bool
}

func positive(s string) (*big.Int, error) {
	n, err := integer(s)
	if err != nil || n.Sign() == 0 || n.BitLen() > 256 {
		return nil, fmt.Errorf("expected a positive integer up to 256 bits, got %q", s)
	}
	return n, nil
}

var entryID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$`)

func (l *ledger) claim(id string) error {
	if !entryID.MatchString(id) || l.ids[id] {
		return fmt.Errorf("invalid or duplicate entry ID %q", id)
	}
	l.ids[id] = true
	return nil
}

func (l *ledger) resolve(target string) (string, error) {
	if a, ok := l.vaults[target]; ok && !l.excluded[target] {
		return a, nil
	}
	// Vault destinations must specify the canonical owner. A bare address is
	// reserved for signing accounts, including new recipients without a player.
	a := l.r.Accounts[target]
	if !validAddress(target) || l.owners[target] != "" || (a != nil && (l.excluded[a.Owner] || (a.Class != "player_key" && a.Class != "unattributed"))) {
		return "", fmt.Errorf("invalid or restricted account %q", target)
	}
	return target, nil
}

func (l *ledger) record(m movement) error {
	if m.From == m.To {
		return fmt.Errorf("self-payment in %s", m.ID)
	}
	if m.From != "mint" {
		if l.debits[m.From] == nil {
			l.debits[m.From] = amounts{}
		}
		l.debits[m.From].add(m.Denom, m.Amount)
	}
	if m.To != "burn" {
		if l.credits[m.To] == nil {
			l.credits[m.To] = amounts{}
		}
		l.credits[m.To].add(m.Denom, m.Amount)
	}
	l.e.Entries = append(l.e.Entries, m)
	return nil
}

// Largest remainder apportionment. Resolve ties by address so changing the
// order of recipients cannot redirect a single micro-Alpha.
func (l *ledger) split(v distribution) error {
	if err := l.claim(v.ID); err != nil {
		return err
	}
	budget, err := positive(v.Amount)
	if err != nil {
		return err
	}
	from := v.From
	if from != "mint" {
		from, err = l.resolve(from)
		if err != nil {
			return err
		}
	}
	type share struct {
		addr                string
		weight, credit, rem *big.Int
	}
	var rows []share
	seen := map[string]bool{}
	total := new(big.Int)
	for _, item := range v.Recipients {
		addr, err := l.resolve(item.To)
		if err != nil {
			return err
		}
		if seen[addr] {
			return fmt.Errorf("duplicate recipient in %s", v.ID)
		}
		seen[addr] = true
		weight, err := positive(item.Weight)
		if err != nil {
			return err
		}
		total.Add(total, weight)
		rows = append(rows, share{addr, weight, new(big.Int), new(big.Int)})
	}
	if len(rows) == 0 {
		return fmt.Errorf("empty distribution %s", v.ID)
	}
	left := new(big.Int).Set(budget)
	for _, row := range rows {
		row.credit.QuoRem(new(big.Int).Mul(budget, row.weight), total, row.rem)
		left.Sub(left, row.credit)
	}
	sort.Slice(rows, func(i, j int) bool {
		if cmp := rows[i].rem.Cmp(rows[j].rem); cmp != 0 {
			return cmp > 0
		}
		return rows[i].addr < rows[j].addr
	})
	for i, row := range rows {
		if int64(i) < left.Int64() {
			row.credit.Add(row.credit, big.NewInt(1))
		}
		if row.credit.Sign() == 0 {
			return fmt.Errorf("%s would award zero to %s", v.ID, row.addr)
		}
		if err = l.record(movement{v.ID, from, row.addr, "ualpha", row.credit.String()}); err != nil {
			return err
		}
	}
	return nil
}

func (l *ledger) needsSettlement(a *account) bool {
	return a.Class == "invalid" || strings.HasPrefix(a.Class, "provider_") || l.excluded[a.Owner] && (a.Class == "player_key" || a.Class == "player_vault")
}
func (l *ledger) settle(v settlement) error {
	if err := l.claim(v.ID); err != nil {
		return err
	}
	if _, err := positive(v.Amount); err != nil {
		return err
	}
	from := v.From
	if strings.HasPrefix(from, "invalid:") {
		from = strings.TrimPrefix(from, "invalid:")
	}
	a := l.r.Accounts[from]
	if a == nil || !l.needsSettlement(a) || a.Bank[v.Denom] == "" || (a.Class == "invalid") != strings.HasPrefix(v.From, "invalid:") {
		return fmt.Errorf("invalid settlement source or currency for %s", v.ID)
	}
	to := v.To
	if to == "burn" {
		if v.Denom != "ualpha" || strings.HasPrefix(a.Class, "provider_") {
			return fmt.Errorf("cannot burn %s from %s", v.Denom, a.Class)
		}
	} else {
		var err error
		to, err = l.resolve(to)
		if err != nil {
			return err
		}
	}
	return l.record(movement{v.ID, from, to, v.Denom, v.Amount})
}

func model(r *report, p plan) (*economy, error) {
	if !maps.Equal(r.BankTotals, r.Supply) {
		return nil, fmt.Errorf("source bank supply mismatch")
	}
	limit, err := integer(p.Limit)
	if err != nil || limit.BitLen() > 256 {
		return nil, fmt.Errorf("invalid mint_limit_ualpha")
	}
	e := &economy{Before: r.Supply, After: amounts{}, MintLimit: p.Limit, Changed: map[string]amounts{}, Unsettled: map[string]amounts{}, balances: map[string]amounts{}}
	l := ledger{r: r, e: e, excluded: map[string]bool{}, vaults: map[string]string{}, owners: map[string]string{}, debits: map[string]amounts{}, credits: map[string]amounts{}, ids: map[string]bool{}}
	for _, id := range p.Exclude {
		l.excluded[id] = true
	}
	for _, id := range append(keys(r.Players), keys(r.Guilds)...) {
		raw, err := types.VaultAddress(id)
		if err != nil {
			return nil, err
		}
		addr, err := bech32.ConvertAndEncode("structs", raw)
		if err != nil {
			return nil, err
		}
		if a := r.Accounts[addr]; a != nil && a.Owner != id {
			return nil, fmt.Errorf("unresolved vault collision %s", id)
		}
		l.vaults[id], l.owners[addr] = addr, id
	}
	for _, v := range p.Settlements {
		if err := l.settle(v); err != nil {
			return nil, err
		}
	}
	for _, v := range p.Distributions {
		if err := l.split(v); err != nil {
			return nil, err
		}
	}
	minted, burned := new(big.Int), new(big.Int)
	for _, m := range e.Entries {
		n, _ := integer(m.Amount)
		if m.From == "mint" {
			minted.Add(minted, n)
		}
		if m.To == "burn" {
			burned.Add(burned, n)
		}
	}
	if minted.Cmp(limit) > 0 {
		return nil, fmt.Errorf("mint %s exceeds limit %s", minted, limit)
	}
	e.Minted, e.Burned = minted.String(), burned.String()
	for addr, a := range r.Accounts {
		e.balances[addr] = maps.Clone(a.Bank)
	}
	// No entry can spend the proceeds of another entry in the same plan.
	for _, addr := range keys(l.debits) {
		for _, denom := range keys(l.debits[addr]) {
			debit, _ := integer(l.debits[addr][denom])
			balance, err := integer(e.balances[addr][denom])
			if err != nil || balance.Cmp(debit) < 0 {
				return nil, fmt.Errorf("insufficient %s at %q", denom, addr)
			}
			if balance.Sub(balance, debit).Sign() == 0 {
				delete(e.balances[addr], denom)
			} else {
				e.balances[addr][denom] = balance.String()
			}
		}
		e.Changed[addr] = e.balances[addr]
	}
	for addr, coins := range l.credits {
		if e.balances[addr] == nil {
			e.balances[addr] = amounts{}
		}
		e.balances[addr].merge(coins)
		e.Changed[addr] = e.balances[addr]
	}
	for addr, b := range e.balances {
		if len(b) == 0 {
			continue
		}
		e.After.merge(b)
		if a := r.Accounts[addr]; a != nil && l.needsSettlement(a) {
			e.Unsettled[addr] = b
		}
	}
	expected := maps.Clone(e.Before)
	alpha := new(big.Int)
	if s := expected["ualpha"]; s != "" {
		alpha, _ = integer(s)
	}
	alpha.Add(alpha, minted).Sub(alpha, burned)
	if alpha.BitLen() > 256 {
		return nil, fmt.Errorf("Alpha supply overflow")
	}
	if alpha.Sign() == 0 {
		delete(expected, "ualpha")
	} else {
		expected["ualpha"] = alpha.String()
	}
	if !maps.Equal(e.After, expected) {
		return nil, fmt.Errorf("unreconciled bank delta")
	}
	return e, nil
}
