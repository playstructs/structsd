package cmd

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"
	autoflag "cosmossdk.io/client/v2/autocli/flag"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"

	api "structs/api/structs/structs"
	"structs/app"
	structs "structs/x/structs/module"
)

// Build the real daemon tree in a child process. NewRootCmd seals the global
// SDK config, so a second invocation in the same process would panic.
func TestStructsAutoCLI(t *testing.T) {
	home := os.Getenv("STRUCTS_AUTOCLI_TEST_HOME")
	if home == "" {
		child := exec.Command(os.Args[0], "-test.run=^TestStructsAutoCLI$")
		child.Env = append(os.Environ(), "STRUCTS_AUTOCLI_TEST_HOME="+t.TempDir())
		out, err := child.CombinedOutput()
		require.NoError(t, err, string(out))
		return
	}
	app.DefaultNodeHome = home
	root := NewRootCmd()
	opts := (structs.AppModule{}).AutoCLIOptions()
	query := checkRPCCommands(t, root, "query", opts.Query, api.File_structs_structs_query_proto.Services().ByName("Query"))
	tx := checkRPCCommands(t, root, "tx", opts.Tx, api.File_structs_structs_tx_proto.Services().ByName("Msg"))

	require.Contains(t, query, "player-me")
	require.NotContains(t, tx, "update-params")
	require.NotContains(t, tx, "guild-create-compute")
	require.NotContains(t, tx, "guild-charter-consent")
	for _, name := range []string{"fleet-depot-buy", "fleet-depot-import"} {
		require.Contains(t, tx, name)
		require.NoError(t, tx[name].ValidateArgs(make([]string, 6)))
	}
	for _, name := range []string{"struct-build-compute", "planet-raid-compute", "struct-ore-mine-compute", "struct-ore-refine-compute", "fleet-depot-sell-compute"} {
		require.Contains(t, tx, name)
		require.NotNil(t, tx[name].Flag("proof-only"), name)
	}

	// Old scripts can still submit the deprecated fields to the handler.
	create := tx["guild-create"]
	for _, flag := range []string{"proof", "nonce", "address", "proof-pub-key", "proof-signature", "founder-player-id"} {
		require.NotNil(t, create.Flag(flag), flag)
		require.True(t, create.Flag(flag).Hidden, flag)
		require.NoError(t, create.Flags().Set(flag, "legacy"))
	}
	require.Contains(t, query["guild-charter"].Short, "legacy")

	quote := query["fleet-depot-quote"]
	for _, flag := range []string{"player-id", "operating-ambit", "slot", "struct-id", "recipient-depot-id", "quantity"} {
		require.NotEmpty(t, quote.Flag(flag).Usage, flag)
		require.Contains(t, quote.Example, "--"+flag)
	}
	require.Contains(t, quote.Long, "--player-id")
	require.Contains(t, quote.Long, "--struct-id")
	require.Contains(t, quote.Long, "--recipient-depot-id")
}

