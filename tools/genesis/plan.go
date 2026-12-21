package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// A plan is tied to one exact export. Amounts are integer micro-Alpha, never
// display Alpha. Settlement rows may also move an existing non-Alpha denom.
type plan struct {
	Source        string         `json:"source_sha256"`
	Chain         string         `json:"chain_id"`
	Time          string         `json:"genesis_time"`
	Exclude       []string       `json:"exclude_players"`
	Drop          []string       `json:"drop_allocations"`
	Limit         string         `json:"mint_limit_ualpha"`
	Distributions []distribution `json:"distributions"`
	Settlements   []settlement   `json:"settlements"`
}

type distribution struct {
	ID         string      `json:"id"`
	From       string      `json:"from"`
	Amount     string      `json:"amount_ualpha"`
	Recipients []recipient `json:"recipients"`
}
type recipient struct {
	To     string `json:"to"`
	Weight string `json:"weight"`
}
type settlement struct {
	ID     string `json:"id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Denom  string `json:"denom"`
	Amount string `json:"amount"`
}

// encoding/json otherwise accepts duplicate fields, including case variants.
// Reject them before interpreting a mint limit, recipient or source hash.
func checkKeys(d *json.Decoder, depth int) error {
	if depth > 32 {
		return fmt.Errorf("excessive nesting in plan")
	}
	t, err := d.Token()
	if err != nil {
		return err
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return nil
	}
	seen := map[string]bool{}
	for d.More() {
		if t == json.Delim('{') {
			tok, err := d.Token()
			if err != nil {
				return err
			}
			k, ok := tok.(string)
			if !ok || seen[k] || k != strings.ToLower(k) {
				return fmt.Errorf("invalid or duplicate plan field %q", k)
			}
			seen[k] = true
		}
		if err := checkKeys(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func parsePlan(raw []byte, source string) (plan, error) {
	var p plan
	if err := checkKeys(json.NewDecoder(bytes.NewReader(raw)), 0); err != nil {
		return p, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, err
	}
	if _, err := d.Token(); err != io.EOF {
		return p, fmt.Errorf("trailing data in plan")
	}
	if p.Source != source {
		return p, fmt.Errorf("plan source_sha256 must match %s", source)
	}
	return p, nil
}

func digestOf(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type shipReview struct {
	Fleet, Ship                          string
	Online                               bool
	CapacityMW, SecondaryMW, AllocatedMW uint64
}
type audit struct {
	Mode                              string
	SourceAgreements                  int
	SourceGeneratorFuel               string
	Ships                             map[string]shipReview `json:",omitempty"`
	SourceSHA256, PlanSHA256          string
	GenesisSHA256                     string `json:",omitempty"`
	SourceChain, Height               string
	CandidateChain                    string `json:",omitempty"`
	Plan                              fleetPlan
	Exclusions                        *impact `json:",omitempty"`
	Economy                           *economy
	Findings                          []string
	RemovedAllocations, RemovedGrants []string
	ShipsOnline, ShipsOffline         int
}

func execute(action, path, outDir string, data []byte, d *export, out io.Writer) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	p, err := parsePlan(raw, digestOf(data))
	if err != nil {
		return err
	}
	r, err := analyze(d, p.Exclude)
	if err != nil {
		return err
	}
	ledger, err := model(r, p)
	if err != nil {
		return err
	}
	a := &audit{Mode: "model", SourceAgreements: len(r.Agreements), SourceGeneratorFuel: r.GeneratorFuel, SourceSHA256: p.Source, PlanSHA256: digestOf(raw), SourceChain: r.Chain, Height: r.Height, Plan: r.Plan, Exclusions: r.Exclusions, Economy: ledger, Findings: r.Findings}
	if action == "build" {
		if _, err := os.Lstat(outDir); !os.IsNotExist(err) {
			return fmt.Errorf("choose an unused output directory %q", outDir)
		}
		b, err := buildCandidate(data, p, r, a)
		if err != nil {
			return err
		}
		a.GenesisSHA256 = digestOf(b)
		a.CandidateChain = p.Chain
		a.Mode = "height-preserving rehearsal"
		a.Plan.Activation = "verified after grid rebuild"
		report, err := json.MarshalIndent(a, "", "  ")
		if err != nil {
			return err
		}
		if err = os.Mkdir(outDir, 0700); err != nil {
			return err
		}
		// Only publish genesis after both imports and the audit have succeeded.
		if err = writeNew(outDir, "audit.json", append(report, '\n')); err != nil {
			return err
		}
		if err = writeNew(outDir, "genesis.json", b); err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "Rehearsal candidate %s/genesis.json\nSHA-256 %s\n%d Command Ships online, %d offline\nAudit %s/audit.json\n", outDir, a.GenesisSHA256, a.ShipsOnline, a.ShipsOffline, outDir)
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(a)
}

func writeNew(dir, name string, data []byte) error {
	f, err := os.OpenFile(dir+"/"+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
