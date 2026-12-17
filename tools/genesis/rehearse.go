package main

import (
	"fmt"
	"math/big"
	"os"

	"cosmossdk.io/log"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmt "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	sdk "github.com/cosmos/cosmos-sdk/types"
	genutil "github.com/cosmos/cosmos-sdk/x/genutil/types"

	"structs/app"
	"structs/cmd/structsd/cmd"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func init() { cmd.InitSDKConfig() }

type options string

func (o options) Get(k string) any {
	if k == "home" {
		return string(o)
	}
	return nil
}

type checks struct {
	ctx sdk.Context
	err error
}

func (c *checks) RegisterRoute(module, route string, check sdk.Invariant) {
	if c.err != nil {
		return
	}
	if msg, broken := check(c.ctx); broken {
		c.err = fmt.Errorf("%s/%s: %s", module, route, msg)
	}
}

// The first import intentionally has no fleets. Loading each missing fleet
// through the normal cache builds its ship against the reconstructed grid.
// The second import reads the exact serialized candidate, with no repairs.
func importCandidate(doc *genutil.AppGenesis, g *types.GenesisState, a *audit, verify bool) error {
	home, err := os.MkdirTemp("", "structs-genesis-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	b, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, options(home), baseapp.SetChainID(doc.ChainID))
	if err != nil {
		return err
	}
	defer b.Close()
	params := doc.Consensus.Params.ToProto()
	response, err := b.InitChain(&abci.RequestInitChain{ChainId: doc.ChainID, Time: doc.GenesisTime, InitialHeight: doc.InitialHeight, AppStateBytes: doc.AppState, ConsensusParams: &params})
	if err != nil {
		return err
	}
	updates, err := cmt.PB2TM.ValidatorUpdates(response.Validators)
	if err != nil {
		return err
	}
	powers := map[string]int64{}
	for _, v := range updates {
		powers[string(v.Address)] = v.VotingPower
	}
	for _, v := range doc.Consensus.Validators {
		key := string(v.PubKey.Address())
		if v.Power <= 0 || powers[key] != v.Power {
			return fmt.Errorf("consensus and staking disagree for %X", v.Address)
		}
		delete(powers, key)
	}
	if len(powers) != 0 {
		return fmt.Errorf("consensus omits staking validators")
	}
	ctx := b.NewContextLegacy(false, cmtproto.Header{ChainID: doc.ChainID, Height: doc.InitialHeight, Time: doc.GenesisTime})
	k := b.StructsKeeper
	cc := k.NewCurrentContext(ctx)
	for _, v := range g.AllocationList {
		load := cc.GetGridAttribute(keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, v.SourceObjectId))
		if load > cc.GetEffectiveGridCapacity(v.SourceObjectId) {
			return fmt.Errorf("overloaded source %s, review allocation %s", v.SourceObjectId, v.Id)
		}
	}
	if !verify {
		for i := range g.PlayerList {
			p := &g.PlayerList[i]
			fleet, err := cc.GetFleet(p.Index)
			if err != nil {
				return err
			}
			f := fleet.GetFleet()
			p.FleetId = f.Id
			f.LocationType = types.ObjectType_planet
			f.Status = types.FleetStatus_onStation
			s := fleet.GetCommandStruct()
			g.FleetList = append(g.FleetList, f)
			g.StructList = append(g.StructList, s.GetStruct())
			g.StructAttributeList = append(g.StructAttributeList,
				&types.StructAttributeRecord{AttributeId: s.HealthAttributeId, Value: s.GetHealth()},
				&types.StructAttributeRecord{AttributeId: s.StatusAttributeId, Value: uint64(s.GetStatus())})
		}
		if err := cc.CommitAll(); err != nil {
			return err
		}
		g.StructCount = k.GetStructCount(ctx)
		return nil
	}
	a.Ships = map[string]shipReview{}
	ore := new(big.Int)
	for _, p := range g.PlayerList {
		f, ok := k.GetFleet(ctx, p.FleetId)
		if !ok || f.Owner != p.Id || f.LocationId != "" {
			return fmt.Errorf("bad fleet for %s", p.Id)
		}
		s, ok := k.GetStruct(ctx, f.CommandStruct)
		if !ok || s.Type != types.CommandStructTypeId || s.Owner != p.Id || s.LocationId != f.Id {
			return fmt.Errorf("bad Command Ship for %s", p.Id)
		}
		ship := cc.GetStruct(s.Id)
		if ship.GetHealth() != a.Plan.Health || ship.IsDestroyed() || !ship.IsBuilt() {
			return fmt.Errorf("bad ship status for %s", p.Id)
		}
		owner := cc.GetPlayer(p.Id)
		ore.Add(ore, new(big.Int).SetUint64(owner.GetStoredOre()))
		a.Ships[p.Id] = shipReview{f.Id, s.Id, ship.GetStatus()&types.StructStateOnline != 0, owner.GetCapacity(), owner.GetCapacitySecondary(), owner.GetLoad()}
		draw := uint64(types.PlayerPassiveDraw)
		if ship.GetStatus()&types.StructStateOnline != 0 {
			a.ShipsOnline++
			draw += a.Plan.Draw
			if !owner.CanSupportLoadAddition(0) {
				return fmt.Errorf("unsupported online ship for %s", p.Id)
			}
		} else {
			a.ShipsOffline++
			if owner.CanSupportLoadAddition(a.Plan.Draw) {
				return fmt.Errorf("unexpected offline ship for %s", p.Id)
			}
		}
		if owner.GetStructsLoad() != draw {
			return fmt.Errorf("wrong ship load for %s", p.Id)
		}
	}
	for denom, n := range a.Economy.After {
		if b.BankKeeper.GetSupply(ctx, denom).Amount.String() != n {
			return fmt.Errorf("import changed %s supply", denom)
		}
	}
	if ore.String() != a.Plan.Ore || a.ShipsOnline+a.ShipsOffline != a.Plan.Ships {
		return fmt.Errorf("import changed player Ore or fleet count")
	}
	// Compare every bank row, including unchanged accounts and shared pools.
	expectedCoins := 0
	for _, coins := range a.Economy.balances {
		expectedCoins += len(coins)
	}
	b.BankKeeper.IterateAllBalances(ctx, func(addr sdk.AccAddress, c sdk.Coin) bool {
		if a.Economy.balances[addr.String()][c.Denom] != c.Amount.String() {
			err = fmt.Errorf("import changed %s balance at %s", c.Denom, addr)
			return true
		}
		expectedCoins--
		return false
	})
	if err != nil {
		return err
	}
	if expectedCoins != 0 {
		return fmt.Errorf("import missing bank balances")
	}
	c := checks{ctx: ctx}
	keeper.RegisterInvariants(&c, k)
	return c.err
}
