package keeper

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/nethruster/go-fraction"

	"structs/x/structs/types"
)

type ShotOutcome struct {
	Hit    bool
	Damage uint64
}

type EvasionResult struct {
	Evaded          bool
	Cause           types.TechUnitDefenses
	PlanetaryEvaded bool
	PlanetaryCause  types.TechPlanetaryDefenses
}

type BlockResult struct {
	Blocked      bool
	Blocker      *StructCache
	HealthBefore uint64
	HealthMax    uint64
}

type PostDestructionResult struct {
	Damage            uint64
	AttackerDestroyed bool
	PassiveWeaponry   types.TechPassiveWeaponry
}

type CounterResult struct {
	Damage            uint64
	AttackerDestroyed bool
	IsTargetCounter   bool
	CounterStruct     *StructCache
	WeaponSystem      types.TechWeaponSystem
	WeaponControl     types.TechWeaponControl
	ActiveWeaponry    types.TechActiveWeaponry
	PassiveWeaponry   types.TechPassiveWeaponry
	PostDestruction   *PostDestructionResult
}

type VolleyResult struct {
	Shots                    []ShotOutcome
	RolledDamage             uint64
	DamageReduction          uint64
	UnitDefenses             types.TechUnitDefenses
	ArmourPiercing           bool
	NetDamage                uint64
	IsBlocker                bool
	TargetOrBlockerDestroyed bool
	HealthAfter              uint64
	PostDestruction          *PostDestructionResult
}

type RecoilResult struct {
	Damage    uint64
	Destroyed bool
}

type PlanetaryDefenseResult struct {
	Damage    uint64
	Destroyed bool
}

type AttackContext struct {
	Attacker     *StructCache
	WeaponSystem types.TechWeaponSystem

	AttackDetail *types.EventAttackDetail

	Target           *StructCache
	Evasion          *EvasionResult
	Block            *BlockResult
	DefenderCounters []CounterResult
	Volley           *VolleyResult
	TargetCounter    *CounterResult
	Recoil           *RecoilResult
	PlanetaryDefense *PlanetaryDefenseResult

	TargetedPlanets     []*PlanetCache
	targetedPlanetsSeen map[string]bool

	targetHealthBefore uint64
}

func NewAttackContext(cc *CurrentContext, attacker *StructCache, weaponSystem types.TechWeaponSystem) *AttackContext {
	ac := &AttackContext{
		Attacker:            attacker,
		WeaponSystem:        weaponSystem,
		AttackDetail:        types.CreateEventAttackDetail(),
		TargetedPlanets:     make([]*PlanetCache, 0),
		targetedPlanetsSeen: make(map[string]bool),
	}

	ac.AttackDetail.SetBaseDetails(
		attacker.GetOwnerId(),
		attacker.GetStructId(),
		attacker.GetTypeId(),
		attacker.GetStructType().Type,
		attacker.GetLocationType(),
		attacker.GetLocationId(),
		attacker.GetOperatingAmbit(),
		attacker.GetSlot(),
		weaponSystem,
		attacker.GetStructType().GetWeaponControl(weaponSystem),
		attacker.GetStructType().GetWeapon(weaponSystem),
	)
	ac.AttackDetail.AttackerHealthBefore = attacker.GetHealth()
	ac.AttackDetail.AttackerHealthMax = attacker.GetStructType().MaxHealth

	cc.Attack = ac
	return ac
}

func (ac *AttackContext) BeginShot(target *StructCache) {
	ac.Target = target
	// Saturating damage cannot be inverted from the remaining health. Keep the
	// observation for this target, including repeated targets within one attack.
	ac.targetHealthBefore = target.GetHealth()
	ac.Evasion = nil
	ac.Block = nil
	ac.DefenderCounters = nil
	ac.Volley = nil
	ac.TargetCounter = nil
}

func (ac *AttackContext) ValidateTarget() error {
	return ac.Attacker.CanAttack(ac.Target, ac.WeaponSystem)
}

