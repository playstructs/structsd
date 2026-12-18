package keeper

import (
	"fmt"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

// RegisterInvariants installs the checks in an explicit registry. SDK v0.53
// leaves the production crisis registry empty. See the native replay tests.
func RegisterInvariants(ir sdk.InvariantRegistry, k Keeper) {
	ir.RegisterRoute(types.ModuleName, "fleet-defense-consistency", FleetAndDefenseConsistencyInvariant(k))
	ir.RegisterRoute(types.ModuleName, "fleet-depot-consistency", func(ctx sdk.Context) (string, bool) {
		if err := k.AuditFleetDepots(ctx); err != nil {
			return sdk.FormatInvariant(types.ModuleName, "fleet-depot-consistency", err.Error()), true
		}
		return "", false
	})
	ir.RegisterRoute(types.ModuleName, "production-accounting", func(ctx sdk.Context) (string, bool) {
		cc := k.NewCurrentContext(ctx)
		if cc.clock() == nil {
			return "", false
		}
		err := k.auditProductionLoad(ctx, false)
		if err == nil && (!cc.clock().Valid() || !cc.clock().Rules.Equal(k.GetParams(ctx).Production.WithDefaults())) {
			err = fmt.Errorf("invalid production configuration")
		}
		if err != nil {
			return sdk.FormatInvariant(types.ModuleName, "production-accounting", err.Error()), true
		}
		return "", false
	})
	ir.RegisterRoute(types.ModuleName, "reactor-diversity-consistency", ReactorDiversityConsistencyInvariant(k))
	ir.RegisterRoute(types.ModuleName, "provider-collateral-solvency", ProviderCollateralSolvencyInvariant(k))
	ir.RegisterRoute(types.ModuleName, "agreement-expiry-liveness", AgreementExpiryLivenessInvariant(k))
	ir.RegisterRoute(types.ModuleName, "vault-ownership-consistency", VaultOwnershipConsistencyInvariant(k))
}

// FleetAndDefenseConsistencyInvariant checks the records used to find the
// ships at a battle and to admit a ship to the Fleet Depot. Both checks
// share the same snapshot of the primary structs.
func FleetAndDefenseConsistencyInvariant(k Keeper) sdk.Invariant {
	return func(ctx sdk.Context) (string, bool) {
		rows := k.GetAllStruct(ctx)
		structures := make(map[string]types.Struct, len(rows))
		for _, s := range rows {
			structures[s.Id] = s
		}
		err := k.checkFleetState(ctx, structures)
		if err == nil {
			err = k.checkDefenseState(ctx, structures)
		}
		if err != nil {
			return sdk.FormatInvariant(types.ModuleName, "fleet-defense-consistency", err.Error()), true
		}
		return "", false
	}
}

func ReactorDiversityConsistencyInvariant(k Keeper) sdk.Invariant {
	return func(ctx sdk.Context) (string, bool) {
		if !k.ReactorDiversityReady(ctx) { return sdk.FormatInvariant(types.ModuleName, "reactor-diversity-consistency", "not initialized"), false }
		err := k.CheckReactorDiversityAccounting(ctx)
		message := ""
		if err != nil { message = err.Error() }
		return sdk.FormatInvariant(types.ModuleName, "reactor-diversity-consistency", message), err != nil
	}
}

// VaultOwnershipConsistencyInvariant checks the complete persisted association
// projection using the same validation as export. Unprovisioned owners are valid;
// this does not claim that every owner has been migrated or its assets swept.
func VaultOwnershipConsistencyInvariant(k Keeper) sdk.Invariant {
	return func(ctx sdk.Context) (string, bool) {
		_, err := k.GetVaultOwnersForExport(ctx)
		message := ""
		if err != nil {
			message = err.Error()
		}
		return sdk.FormatInvariant(types.ModuleName, "vault-ownership-consistency", message), err != nil
	}
}



// ProviderCollateralSolvencyInvariant checks the complete checkpoint reserve,
// including unbilled service, fractional holdbacks and unpaid earnings.
func ProviderCollateralSolvencyInvariant(k Keeper) sdk.Invariant {
	return func(ctx sdk.Context) (string, bool) {
		err := k.AuditProviderReserves(ctx, false)
		if err == nil { return "", false }
		return sdk.FormatInvariant(types.ModuleName, "provider-collateral-solvency", err.Error()), true
	}
}

// AgreementExpiryLivenessInvariant checks for missing appointments as well as
// agreements that already outlived their end block.
//
// EndBlock checks only the current height's expiration bucket. Verify the
// appointment while there is still time to repair it, even on a fully backed
// provider. An overdue row keeps capacity in the checkpoint load.
//
// An agreement ending at the current height has the whole block to expire.
func AgreementExpiryLivenessInvariant(k Keeper) sdk.Invariant {
	return func(ctx sdk.Context) (string, bool) {
		var broken bool
		var msg strings.Builder

		currentBlock := uint64(ctx.BlockHeight())

		for _, agreement := range k.GetAllAgreement(ctx) {
			if agreement.EndBlock >= currentBlock {
				if !k.hasAgreementExpiration(ctx, agreement) {
					broken = true
					fmt.Fprintf(&msg, "\tagreement %s missing expiration at block %d\n", agreement.Id, agreement.EndBlock)
				}
				continue
			}

			broken = true
			msg.WriteString(fmt.Sprintf(
				"\tagreement %s (provider %s) ended at block %d but still exists at block %d, holding %d capacity in the provider's load\n",
				agreement.Id, agreement.ProviderId, agreement.EndBlock, currentBlock, agreement.Capacity,
			))
		}

		return sdk.FormatInvariant(types.ModuleName, "agreement-expiry-liveness",
			msg.String()), broken
	}
}
