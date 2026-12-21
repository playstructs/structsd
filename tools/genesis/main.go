// Command genesis inventories a structsd export and previews player exclusions.
// Builds use isolated in-memory applications and never broadcast.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
)

const usage = "usage: genesis analyze [--json] [--sha256 HASH] EXPORT.json\n       genesis exclusions --players IDS.json [--json] [--sha256 HASH] EXPORT.json\n       genesis model --plan PLAN.json EXPORT.json\n       genesis build --plan PLAN.json --out NEW_DIR EXPORT.json"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 || (args[0] != "analyze" && args[0] != "exclusions" && args[0] != "model" && args[0] != "build") {
		return fmt.Errorf("%s", usage)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	planPath := fs.String("plan", "", "pinned transformation plan")
	dir := fs.String("out", "", "unused candidate directory")
	planned := args[0] == "model" || args[0] == "build"
	asJSON := fs.Bool("json", false, "emit full JSON report")
	list := fs.String("players", "", "JSON array of player IDs")
	expected := fs.String("sha256", "", "expected export SHA-256")
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if fs.NArg() != 1 || planned != (*planPath != "") || (args[0] == "build") != (*dir != "") || (args[0] == "exclusions") != (*list != "") {
		return fmt.Errorf("%s", usage)
	}
	var ids []string
	if *list != "" {
		data, err := os.ReadFile(*list)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &ids); err != nil || len(ids) == 0 {
			return fmt.Errorf("expected a nonempty JSON array of player IDs in %s", *list)
		}
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	digest := digestOf(data)
	if *expected != "" && *expected != digest {
		return fmt.Errorf("export SHA-256 mismatch, got %s", digest)
	}
	var doc export
	if err = json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("decode export: %w", err)
	}
	if planned {
		return execute(args[0], *planPath, *dir, data, &doc, out)
	}
	r, err := analyze(&doc, ids)
	if err != nil {
		return err
	}
	r.SHA256 = digest
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	return r.summary(out)
}

func (r *report) summary(out io.Writer) error {
	fmt.Fprintf(out, "Read-only genesis review • %s • initial height %s\nSHA-256 %s\n", r.Chain, r.Height, r.SHA256)
	fmt.Fprintf(out, "%d players, %d guilds, %d substations, %d allocations, %d reactors\n", len(r.Players), len(r.Guilds), len(r.Stations), len(r.Allocations), len(r.Reactors))
	fmt.Fprintf(out, "Bank totals %v\nSupply %v\n", r.BankTotals, r.Supply)
	for _, k := range keys(r.Custody) {
		if k == "unattributed" {
			fmt.Fprintf(out, "  unassociated (count %d) %v\n", r.UnassociatedAddresses, r.Custody[k])
			continue
		}
		fmt.Fprintf(out, "  %-24s %v\n", k, r.Custody[k])
	}
	fmt.Fprintf(out, "Validator tokens %s ualpha, unbonding %s ualpha (already in bank pools)\n", r.ValidatorTokens, r.Unbonding)
	fmt.Fprintf(out, "Reset %d planets, %d structs, %d providers, %d agreements, %d depot units\n", r.Planets, r.Structs, len(r.Providers), len(r.Agreements), r.DepotUnits)
	fmt.Fprintf(out, "Generator fuel lost %s, no refund\n", r.GeneratorFuel)
	if x := r.Exclusions; x != nil {
		fmt.Fprintf(out, "Preview only • %d proposed exclusions, %s Ore, personal bank balances %v\n", len(x.IDs), x.Ore, x.Bank)
		fmt.Fprintf(out, "Stake at validator share rates (floored per delegation) %s ualpha, unbonding %s ualpha\n", x.Stake, x.Unbonding)
		fmt.Fprintf(out, "%d related objects, %d other players for review, %d permission rows\n", len(x.Objects), len(x.OtherPlayers), len(x.Permissions))
	}
	p := r.Plan
	fmt.Fprintf(out, "Retain %s Ore, reset %d fleets, create %d fleets, issue %d full-health Command Ships\n", p.Ore, p.ResetFleets, p.CreateFleets, p.Ships)
	fmt.Fprintf(out, "Online eligibility pending power recalculation at %d mW per ship\n", p.Draw)
	fmt.Fprintf(out, "%d findings\n", len(r.Findings))
	for i, f := range r.Findings {
		if i >= 12 {
			fmt.Fprintln(out, "  See --json for all findings")
			break
		}
		fmt.Fprintln(out, "  "+f)
	}
	_, err := fmt.Fprintln(out, "Model and build transfer settled provider pools to owner vaults. Pending decisions include validator mapping, exclusions and Alpha distributions. No state changed.")
	return err
}

func keys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
