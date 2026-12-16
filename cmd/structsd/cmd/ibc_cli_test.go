package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/stretchr/testify/require"
)

func TestIBCVaultCLI(t *testing.T) {
	sender, err := bech32.ConvertAndEncode("structs", bytes.Repeat([]byte{1}, 20))
	require.NoError(t, err)
	vault, err := bech32.ConvertAndEncode("structs", bytes.Repeat([]byte{2}, 20))
	require.NoError(t, err)
	for _, command := range []string{"vault-ibc-transfer", "player-send", "address-revoke", "provider-recover-balance"} {
		t.Run(command, func(t *testing.T) {
			home := t.TempDir()
			args := []string{"tx", "structs", command}
			if command == "vault-ibc-transfer" {
				args = append(args, "0-12", "channel-9", "osmo1receiver", "7ualpha", "--packet-timeout-height", "123", "--packet-timeout-revision", "4", "--packet-timeout-timestamp", "1900000000000000000", "--packet-memo", "packet", "--note", "transaction")
			} else if command == "address-revoke" {
				args = append(args, vault, "--priority-denoms", "uguild.0-1,uatom")
			} else if command == "provider-recover-balance" {
				args = append(args, "10-42")
			} else {
				args = append(args, vault, sender, "7ualpha", "--from-owner-id", "0-12")
			}
			args = append(args, "--generate-only", "--offline", "--from", sender, "--home", home, "--chain-id", "", "--account-number", "1", "--sequence", "1")
			encoded, err := json.Marshal(args)
			require.NoError(t, err)
			child := exec.Command(os.Args[0], "-test.run=^TestReactorCLIProcess$")
			child.Env = append(os.Environ(), "STRUCTS_REACTOR_CLI_TEST_ARGS="+string(encoded), "STRUCTS_REACTOR_CLI_TEST_HOME="+home)
			var stderr bytes.Buffer
			child.Stderr = &stderr
			out, err := child.Output()
			require.NoError(t, err, stderr.String())
			var tx struct {
				Body struct {
					Messages []map[string]any
					Memo     string
				}
			}
			require.NoError(t, json.Unmarshal(out, &tx))
			require.Len(t, tx.Body.Messages, 1)
			msg := tx.Body.Messages[0]
			require.Equal(t, sender, msg["creator"])
			if command == "vault-ibc-transfer" {
				require.Equal(t, "transaction", tx.Body.Memo)
				require.Equal(t, map[string]any{"@type": "/structs.structs.MsgVaultIBCTransfer", "creator": sender, "ownerId": "0-12", "amount": map[string]any{"amount": "7", "denom": "ualpha"}, "sourceChannel": "channel-9", "receiver": "osmo1receiver", "timeoutHeight": "123", "timeoutRevision": "4", "timeoutTimestamp": "1900000000000000000", "packetMemo": "packet"}, msg)
			} else if command == "address-revoke" {
				require.Equal(t, []any{"uguild.0-1", "uatom"}, msg["priorityDenoms"])
				require.Equal(t, vault, msg["address"])
			} else if command == "provider-recover-balance" {
				require.Equal(t, "10-42", msg["providerId"])
			} else {
				require.Equal(t, vault, msg["from_address"])
				require.Equal(t, "0-12", msg["fromOwnerId"])
			}
		})
	}
}
