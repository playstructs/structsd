package cli

import "github.com/spf13/cobra"

func CmdStructBuildCompute() *cobra.Command {
	return timedCompute("build", "struct-build-compute [struct ID]")
}
