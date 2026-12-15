package keeper

import (
	"structs/x/structs/types"
)


// GetPlanet returns a PlanetCache by ID, loading from store if not already cached.
func (cc *CurrentContext) GetPlanet(planetId string) *PlanetCache {
	if cache, exists := cc.planets[planetId]; exists {
		return cache
	}

	cc.planets[planetId] = &PlanetCache{
                PlanetId: planetId,
                CC: cc,

                Changed: false,

                BlockStartRaidAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_blockStartRaid, planetId),
                BuriedOreAttributeId: GetGridAttributeIDByObjectId(types.GridAttributeType_ore, planetId),

                PlanetaryShieldAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetaryShield, planetId),
                RepairNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_repairNetworkQuantity, planetId),
                DefensiveCannonQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_defensiveCannonQuantity, planetId),

                CoordinatedGlobalShieldNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_coordinatedGlobalShieldNetworkQuantity, planetId),

                LowOrbitBallisticsInterceptorNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_lowOrbitBallisticsInterceptorNetworkQuantity, planetId),
                AdvancedLowOrbitBallisticsInterceptorNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_advancedLowOrbitBallisticsInterceptorNetworkQuantity, planetId),

                LowOrbitBallisticsInterceptorNetworkSuccessRateNumeratorAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_lowOrbitBallisticsInterceptorNetworkSuccessRateNumerator, planetId),
                LowOrbitBallisticsInterceptorNetworkSuccessRateDenominatorAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_lowOrbitBallisticsInterceptorNetworkSuccessRateDenominator, planetId),


                OrbitalJammingStationQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_orbitalJammingStationQuantity, planetId),
                AdvancedOrbitalJammingStationQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_advancedOrbitalJammingStationQuantity, planetId),

                BlockRaiderArrivedAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_blockRaiderArrived, planetId),
                BlockStartOreMineAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreMine, planetId),
                BlockStartOreRefineAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreRefine, planetId),
                OreMiningActiveQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreMiningActiveQuantity, planetId),
                OreRefiningActiveQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreRefiningActiveQuantity, planetId),
            }


	return cc.planets[planetId]
}

func (cc *CurrentContext) GenesisImportPlanet(planet types.Planet) {
	if planet.Sector == 0 {
		planet.Sector = planetSector(cc.ctx, planet.Id)
	}
	planet.LocationListStart = ""
	planet.RaidOpening = nil
	planet.LocationListLast = ""
	// Fleets are all sent home on import (GenesisImportFleet), so the visitor
	// queue is empty; the count must match or the planet is permanently
	// un-raidable. LocationListExtra is real config and is preserved.
	planet.LocationListCount = 0

	cache := cc.GetPlanet(planet.Id)
	if !cache.PlanetLoaded { cache.LoadPlanet() }
	cache.Planet = planet
	cache.PlanetLoaded = true
	cache.Changed = true

	if planet.Status == types.PlanetStatus_active {
		cc.SetPlanetAttribute(cache.PlanetaryShieldAttributeId, types.PlanetaryShieldBase)
		cc.SetGridAttribute(cache.BuriedOreAttributeId, types.PlanetStartingOre)
	}
}

func (cc *CurrentContext) NewPlanet(creator string, playerId string) (*PlanetCache) {
    planet := types.CreateEmptyPlanet()

	// Create the planet
	count := cc.k.GetPlanetCount(cc.ctx)

	// Set the ID of the appended value
	planetId := GetObjectID(types.ObjectType_planet, count)

	planet.Id = planetId
	planet.Sector = planetSector(cc.ctx, planetId)
	planet.SetCreator(creator)
	planet.SetOwner(playerId)

	// Update planet count
	cc.k.SetPlanetCount(cc.ctx, count+1)


    cc.planets[planetId] = &PlanetCache{
                PlanetId: planetId,
                CC: cc,

                Planet: planet,
                PlanetLoaded: true,
                Changed: true,

                BlockStartRaidAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_blockStartRaid, planetId),
                BuriedOreAttributeId: GetGridAttributeIDByObjectId(types.GridAttributeType_ore, planetId),

                PlanetaryShieldAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetaryShield, planetId),
                RepairNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_repairNetworkQuantity, planetId),
                DefensiveCannonQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_defensiveCannonQuantity, planetId),

                CoordinatedGlobalShieldNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_coordinatedGlobalShieldNetworkQuantity, planetId),

                LowOrbitBallisticsInterceptorNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_lowOrbitBallisticsInterceptorNetworkQuantity, planetId),
                AdvancedLowOrbitBallisticsInterceptorNetworkQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_advancedLowOrbitBallisticsInterceptorNetworkQuantity, planetId),

                LowOrbitBallisticsInterceptorNetworkSuccessRateNumeratorAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_lowOrbitBallisticsInterceptorNetworkSuccessRateNumerator, planetId),
                LowOrbitBallisticsInterceptorNetworkSuccessRateDenominatorAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_lowOrbitBallisticsInterceptorNetworkSuccessRateDenominator, planetId),


                OrbitalJammingStationQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_orbitalJammingStationQuantity, planetId),
                AdvancedOrbitalJammingStationQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_advancedOrbitalJammingStationQuantity, planetId),

                BlockRaiderArrivedAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_blockRaiderArrived, planetId),
                BlockStartOreMineAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreMine, planetId),
                BlockStartOreRefineAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_planetBlockStartOreRefine, planetId),
                OreMiningActiveQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreMiningActiveQuantity, planetId),
                OreRefiningActiveQuantityAttributeId: GetPlanetAttributeIDByObjectId(types.PlanetAttributeType_oreRefiningActiveQuantity, planetId),
            }


    cc.SetGridAttribute(cc.planets[planetId].BuriedOreAttributeId, types.PlanetStartingOre)
    cc.SetPlanetAttribute(cc.planets[planetId].PlanetaryShieldAttributeId, types.PlanetaryShieldBase)

	return cc.planets[planetId]
}