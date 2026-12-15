package cli

import (
	"github.com/spf13/cobra"
	"structs/x/structs/types"
)

func CmdStructRefineCompute() *cobra.Command { return productionCompute("refine", types.RefineKind) }