// resolveEvasion checks unit evasion and planetary defense evasion.
// Returns true if the attack was evaded.
func (ac *AttackContext) resolveEvasion() bool {
	target := ac.Target
	attacker := ac.Attacker

	result := &EvasionResult{}

	weaponControl := attacker.GetStructType().GetWeaponControl(ac.WeaponSystem)

	var successRate fraction.Fraction
	switch weaponControl {
	case types.TechWeaponControl_guided:
		successRate = target.GetStructType().GetGuidedDefensiveSuccessRate()
	case types.TechWeaponControl_unguided:
		successRate = target.GetStructType().GetUnguidedDefensiveSuccessRate()
	}

	if successRate.Numerator() != int64(0) {
		result.Evaded = target.IsSuccessful(successRate)
	}

	if result.Evaded {
		result.Cause = target.GetStructType().UnitDefenses
	}

	if !result.Evaded {
		// The Jamming Satellite (lowOrbitBallisticInterceptorNetwork) defends
		// planetary structs from guided ordnance by disrupting its guidance.
		// Source and target ambit are irrelevant: the only requirements are
		// that the target is a planetary (non-fleet) struct sitting on its own
		// planet and the incoming weapon is guided. Unguided ordnance carries
		// no guidance to jam and passes through untouched.
		if target.GetLocationType() == types.ObjectType_planet &&
			weaponControl == types.TechWeaponControl_guided &&
			target.GetPlanet().GetOwnerId() == target.GetOwnerId() {
			planetaryRate, planetaryErr := target.GetPlanet().GetLowOrbitBallisticsInterceptorNetworkSuccessRate()
			// The stored network remains until deferred grid repair takes its
			// structs offline. It cannot intercept without live owner backing.
			if planetaryErr == nil && target.GetOwner().IsOnline() {
				result.PlanetaryEvaded = target.IsSuccessful(planetaryRate)
				if result.PlanetaryEvaded {
					result.Evaded = true
					result.PlanetaryCause = types.TechPlanetaryDefenses_lowOrbitBallisticInterceptorNetwork
				}
			}
		}
	}

	ac.Evasion = result
	return result.Evaded
}

// resolveCounterDamage applies counter-attack damage from counterStruct to the attacker.
func (ac *AttackContext) resolveCounterDamage(counterStruct *StructCache, isTargetCounter bool) CounterResult {
	attacker := ac.Attacker

	result := CounterResult{
		IsTargetCounter: isTargetCounter,
		CounterStruct:   counterStruct,
	}

	if attacker.IsDestroyed() {
		return result
	}

	damage := counterStruct.GetStructType().GetCounterAttackDamage(attacker.GetOperatingAmbit() == counterStruct.GetOperatingAmbit())
	attacker.CC.k.logger.Debug("Struct Counter-Attack", "damage", damage, "counterAttacker", counterStruct.GetStructId(), "target", attacker.GetStructId())

	result.Damage = damage

	if damage != 0 {
		counterStruct.SetCounterSpent()
		attacker.CC.SetStructAttributeDecrement(attacker.HealthAttributeId, damage)

		if attacker.GetHealth() == 0 {
			attacker.CC.k.logger.Debug("Struct Destroyed During Counter-Attack", "counterAttacker", counterStruct.GetStructId(), "target", attacker.GetStructId())
			if attacker.GetStructType().PostDestructionDamage > 0 {
				pdDamage, pdDestroyed, pdPassive := counterStruct.applyPostDestructionDamageCore(attacker)
				result.PostDestruction = &PostDestructionResult{
					Damage:            pdDamage,
					AttackerDestroyed: pdDestroyed,
					PassiveWeaponry:   pdPassive,
				}
			}
			attacker.DestroyAndCommit()
		}
	}

	result.AttackerDestroyed = attacker.IsDestroyed()

	counterWS := counterStruct.GetStructType().GetCounterWeaponSystem(
		counterStruct.GetOperatingAmbit(), ac.Attacker.GetOperatingAmbit())
	result.WeaponSystem = counterWS
	result.WeaponControl = counterStruct.GetStructType().GetWeaponControl(counterWS)
	result.ActiveWeaponry = counterStruct.GetStructType().GetWeapon(counterWS)
	result.PassiveWeaponry = counterStruct.GetStructType().PassiveWeaponry

	return result
}

