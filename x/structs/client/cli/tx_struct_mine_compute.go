package cli

import (
	"github.com/spf13/cobra"
	"structs/x/structs/types"
)

func CmdStructMineCompute() *cobra.Command { return productionCompute("mine", types.MineKind) }
