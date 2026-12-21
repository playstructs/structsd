package cli

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/spf13/cobra"

	"structs/x/structs/types"
)

func CmdPlayerMe() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "player-me [player-id]",
		Short: "Show a player by address, ID or the first matching keyring entry",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			res, err := queryPlayerMe(cmd, args, types.NewQueryClient(clientCtx), clientCtx.Keyring)
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}

	flags.AddQueryFlagsToCmd(cmd)
	cmd.Flags().StringP("player-id", "I", "", "Lookup by Player ID")
	cmd.Flags().StringP("address", "A", "", "Lookup by associated Player Address")

	return cmd
}

func queryPlayerMe(cmd *cobra.Command, args []string, q types.QueryClient, keys keyring.Keyring) (*types.QueryGetPlayerResponse, error) {
	address, err := cmd.Flags().GetString("address")
	if err != nil {
		return nil, err
	}
	id, err := cmd.Flags().GetString("player-id")
	if err != nil {
		return nil, err
	}

	lookup := func(address string) (string, error) {
		res, err := q.Address(cmd.Context(), &types.QueryGetAddressRequest{Address: address})
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", fmt.Errorf("empty address response")
		}
		return res.PlayerId, nil
	}

	// Keep the original precedence, including the positional ID for older callers.
	switch {
	case address != "":
		id, err = lookup(address)
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, fmt.Errorf("no player associated with the supplied address")
		}
	case id == "" && len(args) == 1:
		id = args[0]
		if id == "" {
			return nil, fmt.Errorf("player ID cannot be empty")
		}
	case id == "":
		if keys == nil {
			return nil, fmt.Errorf("no keyring available, supply --address or --player-id")
		}
		records, err := keys.List()
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			if record == nil || record.PubKey == nil {
				return nil, fmt.Errorf("missing keyring public key")
			}
			addr, err := record.GetAddress()
			if err != nil {
				return nil, fmt.Errorf("could not resolve keyring address for %q: %w", record.Name, err)
			}
			id, err = lookup(addr.String())
			if err != nil {
				return nil, err
			}
			if id != "" {
				break
			}
		}
		if id == "" {
			return nil, fmt.Errorf("no player associated with any keyring address")
		}
	}

	res, err := q.Player(cmd.Context(), &types.QueryGetPlayerRequest{Id: id})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("empty player response")
	}
	return res, nil
}