// resolveBlock attempts a block by the defender. Returns true if the block succeeded.
func (ac *AttackContext) resolveBlock(defender *StructCache) bool {
	// A block requires both structs to still be alive and online. Use a live
	// status check here, not the cached Ready flag: the defender's own
	// counter-attack may have just destroyed the attacker in this same loop
	// iteration. Without this guard the destroyed attacker would still inflict
	// blocker damage. See dd52108 for the original counter-then-block reorder.
	if defender.IsDestroyed() || !defender.IsOnline() {
		return false
	}
	if ac.Attacker.IsDestroyed() || !ac.Attacker.IsOnline() {
		return false
	}
	if defender.GetOperatingAmbit() != ac.Target.GetOperatingAmbit() {
		return false
	}

	ac.Block = &BlockResult{
		Blocked:      true,
		Blocker:      defender,
		HealthBefore: defender.GetHealth(),
		HealthMax:    defender.GetStructType().MaxHealth,
	}

	ac.resolveVolleyDamageOn(defender, true)
	return true
}

// resolveVolleyDamage applies volley damage to the target (or blocker if blocked).
func (ac *AttackContext) resolveVolleyDamage() {
	if ac.Block != nil && ac.Block.Blocked {
		return
	}
	ac.resolveVolleyDamageOn(ac.Target, false)
}

// resolveVolleyDamageOn rolls shots and applies damage to the given struct.
func (ac *AttackContext) resolveVolleyDamageOn(target *StructCache, isBlocker bool) {
	attacker := ac.Attacker

	// A destroyed attacker cannot fire. Mirrors the IsDestroyed guards in
	// resolveCounterDamage, resolveRecoil, and resolvePlanetaryDefense, and
	// hardens the volley path against any caller that didn't already check.
	if attacker.IsDestroyed() {
		ac.Volley = &VolleyResult{IsBlocker: isBlocker, HealthAfter: target.GetHealth()}
		return
	}

	if target.IsDestroyed() {
		ac.Volley = &VolleyResult{IsBlocker: isBlocker, HealthAfter: 0}
		return
	}

	n := int(attacker.GetStructType().GetWeaponShots(ac.WeaponSystem))
	if n == 0 {
		ac.Volley = &VolleyResult{IsBlocker: isBlocker, HealthAfter: target.GetHealth()}
		return
	}

	shots := make([]ShotOutcome, n)
	var rolled uint64
	guaranteedShots := int(attacker.GetStructType().GetWeaponGuaranteedShots(ac.WeaponSystem))
	for i := 0; i < n; i++ {
		hit := i < guaranteedShots || attacker.IsSuccessful(attacker.GetStructType().GetWeaponShotSuccessRate(ac.WeaponSystem))
		if hit {
			d := attacker.GetStructType().GetWeaponDamage(ac.WeaponSystem)
			shots[i] = ShotOutcome{Hit: true, Damage: d}
			rolled += d
		}
	}

	net := rolled
	damageReduction := target.GetStructType().AttackReduction
	unitDefenses := target.GetStructType().UnitDefenses

	// Armour piercing negates the target's damage reduction entirely.
	armourPiercing := damageReduction > 0 && attacker.GetStructType().GetWeaponArmourPiercing(ac.WeaponSystem)
	if armourPiercing {
		damageReduction = 0
	}

	if rolled != 0 && damageReduction > 0 {
		if damageReduction >= rolled {
			net = 1
		} else {
			net = rolled - damageReduction
		}
	}

	vr := &VolleyResult{
		Shots:           shots,
		RolledDamage:    rolled,
		DamageReduction: damageReduction,
		UnitDefenses:    unitDefenses,
		ArmourPiercing:  armourPiercing,
		NetDamage:       net,
		IsBlocker:       isBlocker,
	}

	if net != 0 {
		target.CC.SetStructAttributeDecrement(target.HealthAttributeId, net)

		if target.GetHealth() == 0 {
			vr.TargetOrBlockerDestroyed = true
			if target.GetStructType().PostDestructionDamage > 0 {
				pdDamage, pdDestroyed, pdPassive := attacker.applyPostDestructionDamageCore(target)
				vr.PostDestruction = &PostDestructionResult{
					Damage:            pdDamage,
					AttackerDestroyed: pdDestroyed,
					PassiveWeaponry:   pdPassive,
				}
			}
			target.DestroyAndCommit()
		}
	}

	vr.HealthAfter = target.GetHealth()
	ac.Volley = vr
}

