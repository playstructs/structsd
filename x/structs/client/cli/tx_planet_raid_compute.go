package cli

import "github.com/spf13/cobra"

func CmdPlanetRaidCompute() *cobra.Command {
	return timedCompute("raid", "planet-raid-compute [fleet ID]")
}
