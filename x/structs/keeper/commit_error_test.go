package keeper_test

import (
	"errors"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/types"
)

type failStructAttribute struct {
	sdk.EventManagerI
	failure error
}

func (m failStructAttribute) EmitTypedEvent(event sdk.Msg) error {
	if _, ok := event.(*types.EventStructAttribute); ok {
		return m.failure
	}
	return m.EventManagerI.EmitTypedEvent(event)
}

// The underlying attribute setter has already written when publication fails.
// As in BaseApp, publish the message cache only if the handler succeeds.
func TestRequiredAttributeFailureRollsBackMessage(t *testing.T) {
	for _, action := range []string{"activate", "deactivate", "batch", "build", "mine", "refine"} {
		t.Run(action, func(t *testing.T) {
			d := newDaily(t)
			var run func() error
			switch action {
			case "activate":
				run = func() error { return d.activate("5-1") }
			case "deactivate", "batch":
				require.NoError(t, d.activate("5-1"))
				d.at(0, 102)
				if action == "batch" {
					require.NoError(t, d.activate("5-2"))
					d.at(0, 103)
				}
				run = func() error {
					if action == "batch" {
						_, err := d.ms.StructDeactivateBatch(d.ctx, &types.MsgStructDeactivateBatch{Creator: d.signer, StructId: []string{"5-1", "5-2"}})
						return err
					}
					_, err := d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
					return err
				}
			case "build":
				msg := d.prepareBuild("5-1")
				run = func() error {
					_, err := d.ms.StructBuildComplete(d.ctx, msg)
					return err
				}
			case "mine":
				require.NoError(t, d.activate("5-1"))
				d.at(0, 101)
				run = func() error {
					_, err := d.solve("5-1", 234153180)
					return err
				}
			case "refine":
				require.NoError(t, d.activate("5-1"))
				d.at(0, 102)
				require.NoError(t, d.activate("5-2"))
				d.at(0, 103)
				run = func() error {
					_, err := d.solve("5-2", 8213968)
					return err
				}
			}

			parent := d.ctx
			state := func() *types.GenesisState {
				g := &types.GenesisState{
					GridList:            d.k.GetAllGridExport(parent),
					StructList:          d.k.GetAllStruct(parent),
					StructAttributeList: d.k.GetAllStructAttributeExport(parent),
					PlanetAttributeList: d.k.GetAllPlanetAttributeExport(parent),
				}
				d.k.ExportProduction(parent, g)
				return g
			}
			before, events := state(), len(parent.EventManager().Events())
			failure := errors.New("injected struct attribute publication failure")
			branch, write := parent.CacheContext()
			d.ctx = branch.WithEventManager(failStructAttribute{branch.EventManager(), failure})
			err := run()
			if err == nil {
				write()
			}
			d.ctx = parent
			require.ErrorIs(t, err, failure)
			require.Equal(t, before, state())
			require.Len(t, parent.EventManager().Events(), events)
			require.NoError(t, run(), "the same action or proof must still be usable")
			require.NotEqual(t, before, state())
		})
	}
}