// resolveRecoil applies recoil damage to the attacker.
func (ac *AttackContext) resolveRecoil() {
	attacker := ac.Attacker
	if attacker.IsDestroyed() {
		ac.Recoil = &RecoilResult{}
		return
	}

	damage := attacker.GetStructType().GetWeaponRecoilDamage(ac.WeaponSystem)

	if damage != 0 {
		attacker.CC.SetStructAttributeDecrement(attacker.HealthAttributeId, damage)
		if attacker.GetHealth() == 0 {
			attacker.DestroyAndCommit()
		}
	}

	ac.Recoil = &RecoilResult{
		Damage:    damage,
		Destroyed: attacker.IsDestroyed(),
	}
}

// resolvePlanetaryDefense applies planetary defense cannon damage to the attacker.
func (ac *AttackContext) resolvePlanetaryDefense() {
	weaponCounterable := ac.Attacker.GetStructType().AttackCounterable && ac.Attacker.GetStructType().GetWeaponCounterable(ac.WeaponSystem)
	if ac.Attacker.IsDestroyed() || !weaponCounterable {
		return
	}

	var totalDamage uint64
	for _, planet := range ac.TargetedPlanets {
		if ac.Attacker.IsDestroyed() {
			break
		}
		cannonDamage := planet.GetDefensiveCannonQuantity()
		// Keep the counter for deferred teardown, but do not fire on power
		// that only survives in the stored grid totals after a source outage.
		if cannonDamage > 0 && planet.GetOwner().IsOnline() {
			if !ac.Attacker.IsDestroyed() {
				ac.Attacker.CC.SetStructAttributeDecrement(ac.Attacker.HealthAttributeId, cannonDamage)
				if ac.Attacker.GetHealth() == 0 {
					ac.Attacker.DestroyAndCommit()
				}
			}
			totalDamage += cannonDamage
		}
	}

	if totalDamage > 0 {
		ac.PlanetaryDefense = &PlanetaryDefenseResult{
			Damage:    totalDamage,
			Destroyed: ac.Attacker.IsDestroyed(),
		}
	}
}

func (ac *AttackContext) ResolveEvasion() bool {
	evaded := ac.resolveEvasion()
	if evaded {
		ac.Attacker.CC.k.logger.Debug("Struct Evaded", "target", ac.Target.GetStructId())
	}
	return evaded
}