// Enumerate the service rather than counting commands. A missing mapping can
// silently fall back to a flags-only command, or be shadowed by another RPC.
func checkRPCCommands(t *testing.T, root *cobra.Command, group string, opts *autocliv1.ServiceCommandDescriptor, service protoreflect.ServiceDescriptor) map[string]*cobra.Command {
	t.Helper()
	require.Equal(t, string(service.FullName()), opts.Service)
	parent, rest, err := root.Find([]string{group, "structs"})
	require.NoError(t, err)
	require.Empty(t, rest)
	commands := make(map[string]*cobra.Command)
	for _, cmd := range parent.Commands() {
		require.NotContains(t, commands, cmd.Name())
		require.True(t, cmd.IsAvailableCommand(), cmd.CommandPath())
		commands[cmd.Name()] = cmd
	}
	byRPC := make(map[string]*autocliv1.RpcCommandOptions)
	for _, opt := range opts.RpcCommandOptions {
		require.NotContains(t, byRPC, opt.RpcMethod)
		require.NotNil(t, service.Methods().ByName(protoreflect.Name(opt.RpcMethod)), opt.RpcMethod)
		byRPC[opt.RpcMethod] = opt
	}
	used := make(map[string]string)
	for i := 0; i < service.Methods().Len(); i++ {
		method := service.Methods().Get(i)
		rpc := string(method.Name())
		opt := byRPC[rpc]
		require.NotNil(t, opt, "missing AutoCLI mapping for %s", method.FullName())
		// Governance updates are authority-only. Depot buys use the two
		// hand-written delivery modes checked above.
		if group == "tx" && (rpc == "UpdateParams" || rpc == "FleetDepotBuy") {
			require.True(t, opt.Skip, rpc)
			continue
		}
		require.False(t, opt.Skip, rpc)
		name, _, _ := strings.Cut(opt.Use, " ")
		require.NotContains(t, used, name, "%s conflicts with %s", rpc, used[name])
		used[name] = rpc
		cmd := commands[name]
		require.NotNil(t, cmd, "%s missing command %q", rpc, name)
		require.Equal(t, opt.Use, cmd.Use, rpc)
		checkRPCInputs(t, cmd, method.Input(), opt)
	}
	return commands
}

var wordBoundary = regexp.MustCompile("([a-z0-9])([A-Z])")

func checkRPCInputs(t *testing.T, cmd *cobra.Command, input protoreflect.MessageDescriptor, opt *autocliv1.RpcCommandOptions) {
	t.Helper()
	args := opt.PositionalArgs
	require.NoError(t, cmd.ValidateArgs(make([]string, len(args))))
	positional := make(map[string]bool)
	signer := autoflag.GetSignerFieldName(input)
	for _, arg := range args {
		require.NotNil(t, input.Fields().ByName(protoreflect.Name(arg.ProtoField)), cmd.Name())
		require.NotEqual(t, signer, arg.ProtoField, cmd.Name())
		require.False(t, positional[arg.ProtoField], cmd.Name())
		positional[arg.ProtoField] = true
		if arg.Optional {
			require.NoError(t, cmd.ValidateArgs(make([]string, len(args)-1)))
		}
	}
	for i := 0; i < input.Fields().Len(); i++ {
		field := input.Fields().Get(i)
		key := string(field.Name())
		if positional[key] {
			continue
		}
		if field.Message() != nil && field.Message().FullName() == "cosmos.base.query.v1beta1.PageRequest" {
			checkPaginationFlags(t, cmd)
			continue
		}
		name := opt.FlagOptions[key].GetName()
		if key == signer {
			name = "from"
		} else if name == "" {
			name = strings.ToLower(wordBoundary.ReplaceAllString(strings.ReplaceAll(key, "_", "-"), "$1-$2"))
		}
		flag := cmd.Flag(name)
		require.NotNil(t, flag, "%s missing --%s for %s", cmd.Name(), name, key)
		require.Equal(t, opt.FlagOptions[key].GetHidden(), flag.Hidden, "%s --%s", cmd.Name(), name)
	}
}

func checkPaginationFlags(t *testing.T, cmd *cobra.Command) {
	t.Helper()
	for _, name := range []string{"page-limit", "page-offset", "page-key", "page-reverse"} {
		flag := cmd.Flag(name)
		require.NotNil(t, flag, cmd.Name())
		require.False(t, flag.Hidden, cmd.Name())
		require.NotEmpty(t, flag.Usage, cmd.Name())
	}
	require.Contains(t, cmd.Flag("page-limit").Usage, "default 100, maximum 1000", cmd.Name())
	require.Contains(t, cmd.Flag("page-offset").Usage, "1000", cmd.Name())
	require.Contains(t, cmd.Flag("page-offset").Usage, "--page-key", cmd.Name())
	require.Contains(t, cmd.Flag("page-key").Usage, "next_key", cmd.Name())
	require.NotNil(t, cmd.Flag("page-count-total"), cmd.Name())
	require.True(t, cmd.Flag("page-count-total").Hidden, cmd.Name())
	require.NoError(t, cmd.Flags().Set("page-count-total", "true"))
}
