package cli

import (
	"bytes"
	"context"
	"errors"
	"testing"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"structs/x/structs/types"
)

type playerMeKeys struct {
	keyring.Keyring
	records []*keyring.Record
	err     error
}

func (k playerMeKeys) List() ([]*keyring.Record, error) { return k.records, k.err }

type playerMeQueries struct {
	types.QueryClient
	t          *testing.T
	byAddress  map[string]*types.QueryAddressResponse
	addressErr error
	player     *types.QueryGetPlayerResponse
	playerErr  error
	addresses  []string
	ids        []string
}

func (q *playerMeQueries) Address(ctx context.Context, req *types.QueryGetAddressRequest, _ ...grpc.CallOption) (*types.QueryAddressResponse, error) {
	require.Same(q.t, q.t.Context(), ctx)
	q.addresses = append(q.addresses, req.Address)
	return q.byAddress[req.Address], q.addressErr
}

func (q *playerMeQueries) Player(ctx context.Context, req *types.QueryGetPlayerRequest, _ ...grpc.CallOption) (*types.QueryGetPlayerResponse, error) {
	require.Same(q.t, q.t.Context(), ctx)
	q.ids = append(q.ids, req.Id)
	return q.player, q.playerErr
}

func (q *playerMeQueries) run(keys keyring.Keyring, args ...string) (*types.QueryGetPlayerResponse, error) {
	cmd := CmdPlayerMe()
	cmd.SetContext(q.t.Context())
	require.NoError(q.t, cmd.ParseFlags(args))
	return queryPlayerMe(cmd, cmd.Flags().Args(), q, keys)
}

func TestPlayerMeSelectors(t *testing.T) {
	for _, test := range []struct {
		args      []string
		addresses []string
	}{
		{[]string{"1-2"}, nil},
		{[]string{"--player-id", "1-2", "1-3"}, nil},
		{[]string{"--address", "alice", "-I", "1-3", "1-4"}, []string{"alice"}},
	} {
		q := playerMeQueries{t: t, byAddress: map[string]*types.QueryAddressResponse{"alice": {PlayerId: "1-2"}}, player: &types.QueryGetPlayerResponse{}}
		got, err := q.run(nil, test.args...)
		require.NoError(t, err)
		require.Same(t, q.player, got)
		require.Equal(t, test.addresses, q.addresses)
		require.Equal(t, []string{"1-2"}, q.ids)
	}
}

func TestPlayerMeKeyring(t *testing.T) {
	var keys playerMeKeys
	var addresses []string
	for i, name := range []string{"unassociated", "first", "second"} {
		record, err := keyring.NewOfflineRecord(name, &ed25519.PubKey{Key: bytes.Repeat([]byte{byte(i + 1)}, ed25519.PubKeySize)})
		require.NoError(t, err)
		addr, err := record.GetAddress()
		require.NoError(t, err)
		keys.records = append(keys.records, record)
		addresses = append(addresses, addr.String())
	}
	q := playerMeQueries{t: t, player: &types.QueryGetPlayerResponse{}, byAddress: map[string]*types.QueryAddressResponse{
		addresses[0]: {},
		addresses[1]: {PlayerId: "1-2"},
		addresses[2]: {PlayerId: "1-3"},
	}}
	got, err := q.run(keys)
	require.NoError(t, err)
	require.Same(t, q.player, got)
	require.Equal(t, addresses[:2], q.addresses)
	require.Equal(t, []string{"1-2"}, q.ids)

	// An RPC failure must stop the search, even if the next key would match.
	q.ids, q.addresses = nil, nil
	q.addressErr = errors.New("node unavailable")
	_, err = q.run(keys)
	require.ErrorIs(t, err, q.addressErr)
	require.Equal(t, addresses[:1], q.addresses)
	require.Empty(t, q.ids)

	q.addressErr = nil
	q.byAddress[addresses[0]] = nil
	_, err = q.run(keys)
	require.ErrorContains(t, err, "empty address response")
	require.Empty(t, q.ids)

	_, err = q.run(playerMeKeys{})
	require.ErrorContains(t, err, "no player associated")
	q.byAddress[addresses[0]] = &types.QueryAddressResponse{}
	_, err = q.run(playerMeKeys{records: keys.records[:1]})
	require.ErrorContains(t, err, "no player associated")
	require.Empty(t, q.ids)
}

func TestPlayerMeErrors(t *testing.T) {
	q := playerMeQueries{t: t, byAddress: map[string]*types.QueryAddressResponse{"unassociated": {}}}
	_, err := q.run(nil, "-A", "unassociated")
	require.ErrorContains(t, err, "no player associated")
	_, err = q.run(nil)
	require.ErrorContains(t, err, "no keyring")
	_, err = q.run(nil, "")
	require.ErrorContains(t, err, "cannot be empty")
	listErr := errors.New("cannot list keys")
	_, err = q.run(playerMeKeys{err: listErr})
	require.ErrorIs(t, err, listErr)
	_, err = q.run(playerMeKeys{records: []*keyring.Record{nil}})
	require.ErrorContains(t, err, "missing keyring public key")
	_, err = q.run(playerMeKeys{records: []*keyring.Record{{PubKey: &codectypes.Any{}}}})
	require.ErrorIs(t, err, keyring.ErrCastAny)
	require.Equal(t, []string{"unassociated"}, q.addresses)
	require.Empty(t, q.ids)

	_, err = q.run(nil, "1-2")
	require.ErrorContains(t, err, "empty player response")
	q.playerErr = errors.New("player not found")
	_, err = q.run(nil, "1-2")
	require.ErrorIs(t, err, q.playerErr)
}