func (ac *AttackContext) ResolveDefenders(skipBlock bool) error {
	weaponBlockable := ac.Attacker.GetStructType().GetWeaponBlockable(ac.WeaponSystem)
	weaponCounterable := ac.Attacker.GetStructType().AttackCounterable && ac.Attacker.GetStructType().GetWeaponCounterable(ac.WeaponSystem)

	if !weaponBlockable && !weaponCounterable {
		return nil
	}

	ac.Attacker.CC.k.logger.Debug("Struct Attacker Status",
		"structId", ac.Attacker.GetStructId(),
		"blockable", weaponBlockable,
		"counterable", weaponCounterable,
	)

	// Counters from multiple defenders are simultaneous from the attacker's
	// perspective: if their combined damage destroys the attacker, the attack
	// is fully neutralized and no block volley may land. So all counters must
	// resolve before any block.
	//
	// This is done in a single pass: resolve each eligible defender's counter
	// and, in the same pass, remember the first defender that is eligible to
	// block (the volley always goes to the first eligible blocker in iteration
	// order). After the pass, gate on the attacker's survival before blocking.
	//
	// Capturing the blocker during the counter pass is safe, but not because
	// defenders are untouched: a counter sets the defender's CounterSpent flag,
	// and a counter that destroys the attacker rebounds the attacker's
	// post-destruction damage onto that defender, which can destroy it. The
	// capture stays valid because defender harm only happens in the iteration
	// that kills the attacker, after which the loop breaks and the death gate
	// below returns before any block lands; CounterSpent has no bearing on block
	// eligibility. When the attacker survives the whole pass, no defender's
	// health, location, or ambit changed, so the first ready, in-range,
	// ambit-matching defender is still valid — and resolveBlock re-validates
	// destroyed/online/ambit before applying damage regardless.
	//
	// Interleaving counter-then-block per defender (the previous behavior) made
	// this iteration-order dependent: a defender that sorts earlier in the list
	// would block and absorb the attacker's volley even though a later
	// defender's counter destroys the attacker in the same action, i.e. an
	// "attack from the dead".
	wantBlock := weaponBlockable && !skipBlock
	var blocker *StructCache

	ids, complete := ac.Target.CombatDefenderIDs()
	if !complete {
		return types.NewCombatTargetingError(ac.Attacker.ID(), ac.Target.ID(), ac.WeaponSystem.String(), "invalid_defense_location")
	}
	for _, id := range ids {
		defender := ac.Target.CC.GetStruct(id)
		if defender.CheckStruct() != nil {
			continue
		}
		ac.Attacker.CC.k.logger.Debug("Defender at Location", "defender", defender.GetStructId(), "locationId", defender.GetLocationId())

		/* Neither combatant defends in this pass.
		 *
		 * The target's counter belongs to ResolveTargetCounter, which the caller
		 * runs after ResolveAttackDamage: a target counters only once it has
		 * survived the volley. A self-registered target would be picked up here
		 * instead - GetStruct returns the same cache instance, so it is
		 * literally ac.Target - and its counter would land before the shots,
		 * voiding the whole volley if it killed the attacker. The registration
		 * is refused now, but this is the guard that covers rows already on disk
		 * and anything that writes one later.
		 *
		 * The attacker is skipped for the same structural reason rather than a
		 * game one: it would be countering itself.
		 */
		if defender.GetStructId() == ac.Target.GetStructId() || defender.GetStructId() == ac.Attacker.GetStructId() {
			ac.Attacker.CC.k.logger.Debug("Skipping combatant registered as a defender", "defender", defender.GetStructId(), "target", ac.Target.GetStructId())
			continue
		}

		// Registrations survive fleet moves. Check range before readiness
		// so a departed fleet never charges the attack for its owner's
		// live staking portfolio. A returning fleet keeps its place.
		if !defender.IsProtecting(ac.Target) {
			ac.Attacker.CC.k.logger.Debug("Defender no longer in range of protected target", "defender", defender.GetStructId(), "target", ac.Target.GetStructId())
			continue
		}
		if defender.IsDestroyed() || defender.IsOffline() {
			continue
		}

		// A struct type that cannot defend must never act as a defender, even
		// if a stale registration survived (e.g. a planetary defender created
		// before the canDefend rule and not yet pruned).
		if defender.CanDefend() != nil {
			ac.Attacker.CC.k.logger.Debug("Defender struct type cannot defend", "defender", defender.GetStructId())
			continue
		}

		// Once we have a blocker, a fleet further back in the queue can
		// only participate if its counter can reach the attacker. Price the
		// owner's power once if either action is possible.
		canBlock := wantBlock && blocker == nil && defender.GetOperatingAmbit() == ac.Target.GetOperatingAmbit()
		canCounter := weaponCounterable && defender.checkCounterTarget(ac.Attacker) == nil
		if (!canBlock && !canCounter) || defender.ReadinessCheck() != nil {
			continue
		}

		if canCounter {
			ac.Attacker.CC.k.logger.Debug("Defender counter-attacking")
			cr := ac.resolveCounterDamage(defender, false)
			ac.DefenderCounters = append(ac.DefenderCounters, cr)
		}

		// Remember the first eligible blocker (ambit must match the target).
		// The block itself is deferred until after every counter has resolved.
		if canBlock {
			blocker = defender
		}

		// Once the attacker is destroyed, no further counters can land (they
		// would be rejected by CanCounterAttack's IsDestroyed check) and no
		// block may occur, so stop iterating. This is the ONLY early exit: when
		// the attacker survives we make a full pass and always find the first
		// eligible blocker.
		if ac.Attacker.IsDestroyed() {
			break
		}
	}

	// A destroyed attacker has no volley left to block. Stop here so no blocker
	// takes damage from an attacker the counter pass already destroyed.
	if ac.Attacker.IsDestroyed() {
		return nil
	}

	if blocker != nil {
		ac.Attacker.CC.k.logger.Debug("Defender to attempt a block")
		ac.resolveBlock(blocker)
	}
	return nil
}

