package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/stretchr/testify/require"
	"structs/x/structs/keeper"
)

func TestExportReserve(t *testing.T) {
	pool, err := bech32.ConvertAndEncode("structs", keeper.GetProviderCollateralPoolLocation("10-1"))
	require.NoError(t, err)
	// At block 12 the payable refunds are only 98. The checkpoint at
	// block 11 still needs 99, including one aggregate holdback coin.
	raw := fmt.Sprintf(`{"initial_height":"12","app_state":{
	"bank":{"balances":[{"address":"%s","coins":[{"denom":"ualpha","amount":"98"}]}]},
	"structs":{"playerList":[{"id":"1-1"}],"guildList":[{"id":"0-1"}],
	"gridList":[{"attributeId":"14-10-1","value":"11"},{"attributeId":"3-10-1","value":"200"}],
	"providerList":[{"id":"10-1","owner":"0-1","rateCapacity":"100","capacityMinimum":"10","capacityMaximum":"100","rate":{"denom":"ualpha","amount":"1"},"providerCancellationPenalty":"0.5","consumerCancellationPenalty":"0.25"}],
	"agreementList":[{"id":"11-1","owner":"1-1","providerId":"10-1","capacity":"100","startBlock":"10","endBlock":"60"},
	{"id":"11-2","owner":"1-1","providerId":"10-1","capacity":"100","startBlock":"10","endBlock":"60"}]}}}`, pool)
	r, err := inspect([]byte(raw))
	require.NoError(t, err)
	require.Equal(t, 1, r.Deficits)
	require.Equal(t, []poolResult{{ID: "10-1", Denom: "ualpha", Held: "98", Required: "99", Deficit: "1", Agreements: 2}}, r.Pools)
	r, err = inspect([]byte(strings.Replace(raw, `"98"`, `"106"`, 1)))
	require.NoError(t, err)
	require.Zero(t, r.Deficits)
	// A malformed export is refused outright.
	for _, tc := range [][2]string{
		{`"11-2"`, `"11-1"`},
		{`"bank":`, `"noBank":`},
	} {
		_, err = inspect([]byte(strings.Replace(raw, tc[0], tc[1], 1)))
		require.Error(t, err, tc[1])
	}
	// A provider the upgrade cannot price is reported as set aside.
	for _, tc := range [][2]string{
		{`"value":"11"`, `"value":"13"`},
		{`"value":"200"`, `"value":"201"`},
		{`"owner":"0-1"`, `"owner":"0-2"`},
		{`"owner":"1-1"`, `"owner":"1-2"`},
		{`"capacity":"100"`, `"capacity":"101"`},
		{`"rateCapacity":`, `"collateralReserve":"1.000000000000000000","rateCapacity":`},
	} {
		r, err = inspect([]byte(strings.Replace(raw, tc[0], tc[1], 1)))
		require.NoError(t, err, tc[1])
		require.Equal(t, 1, r.SetAside, tc[1])
		require.NotEmpty(t, r.Pools[0].SetAside, tc[1])
	}
	// Check idle providers too, before any new consumer can deposit.
	idle := strings.Replace(raw, `"agreementList":[`, `"agreementList":[],"unused":[`, 1)
	idle = strings.Replace(idle, `"value":"200"`, `"value":"0"`, 1)
	r, err = inspect([]byte(idle))
	require.NoError(t, err)
	require.Zero(t, r.SetAside)
	require.Zero(t, r.Deficits)
	r, err = inspect([]byte(strings.Replace(idle, `"owner":"0-1"`, `"owner":"0-2"`, 1)))
	require.NoError(t, err)
	require.Equal(t, 1, r.SetAside)
	r, err = inspect([]byte(strings.Replace(idle, `"consumerCancellationPenalty":"0.25"`, `"consumerCancellationPenalty":"2"`, 1)))
	require.NoError(t, err)
	require.Equal(t, 1, r.SetAside)
}
