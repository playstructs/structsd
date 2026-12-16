package types

import (
	"fmt"
	"math"

	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
)

// Keep every UTC hour intersecting the last 24 hours, including the
// partially elapsed oldest hour. An export never ages out early.
const AlphaWindowHours = 25

func (w IbcAlphaWindow) Validate() error {
	seq, err := channel.ParseChannelSequence(w.ChannelId)
	if err != nil || channel.FormatChannelIdentifier(seq) != w.ChannelId ||
		w.LatestHour < 0 || len(w.Amounts) != AlphaWindowHours || w.Amounts[0] == 0 {
		return fmt.Errorf("invalid IBC Alpha window for %q", w.ChannelId)
	}
	var sum uint64
	for i, amount := range w.Amounts {
		if amount > math.MaxUint64-sum || (int64(i) > w.LatestHour && amount != 0) {
			return fmt.Errorf("invalid IBC Alpha amount history for %q", w.ChannelId)
		}
		sum += amount
	}
	return nil
}

func (gs GenesisState) ValidateIbcAlphaWindows() error {
	seen := make(map[string]bool)
	for _, w := range gs.IbcAlphaWindows {
		if err := w.Validate(); err != nil {
			return err
		}
		if seen[w.ChannelId] {
			return fmt.Errorf("duplicate IBC Alpha window for %q", w.ChannelId)
		}
		seen[w.ChannelId] = true
	}
	return nil
}