func (ac *AttackContext) ResolveAttackDamage() {
	blocked := ac.Block != nil && ac.Block.Blocked
	if !blocked && ac.Attacker.IsOnline() {
		ac.Attacker.CC.k.logger.Debug("Moving forward with the attack", "target", ac.Target.GetStructId())
		ac.resolveVolleyDamage()
	} else {
		ac.Attacker.CC.k.logger.Debug("Attack against target was blocked", "target", ac.Target.GetStructId())
	}
}

func (ac *AttackContext) ResolveTargetCounter() {
	if ac.Attacker.GetStructType().AttackCounterable && ac.Attacker.GetStructType().GetWeaponCounterable(ac.WeaponSystem) {
		ac.Attacker.CC.k.logger.Debug("Target trying to Counter now")
		counterErrors := ac.Target.CanCounterAttack(ac.Attacker)
		if counterErrors == nil {
			ac.Attacker.CC.k.logger.Debug("Target Countering")
			cr := ac.resolveCounterDamage(ac.Target, true)
			ac.TargetCounter = &cr
		}
	}
}

func (ac *AttackContext) ResolveRecoil() {
	if !ac.Attacker.IsDestroyed() {
		ac.resolveRecoil()
	}
}

func (ac *AttackContext) ResolvePlanetaryDefense() {
	ac.resolvePlanetaryDefense()
}

// newProjectileRow creates a copy of the base shot detail for intermediate projectile rows.
// Outcome fields are zeroed; the defender counter slice is nil-ed to prevent shared-array aliasing.
func newProjectileRow(base *types.EventAttackShotDetail) *types.EventAttackShotDetail {
	row := *base
	row.EventAttackDefenderCounterDetail = nil
	row.DamageDealt = 0
	row.DamageReduction = 0
	row.DamageReductionCause = 0
	row.ArmourPiercing = false
	row.Damage = 0
	row.BlockerDestroyed = false
	row.TargetDestroyed = false
	row.TargetCountered = false
	row.TargetCounteredDamage = 0
	row.TargetCounterDestroyedAttacker = false
	row.TargetCounterPassiveWeaponry = 0
	row.TargetCounterWeaponSystem = 0
	row.TargetCounterWeaponControl = 0
	row.TargetCounterActiveWeaponry = 0
	row.PostDestructionDamageToAttacker = false
	row.PostDestructionDamage = 0
	row.PostDestructionDamageDestroyedAttacker = false
	row.PostDestructionDamagePassiveWeaponry = 0
	row.TargetHealthAfter = 0
	row.BlockerHealthAfter = 0
	return &row
}

