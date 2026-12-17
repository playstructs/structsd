package types

import (
	//sdk "github.com/cosmos/cosmos-sdk/types"
)

func (fleet *Fleet) SetSlot(structure Struct) (err error) {

    switch structure.OperatingAmbit {
        case Ambit_water:
            fleet.Water[structure.Slot] = structure.Id
        case Ambit_land:
            fleet.Land[structure.Slot]  = structure.Id
        case Ambit_air:
            fleet.Air[structure.Slot]   = structure.Id
        case Ambit_space:
            fleet.Space[structure.Slot] = structure.Id
        default:
            err = NewStructLocationError(structure.Type, structure.OperatingAmbit.String(), "invalid_ambit").WithStruct(structure.Id)
    }

	return
}



func CreateEmptyFleet() Fleet {

    emptySlots := func() []string { return make([]string, PlanetStartingSlots) }

	return Fleet{
		Owner: "",

        Space: emptySlots(),
        Air:   emptySlots(),
        Land:  emptySlots(),
        Water: emptySlots(),

		SpaceSlots: PlanetStartingSlots,
        AirSlots:   PlanetStartingSlots,
        LandSlots:  PlanetStartingSlots,
        WaterSlots: PlanetStartingSlots,

	}
}