// EndShot is the sole per-target event constructor. It reads accumulated results
// and builds all EventAttackShotDetail rows for this target volley.
func (ac *AttackContext) EndShot() {
	base := types.CreateEventAttackShotDetail(ac.Target.GetStructId())
	base.SetTargetDetails(
		ac.Target.GetStructId(),
		ac.Target.GetTypeId(),
		ac.Target.GetStructType().Type,
		ac.Target.GetLocationType(),
		ac.Target.GetLocationId(),
		ac.Target.GetOperatingAmbit(),
		ac.Target.GetSlot(),
	)
	base.TargetPlayerId = ac.Target.GetOwnerId()

	base.TargetHealthBefore = ac.targetHealthBefore
	// Target counters can kill an explosive attacker after the volley, damaging
	// this target again. Report the resolved state, not the earlier volley state.
	base.TargetHealthAfter = ac.Target.GetHealth()
	base.TargetDestroyed = ac.Target.IsDestroyed()
	base.TargetHealthMax = ac.Target.GetStructType().MaxHealth

	// Evasion
	if ac.Evasion != nil {
		if ac.Evasion.Evaded {
			if ac.Evasion.PlanetaryEvaded {
				base.SetEvadeByPlanetaryDefenses(true, ac.Evasion.PlanetaryCause)
			} else {
				base.SetEvade(true, ac.Evasion.Cause)
			}
			// Evasion skips the volley, not defender counters. Keep assembling
			// their outcomes so an evaded attack can still explain its losses.
		}
	}

	// Block
	if ac.Block != nil && ac.Block.Blocked {
		blocker := ac.Block.Blocker
		base.SetBlocker(
			blocker.GetStructId(),
			blocker.GetTypeId(),
			blocker.GetStructType().Type,
			blocker.GetLocationType(),
			blocker.GetLocationId(),
			blocker.GetOperatingAmbit(),
			blocker.GetSlot(),
		)
		base.BlockerHealthBefore = ac.Block.HealthBefore
		base.BlockerHealthMax = ac.Block.HealthMax
	}

	// Defender counters
	for _, dc := range ac.DefenderCounters {
		cs := dc.CounterStruct
		base.AppendDefenderCounter(
			cs.GetStructId(), dc.Damage, dc.AttackerDestroyed,
			cs.GetTypeId(), cs.GetStructType().Type,
			cs.GetLocationType(), cs.GetLocationId(),
			cs.GetOperatingAmbit(), cs.GetSlot(),
			dc.WeaponSystem, dc.WeaponControl, dc.ActiveWeaponry,
		)
	}

	// Target counter
	if ac.TargetCounter != nil && ac.TargetCounter.Damage > 0 {
		base.AppendTargetCounter(
			ac.TargetCounter.Damage, ac.TargetCounter.AttackerDestroyed,
			ac.TargetCounter.PassiveWeaponry,
			ac.TargetCounter.WeaponSystem, ac.TargetCounter.WeaponControl, ac.TargetCounter.ActiveWeaponry,
		)
	}

	// No volley (attacker destroyed before damage, or blocked damage handled below)
	if ac.Volley == nil {
		ac.AttackDetail.AppendShot(base)
		ac.trackTargetedPlanet()
		return
	}

	vr := ac.Volley
	n := len(vr.Shots)

	if n <= 1 {
		// Single shot (or zero-shot weapon): apply everything to the base row
		if n == 1 {
			base.DamageDealt = vr.Shots[0].Damage
		}
		if vr.RolledDamage != 0 && vr.DamageReduction > 0 {
			base.DamageReduction = vr.DamageReduction
			base.DamageReductionCause = vr.UnitDefenses
		}
		if vr.ArmourPiercing {
			base.ArmourPiercing = true
			base.DamageReductionCause = vr.UnitDefenses
		}
		base.Damage = vr.NetDamage

		if vr.IsBlocker {
			base.BlockerHealthAfter = vr.HealthAfter
		}

		if vr.IsBlocker && vr.TargetOrBlockerDestroyed {
			base.BlockerDestroyed = true
		}

		if vr.PostDestruction != nil {
			base.SetPostDestructionDamage(vr.PostDestruction.Damage, vr.PostDestruction.AttackerDestroyed, vr.PostDestruction.PassiveWeaponry)
		}

		ac.AttackDetail.AppendShot(base)
	} else {
		// Multi-shot: N-1 intermediate rows + 1 last row
		for i := 0; i < n-1; i++ {
			row := newProjectileRow(base)
			row.DamageDealt = vr.Shots[i].Damage
			row.TargetHealthAfter = base.TargetHealthBefore
			if vr.IsBlocker {
				row.BlockerHealthAfter = base.BlockerHealthBefore
			}
			ac.AttackDetail.AppendShot(row)
		}

		// Last row carries volley aggregate
		lastRow := newProjectileRow(base)
		lastRow.DamageDealt = vr.Shots[n-1].Damage
		if vr.RolledDamage != 0 && vr.DamageReduction > 0 {
			lastRow.DamageReduction = vr.DamageReduction
			lastRow.DamageReductionCause = vr.UnitDefenses
		}
		if vr.ArmourPiercing {
			lastRow.ArmourPiercing = true
			lastRow.DamageReductionCause = vr.UnitDefenses
		}
		lastRow.Damage = vr.NetDamage

		if vr.IsBlocker {
			lastRow.BlockerHealthAfter = vr.HealthAfter
		}
		lastRow.TargetHealthAfter = base.TargetHealthAfter
		lastRow.TargetDestroyed = base.TargetDestroyed

		if vr.IsBlocker && vr.TargetOrBlockerDestroyed {
			lastRow.BlockerDestroyed = true
		}

		if vr.PostDestruction != nil {
			lastRow.SetPostDestructionDamage(vr.PostDestruction.Damage, vr.PostDestruction.AttackerDestroyed, vr.PostDestruction.PassiveWeaponry)
		}

		// Restore defender counters and target counter on last row
		lastRow.EventAttackDefenderCounterDetail = base.EventAttackDefenderCounterDetail
		lastRow.TargetCountered = base.TargetCountered
		lastRow.TargetCounteredDamage = base.TargetCounteredDamage
		lastRow.TargetCounterDestroyedAttacker = base.TargetCounterDestroyedAttacker
		lastRow.TargetCounterPassiveWeaponry = base.TargetCounterPassiveWeaponry
		lastRow.TargetCounterWeaponSystem = base.TargetCounterWeaponSystem
		lastRow.TargetCounterWeaponControl = base.TargetCounterWeaponControl
		lastRow.TargetCounterActiveWeaponry = base.TargetCounterActiveWeaponry

		ac.AttackDetail.AppendShot(lastRow)
	}

	ac.trackTargetedPlanet()
}

func (ac *AttackContext) trackTargetedPlanet() {
	if ac.Target.GetStructType().Category == types.ObjectType_planet {
		planet := ac.Target.GetPlanet()
		planetId := planet.GetPlanetId()
		if !ac.targetedPlanetsSeen[planetId] {
			ac.targetedPlanetsSeen[planetId] = true
			ac.TargetedPlanets = append(ac.TargetedPlanets, planet)
		}
	}
}

func (ac *AttackContext) Finalize(ctx sdk.Context) {
	ac.AttackDetail.AttackerHealthAfter = ac.Attacker.GetHealth()

	if ac.Recoil != nil && ac.Recoil.Damage > 0 {
		ac.AttackDetail.SetRecoilDamage(ac.Recoil.Damage, ac.Recoil.Destroyed)
	}

	if ac.PlanetaryDefense != nil && ac.PlanetaryDefense.Damage > 0 {
		ac.AttackDetail.SetPlanetaryDefenseCannonDamage(ac.PlanetaryDefense.Damage, ac.PlanetaryDefense.Destroyed)
	}

	_ = ctx.EventManager().EmitTypedEvent(&types.EventAttack{EventAttackDetail: ac.AttackDetail})
	ac.Attacker.CC.Attack = nil
}
