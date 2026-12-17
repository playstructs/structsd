package structs

import (
	"fmt"
	"math/rand"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/simulation"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"structs/x/structs/keeper"
	structssimulation "structs/x/structs/simulation"
	"structs/x/structs/types"
)

const (
	OpWeightMsgStructBuildInitiate        = "op_weight_msg_struct_build_initiate"
	OpWeightMsgStructMove                 = "op_weight_msg_struct_move"
	OpWeightMsgGuildCreate                = "op_weight_msg_guild_create"
	OpWeightMsgGuildBankMint              = "op_weight_msg_guild_bank_mint"
	OpWeightMsgGuildBankRedeem            = "op_weight_msg_guild_bank_redeem"
	OpWeightMsgGuildBankConfiscateAndBurn = "op_weight_msg_guild_bank_confiscate_and_burn"
	OpWeightMsgGuildBankConvert = "op_weight_msg_guild_bank_convert"
	OpWeightMsgGuildBankConvertToken = "op_weight_msg_guild_bank_convert_token"
	OpWeightMsgGuildUpdateBankConvertInFee = "op_weight_msg_guild_update_bank_convert_in_fee"
	OpWeightMsgGuildUpdateBankConvertOutFee = "op_weight_msg_guild_update_bank_convert_out_fee"
	OpWeightMsgAddressRegister            = "op_weight_msg_address_register"
	OpWeightMsgPlayerSend                 = "op_weight_msg_player_send"
	OpWeightMsgGuildMembershipRequest     = "op_weight_msg_guild_membership_request"
	OpWeightMsgGuildMembershipJoin        = "op_weight_msg_guild_membership_join"
	OpWeightMsgPlanetExplore              = "op_weight_msg_planet_explore"
	OpWeightMsgReactorInfuse              = "op_weight_msg_reactor_infuse"
	OpWeightCommandShipBuildInitiate      = "op_weight_command_ship_build_initiate"
	OpWeightCommandShipBuildComplete      = "op_weight_command_ship_build_complete"
	OpWeightGiftUalpha                    = "op_weight_gift_ualpha"
	OpWeightMsgAllocationCreate           = "op_weight_msg_allocation_create"
	OpWeightMsgSubstationCreate           = "op_weight_msg_substation_create"
	OpWeightMsgProviderCreate             = "op_weight_msg_provider_create"
	OpWeightMsgAgreementOpen              = "op_weight_msg_agreement_open"
	// Agreement operations
	OpWeightMsgAgreementClose            = "op_weight_msg_agreement_close"
	OpWeightMsgAgreementCapacityIncrease = "op_weight_msg_agreement_capacity_increase"
	OpWeightMsgAgreementCapacityDecrease = "op_weight_msg_agreement_capacity_decrease"
	OpWeightMsgAgreementDurationIncrease = "op_weight_msg_agreement_duration_increase"
	// Allocation operations
	OpWeightMsgAllocationDelete   = "op_weight_msg_allocation_delete"
	OpWeightMsgAllocationUpdate   = "op_weight_msg_allocation_update"
	OpWeightMsgAllocationTransfer = "op_weight_msg_allocation_transfer"
	// Fleet operations
	OpWeightMsgFleetMove = "op_weight_msg_fleet_move"
	// Struct operations
	OpWeightMsgStructBuildComplete = "op_weight_msg_struct_build_complete"
	OpWeightMsgStructBuildCancel   = "op_weight_msg_struct_build_cancel"
	OpWeightMsgStructActivate      = "op_weight_msg_struct_activate"
	OpWeightMsgStructDeactivate    = "op_weight_msg_struct_deactivate"
	// Provider operations
	OpWeightMsgProviderWithdrawBalance    = "op_weight_msg_provider_withdraw_balance"
	OpWeightMsgProviderUpdateCapacityMin  = "op_weight_msg_provider_update_capacity_min"
	OpWeightMsgProviderUpdateCapacityMax  = "op_weight_msg_provider_update_capacity_max"
	OpWeightMsgProviderUpdateDurationMin  = "op_weight_msg_provider_update_duration_min"
	OpWeightMsgProviderUpdateDurationMax  = "op_weight_msg_provider_update_duration_max"
	OpWeightMsgProviderUpdateAccessPolicy = "op_weight_msg_provider_update_access_policy"
	OpWeightMsgProviderDelete             = "op_weight_msg_provider_delete"
	// Substation operations
	OpWeightMsgSubstationAllocationConnect    = "op_weight_msg_substation_allocation_connect"
	OpWeightMsgSubstationAllocationDisconnect = "op_weight_msg_substation_allocation_disconnect"
	OpWeightMsgSubstationPlayerConnect        = "op_weight_msg_substation_player_connect"
	OpWeightMsgSubstationPlayerDisconnect     = "op_weight_msg_substation_player_disconnect"
	OpWeightMsgSubstationPlayerMigrate        = "op_weight_msg_substation_player_migrate"
	OpWeightMsgSubstationDelete               = "op_weight_msg_substation_delete"
	// Address operations
	OpWeightMsgAddressRevoke = "op_weight_msg_address_revoke"
	// Player operations
	OpWeightMsgPlayerUpdatePrimaryAddress = "op_weight_msg_player_update_primary_address"
	OpWeightMsgPlayerResume               = "op_weight_msg_player_resume"
	// Planet operations
	OpWeightMsgPlanetRaidComplete = "op_weight_msg_planet_raid_complete"
	// Reactor operations
	OpWeightMsgReactorDefuse         = "op_weight_msg_reactor_defuse"
	OpWeightMsgReactorBeginMigration = "op_weight_msg_reactor_begin_migration"
	OpWeightMsgReactorCancelDefusion = "op_weight_msg_reactor_cancel_defusion"
	// Guild membership operations
	OpWeightMsgGuildMembershipInvite         = "op_weight_msg_guild_membership_invite"
	OpWeightMsgGuildMembershipInviteApprove  = "op_weight_msg_guild_membership_invite_approve"
	OpWeightMsgGuildMembershipInviteDeny     = "op_weight_msg_guild_membership_invite_deny"
	OpWeightMsgGuildMembershipInviteRevoke   = "op_weight_msg_guild_membership_invite_revoke"
	OpWeightMsgGuildMembershipJoinProxy      = "op_weight_msg_guild_membership_join_proxy"
	OpWeightMsgGuildMembershipKick           = "op_weight_msg_guild_membership_kick"
	OpWeightMsgGuildMembershipRequestApprove = "op_weight_msg_guild_membership_request_approve"
	OpWeightMsgGuildMembershipRequestDeny    = "op_weight_msg_guild_membership_request_deny"
	OpWeightMsgGuildMembershipRequestRevoke  = "op_weight_msg_guild_membership_request_revoke"
	// Guild update operations
	OpWeightMsgGuildUpdateOwnerId                   = "op_weight_msg_guild_update_owner_id"
	OpWeightMsgGuildUpdateEntrySubstationId         = "op_weight_msg_guild_update_entry_substation_id"
	OpWeightMsgGuildUpdateEndpoint                  = "op_weight_msg_guild_update_endpoint"
	OpWeightMsgGuildUpdateJoinInfusionMin           = "op_weight_msg_guild_update_join_infusion_min"
	OpWeightMsgGuildUpdateJoinInfusionBypassInvite  = "op_weight_msg_guild_update_join_infusion_bypass_invite"
	OpWeightMsgGuildUpdateJoinInfusionBypassRequest = "op_weight_msg_guild_update_join_infusion_bypass_request"
	OpWeightMsgGuildUpdateEntryRank                 = "op_weight_msg_guild_update_entry_rank"
	// UGC operations
	OpWeightMsgGuildUpdateName  = "op_weight_msg_guild_update_name"
	OpWeightMsgPlayerUpdateName = "op_weight_msg_player_update_name"
)

// Staking simulation runs first. Its creation hooks assign reactor and operator
// player IDs in validator order. Use those same identities and leave the SDK's
// delegation, distribution, pool and signing state to their owning modules.
func (AppModule) GenerateGenesisState(simState *module.SimulationState) {
	state := types.DefaultGenesis()
	// Zero denotes an absent legacy anchor and is reset on import.
	state.GuildCharterAnchor = 1
	var staking stakingtypes.GenesisState
	if raw := simState.GenState[stakingtypes.ModuleName]; len(raw) != 0 {
		simState.Cdc.MustUnmarshalJSON(raw, &staking)
	}
	var bank banktypes.GenesisState
	simState.Cdc.MustUnmarshalJSON(simState.GenState[banktypes.ModuleName], &bank)
	operators := make(map[string]bool)
	for i, validator := range staking.Validators {
		operator, err := sdk.ValAddressFromBech32(validator.OperatorAddress)
		if err != nil {
			panic(err)
		}
		operators[string(operator)] = true
		if i >= 3 {
			continue
		}
		index := uint64(i + types.KeeperStartValue)
		owner := keeper.GetObjectID(types.ObjectType_player, index)
		creator := sdk.AccAddress(operator).String()
		sub := types.Substation{Id: keeper.GetObjectID(types.ObjectType_substation, index), Owner: owner, Creator: creator}
		guild := types.CreateEmptyGuild()
		guild.Id, guild.Index = keeper.GetObjectID(types.ObjectType_guild, index), index
		guild.Endpoint, guild.Creator, guild.Owner = fmt.Sprintf("guild-%d-endpoint", i), creator, owner
		guild.PrimaryReactorId = keeper.GetObjectID(types.ObjectType_reactor, index)
		guild.EntrySubstationId = sub.Id
		state.ReactorList = append(state.ReactorList, types.Reactor{
			Id: guild.PrimaryReactorId, Validator: validator.OperatorAddress, RawAddress: operator,
			DefaultCommission: math.LegacyNewDecWithPrec(4, 2), GuildId: guild.Id,
			GuildCharterEligibleHeight: state.Params.CharterReactorAge(),
		})
		state.AllocationList = append(state.AllocationList, types.Allocation{
			Id: keeper.GetObjectID(types.ObjectType_allocation, index), Index: index, Type: types.AllocationType_static,
			SourceObjectId: guild.PrimaryReactorId, DestinationId: sub.Id, Creator: creator, Controller: owner,
		})
		state.SubstationList = append(state.SubstationList, sub)
		state.GuildList = append(state.GuildList, guild)
	}

	for _, account := range simState.Accounts {
		if len(state.PlayerList) >= 20 || len(state.GuildList) == 0 {
			break
		}
		if operators[string(account.Address)] {
			continue
		}
		index := uint64(len(operators) + len(state.PlayerList) + types.KeeperStartValue)
		address := account.Address.String()
		guild := state.GuildList[len(state.PlayerList)%len(state.GuildList)]
		state.PlayerList = append(state.PlayerList, types.Player{
			Id: keeper.GetObjectID(types.ObjectType_player, index), Index: index, GuildId: guild.Id,
			SubstationId: guild.EntrySubstationId, Creator: address, PrimaryAddress: address,
		})
		state.AddressList = append(state.AddressList, &types.AddressRecord{Address: address, PlayerIndex: index})
		state.PermissionList = append(state.PermissionList, &types.PermissionRecord{
			PermissionId: string(keeper.GetAddressPermissionIDBytes(address)), Value: uint64(types.PermAll),
		})
		balance := sdk.NewInt64Coin("ualpha", 1_000_000)
		found := false
		for j := range bank.Balances {
			if bank.Balances[j].Address == address {
				bank.Balances[j].Coins = bank.Balances[j].Coins.Add(balance)
				found = true
				break
			}
		}
		if !found {
			bank.Balances = append(bank.Balances, banktypes.Balance{Address: address, Coins: sdk.NewCoins(balance)})
		}
		if !bank.Supply.Empty() {
			bank.Supply = bank.Supply.Add(balance)
		}
	}
	if err := state.Validate(); err != nil {
		panic(err)
	}
	simState.GenState[banktypes.ModuleName] = simState.Cdc.MustMarshalJSON(&bank)
	simState.GenState[types.ModuleName] = simState.Cdc.MustMarshalJSON(state)
}

// RegisterStoreDecoder registers a decoder.
func (am AppModule) RegisterStoreDecoder(_ simtypes.StoreDecoderRegistry) {}

// ProposalContents doesn't return any content functions for governance proposals.
func (AppModule) ProposalContents(_ module.SimulationState) []simtypes.WeightedProposalContent {
	return nil
}

// WeightedOperations returns all the structs module operations with their respective weights.
func (am AppModule) WeightedOperations(simState module.SimulationState) []simtypes.WeightedOperation {
	operations := make([]simtypes.WeightedOperation, 0)

	var weightMsgStructBuildInitiate int
	simState.AppParams.GetOrGenerate(OpWeightMsgStructBuildInitiate, &weightMsgStructBuildInitiate, nil,
		func(_ *rand.Rand) {
			weightMsgStructBuildInitiate = 100
		},
	)

	var weightMsgStructMove int
	simState.AppParams.GetOrGenerate(OpWeightMsgStructMove, &weightMsgStructMove, nil,
		func(_ *rand.Rand) {
			weightMsgStructMove = 50
		},
	)

	var weightMsgGuildCreate int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildCreate, &weightMsgGuildCreate, nil,
		func(_ *rand.Rand) {
			weightMsgGuildCreate = 20
		},
	)

	var weightMsgGuildBankMint int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildBankMint, &weightMsgGuildBankMint, nil,
		func(_ *rand.Rand) {
			weightMsgGuildBankMint = 30
		},
	)

	var weightMsgGuildBankRedeem int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildBankRedeem, &weightMsgGuildBankRedeem, nil,
		func(_ *rand.Rand) {
			weightMsgGuildBankRedeem = 25
		},
	)

	var weightMsgGuildBankConfiscateAndBurn int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildBankConfiscateAndBurn, &weightMsgGuildBankConfiscateAndBurn, nil,
		func(_ *rand.Rand) {
			weightMsgGuildBankConfiscateAndBurn = 10
		},
	)

	var weightMsgGuildBankConvert int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildBankConvert, &weightMsgGuildBankConvert, nil,
		func(_ *rand.Rand) {
			weightMsgGuildBankConvert = 25
		},
	)

	var weightMsgGuildBankConvertToken int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildBankConvertToken, &weightMsgGuildBankConvertToken, nil,
		func(_ *rand.Rand) {
			weightMsgGuildBankConvertToken = 15
		},
	)

	var weightMsgGuildUpdateBankConvertInFee int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateBankConvertInFee, &weightMsgGuildUpdateBankConvertInFee, nil,
		func(_ *rand.Rand) {
			weightMsgGuildUpdateBankConvertInFee = 10
		},
	)

	var weightMsgGuildUpdateBankConvertOutFee int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateBankConvertOutFee, &weightMsgGuildUpdateBankConvertOutFee, nil,
		func(_ *rand.Rand) {
			weightMsgGuildUpdateBankConvertOutFee = 10
		},
	)

	var weightMsgAddressRegister int
	simState.AppParams.GetOrGenerate(OpWeightMsgAddressRegister, &weightMsgAddressRegister, nil,
		func(_ *rand.Rand) {
			weightMsgAddressRegister = 15
		},
	)

	var weightMsgPlayerSend int
	simState.AppParams.GetOrGenerate(OpWeightMsgPlayerSend, &weightMsgPlayerSend, nil,
		func(_ *rand.Rand) {
			weightMsgPlayerSend = 40
		},
	)

	var weightMsgGuildMembershipRequest int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipRequest, &weightMsgGuildMembershipRequest, nil,
		func(_ *rand.Rand) {
			weightMsgGuildMembershipRequest = 15
		},
	)

	var weightMsgGuildMembershipJoin int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipJoin, &weightMsgGuildMembershipJoin, nil,
		func(_ *rand.Rand) {
			weightMsgGuildMembershipJoin = 15
		},
	)

	var weightMsgPlanetExplore int
	simState.AppParams.GetOrGenerate(OpWeightMsgPlanetExplore, &weightMsgPlanetExplore, nil,
		func(_ *rand.Rand) {
			weightMsgPlanetExplore = 30
		},
	)

	var weightMsgReactorInfuse int
	simState.AppParams.GetOrGenerate(OpWeightMsgReactorInfuse, &weightMsgReactorInfuse, nil,
		func(_ *rand.Rand) {
			weightMsgReactorInfuse = 35
		},
	)

	var weightCommandShipBuildInitiate int
	simState.AppParams.GetOrGenerate(OpWeightCommandShipBuildInitiate, &weightCommandShipBuildInitiate, nil,
		func(_ *rand.Rand) {
			weightCommandShipBuildInitiate = 25
		},
	)

	var weightCommandShipBuildComplete int
	simState.AppParams.GetOrGenerate(OpWeightCommandShipBuildComplete, &weightCommandShipBuildComplete, nil,
		func(_ *rand.Rand) {
			weightCommandShipBuildComplete = 20
		},
	)

	var weightGiftUalpha int
	simState.AppParams.GetOrGenerate(OpWeightGiftUalpha, &weightGiftUalpha, nil,
		func(_ *rand.Rand) {
			weightGiftUalpha = 50
		},
	)

	var weightMsgAllocationCreate int
	simState.AppParams.GetOrGenerate(OpWeightMsgAllocationCreate, &weightMsgAllocationCreate, nil,
		func(_ *rand.Rand) {
			weightMsgAllocationCreate = 30
		},
	)

	var weightMsgSubstationCreate int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationCreate, &weightMsgSubstationCreate, nil,
		func(_ *rand.Rand) {
			weightMsgSubstationCreate = 25
		},
	)

	var weightMsgProviderCreate int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderCreate, &weightMsgProviderCreate, nil,
		func(_ *rand.Rand) {
			weightMsgProviderCreate = 20
		},
	)

	var weightMsgAgreementOpen int
	simState.AppParams.GetOrGenerate(OpWeightMsgAgreementOpen, &weightMsgAgreementOpen, nil,
		func(_ *rand.Rand) {
			weightMsgAgreementOpen = 40
		},
	)

	// Agreement operations
	var weightMsgAgreementClose int
	simState.AppParams.GetOrGenerate(OpWeightMsgAgreementClose, &weightMsgAgreementClose, nil,
		func(_ *rand.Rand) { weightMsgAgreementClose = 20 },
	)
	var weightMsgAgreementCapacityIncrease int
	simState.AppParams.GetOrGenerate(OpWeightMsgAgreementCapacityIncrease, &weightMsgAgreementCapacityIncrease, nil,
		func(_ *rand.Rand) { weightMsgAgreementCapacityIncrease = 15 },
	)
	var weightMsgAgreementCapacityDecrease int
	simState.AppParams.GetOrGenerate(OpWeightMsgAgreementCapacityDecrease, &weightMsgAgreementCapacityDecrease, nil,
		func(_ *rand.Rand) { weightMsgAgreementCapacityDecrease = 15 },
	)
	var weightMsgAgreementDurationIncrease int
	simState.AppParams.GetOrGenerate(OpWeightMsgAgreementDurationIncrease, &weightMsgAgreementDurationIncrease, nil,
		func(_ *rand.Rand) { weightMsgAgreementDurationIncrease = 15 },
	)
	// Allocation operations
	var weightMsgAllocationDelete int
	simState.AppParams.GetOrGenerate(OpWeightMsgAllocationDelete, &weightMsgAllocationDelete, nil,
		func(_ *rand.Rand) { weightMsgAllocationDelete = 10 },
	)
	var weightMsgAllocationUpdate int
	simState.AppParams.GetOrGenerate(OpWeightMsgAllocationUpdate, &weightMsgAllocationUpdate, nil,
		func(_ *rand.Rand) { weightMsgAllocationUpdate = 20 },
	)
	var weightMsgAllocationTransfer int
	simState.AppParams.GetOrGenerate(OpWeightMsgAllocationTransfer, &weightMsgAllocationTransfer, nil,
		func(_ *rand.Rand) { weightMsgAllocationTransfer = 10 },
	)
	// Fleet operations
	var weightMsgFleetMove int
	simState.AppParams.GetOrGenerate(OpWeightMsgFleetMove, &weightMsgFleetMove, nil,
		func(_ *rand.Rand) { weightMsgFleetMove = 30 },
	)
	// Struct operations
	var weightMsgStructBuildComplete int
	simState.AppParams.GetOrGenerate(OpWeightMsgStructBuildComplete, &weightMsgStructBuildComplete, nil,
		func(_ *rand.Rand) { weightMsgStructBuildComplete = 15 },
	)
	var weightMsgStructBuildCancel int
	simState.AppParams.GetOrGenerate(OpWeightMsgStructBuildCancel, &weightMsgStructBuildCancel, nil,
		func(_ *rand.Rand) { weightMsgStructBuildCancel = 5 },
	)
	var weightMsgStructActivate int
	simState.AppParams.GetOrGenerate(OpWeightMsgStructActivate, &weightMsgStructActivate, nil,
		func(_ *rand.Rand) { weightMsgStructActivate = 25 },
	)
	var weightMsgStructDeactivate int
	simState.AppParams.GetOrGenerate(OpWeightMsgStructDeactivate, &weightMsgStructDeactivate, nil,
		func(_ *rand.Rand) { weightMsgStructDeactivate = 20 },
	)
	// Provider operations
	var weightMsgProviderWithdrawBalance int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderWithdrawBalance, &weightMsgProviderWithdrawBalance, nil,
		func(_ *rand.Rand) { weightMsgProviderWithdrawBalance = 10 },
	)
	var weightMsgProviderUpdateCapacityMin int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderUpdateCapacityMin, &weightMsgProviderUpdateCapacityMin, nil,
		func(_ *rand.Rand) { weightMsgProviderUpdateCapacityMin = 5 },
	)
	var weightMsgProviderUpdateCapacityMax int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderUpdateCapacityMax, &weightMsgProviderUpdateCapacityMax, nil,
		func(_ *rand.Rand) { weightMsgProviderUpdateCapacityMax = 5 },
	)
	var weightMsgProviderUpdateDurationMin int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderUpdateDurationMin, &weightMsgProviderUpdateDurationMin, nil,
		func(_ *rand.Rand) { weightMsgProviderUpdateDurationMin = 5 },
	)
	var weightMsgProviderUpdateDurationMax int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderUpdateDurationMax, &weightMsgProviderUpdateDurationMax, nil,
		func(_ *rand.Rand) { weightMsgProviderUpdateDurationMax = 5 },
	)
	var weightMsgProviderUpdateAccessPolicy int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderUpdateAccessPolicy, &weightMsgProviderUpdateAccessPolicy, nil,
		func(_ *rand.Rand) { weightMsgProviderUpdateAccessPolicy = 5 },
	)
	var weightMsgProviderDelete int
	simState.AppParams.GetOrGenerate(OpWeightMsgProviderDelete, &weightMsgProviderDelete, nil,
		func(_ *rand.Rand) { weightMsgProviderDelete = 5 },
	)
	// Substation operations
	var weightMsgSubstationAllocationConnect int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationAllocationConnect, &weightMsgSubstationAllocationConnect, nil,
		func(_ *rand.Rand) { weightMsgSubstationAllocationConnect = 20 },
	)
	var weightMsgSubstationAllocationDisconnect int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationAllocationDisconnect, &weightMsgSubstationAllocationDisconnect, nil,
		func(_ *rand.Rand) { weightMsgSubstationAllocationDisconnect = 15 },
	)
	var weightMsgSubstationPlayerConnect int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationPlayerConnect, &weightMsgSubstationPlayerConnect, nil,
		func(_ *rand.Rand) { weightMsgSubstationPlayerConnect = 20 },
	)
	var weightMsgSubstationPlayerDisconnect int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationPlayerDisconnect, &weightMsgSubstationPlayerDisconnect, nil,
		func(_ *rand.Rand) { weightMsgSubstationPlayerDisconnect = 15 },
	)
	var weightMsgSubstationPlayerMigrate int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationPlayerMigrate, &weightMsgSubstationPlayerMigrate, nil,
		func(_ *rand.Rand) { weightMsgSubstationPlayerMigrate = 10 },
	)
	var weightMsgSubstationDelete int
	simState.AppParams.GetOrGenerate(OpWeightMsgSubstationDelete, &weightMsgSubstationDelete, nil,
		func(_ *rand.Rand) { weightMsgSubstationDelete = 5 },
	)
	// Address operations
	var weightMsgAddressRevoke int
	simState.AppParams.GetOrGenerate(OpWeightMsgAddressRevoke, &weightMsgAddressRevoke, nil,
		func(_ *rand.Rand) { weightMsgAddressRevoke = 5 },
	)
	// Player operations
	var weightMsgPlayerUpdatePrimaryAddress int
	simState.AppParams.GetOrGenerate(OpWeightMsgPlayerUpdatePrimaryAddress, &weightMsgPlayerUpdatePrimaryAddress, nil,
		func(_ *rand.Rand) { weightMsgPlayerUpdatePrimaryAddress = 5 },
	)
	var weightMsgPlayerResume int
	simState.AppParams.GetOrGenerate(OpWeightMsgPlayerResume, &weightMsgPlayerResume, nil,
		func(_ *rand.Rand) { weightMsgPlayerResume = 10 },
	)
	// Planet operations
	var weightMsgPlanetRaidComplete int
	simState.AppParams.GetOrGenerate(OpWeightMsgPlanetRaidComplete, &weightMsgPlanetRaidComplete, nil,
		func(_ *rand.Rand) { weightMsgPlanetRaidComplete = 10 },
	)
	// Reactor operations
	var weightMsgReactorDefuse int
	simState.AppParams.GetOrGenerate(OpWeightMsgReactorDefuse, &weightMsgReactorDefuse, nil,
		func(_ *rand.Rand) { weightMsgReactorDefuse = 15 },
	)
	var weightMsgReactorBeginMigration int
	simState.AppParams.GetOrGenerate(OpWeightMsgReactorBeginMigration, &weightMsgReactorBeginMigration, nil,
		func(_ *rand.Rand) { weightMsgReactorBeginMigration = 10 },
	)
	var weightMsgReactorCancelDefusion int
	simState.AppParams.GetOrGenerate(OpWeightMsgReactorCancelDefusion, &weightMsgReactorCancelDefusion, nil,
		func(_ *rand.Rand) { weightMsgReactorCancelDefusion = 5 },
	)
	// Guild membership operations
	var weightMsgGuildMembershipInvite int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipInvite, &weightMsgGuildMembershipInvite, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipInvite = 15 },
	)
	var weightMsgGuildMembershipInviteApprove int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipInviteApprove, &weightMsgGuildMembershipInviteApprove, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipInviteApprove = 10 },
	)
	var weightMsgGuildMembershipInviteDeny int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipInviteDeny, &weightMsgGuildMembershipInviteDeny, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipInviteDeny = 5 },
	)
	var weightMsgGuildMembershipInviteRevoke int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipInviteRevoke, &weightMsgGuildMembershipInviteRevoke, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipInviteRevoke = 5 },
	)
	var weightMsgGuildMembershipJoinProxy int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipJoinProxy, &weightMsgGuildMembershipJoinProxy, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipJoinProxy = 5 },
	)
	var weightMsgGuildMembershipKick int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipKick, &weightMsgGuildMembershipKick, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipKick = 5 },
	)
	var weightMsgGuildMembershipRequestApprove int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipRequestApprove, &weightMsgGuildMembershipRequestApprove, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipRequestApprove = 10 },
	)
	var weightMsgGuildMembershipRequestDeny int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipRequestDeny, &weightMsgGuildMembershipRequestDeny, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipRequestDeny = 5 },
	)
	var weightMsgGuildMembershipRequestRevoke int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildMembershipRequestRevoke, &weightMsgGuildMembershipRequestRevoke, nil,
		func(_ *rand.Rand) { weightMsgGuildMembershipRequestRevoke = 5 },
	)
	// Guild update operations
	var weightMsgGuildUpdateOwnerId int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateOwnerId, &weightMsgGuildUpdateOwnerId, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateOwnerId = 5 },
	)
	var weightMsgGuildUpdateEntrySubstationId int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateEntrySubstationId, &weightMsgGuildUpdateEntrySubstationId, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateEntrySubstationId = 5 },
	)
	var weightMsgGuildUpdateEndpoint int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateEndpoint, &weightMsgGuildUpdateEndpoint, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateEndpoint = 5 },
	)
	var weightMsgGuildUpdateJoinInfusionMin int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateJoinInfusionMin, &weightMsgGuildUpdateJoinInfusionMin, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateJoinInfusionMin = 5 },
	)
	var weightMsgGuildUpdateJoinInfusionBypassInvite int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateJoinInfusionBypassInvite, &weightMsgGuildUpdateJoinInfusionBypassInvite, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateJoinInfusionBypassInvite = 5 },
	)
	var weightMsgGuildUpdateJoinInfusionBypassRequest int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateJoinInfusionBypassRequest, &weightMsgGuildUpdateJoinInfusionBypassRequest, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateJoinInfusionBypassRequest = 5 },
	)
	var weightMsgGuildUpdateEntryRank int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateEntryRank, &weightMsgGuildUpdateEntryRank, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateEntryRank = 5 },
	)
	// UGC operations
	var weightMsgGuildUpdateName int
	simState.AppParams.GetOrGenerate(OpWeightMsgGuildUpdateName, &weightMsgGuildUpdateName, nil,
		func(_ *rand.Rand) { weightMsgGuildUpdateName = 10 },
	)
	var weightMsgPlayerUpdateName int
	simState.AppParams.GetOrGenerate(OpWeightMsgPlayerUpdateName, &weightMsgPlayerUpdateName, nil,
		func(_ *rand.Rand) { weightMsgPlayerUpdateName = 10 },
	)

	operations = append(operations,
		simulation.NewWeightedOperation(
			weightMsgStructBuildInitiate,
			structssimulation.SimulateMsgStructBuildInitiate(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgStructMove,
			structssimulation.SimulateMsgStructMove(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildCreate,
			structssimulation.SimulateMsgGuildCreate(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildBankMint,
			structssimulation.SimulateMsgGuildBankMint(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildBankRedeem,
			structssimulation.SimulateMsgGuildBankRedeem(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildBankConfiscateAndBurn,
			structssimulation.SimulateMsgGuildBankConfiscateAndBurn(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildBankConvert,
			structssimulation.SimulateMsgGuildBankConvert(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildBankConvertToken,
			structssimulation.SimulateMsgGuildBankConvertToken(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildUpdateBankConvertInFee,
			structssimulation.SimulateMsgGuildUpdateBankConvertInFee(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildUpdateBankConvertOutFee,
			structssimulation.SimulateMsgGuildUpdateBankConvertOutFee(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgAddressRegister,
			structssimulation.SimulateMsgAddressRegister(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgPlayerSend,
			structssimulation.SimulateMsgPlayerSend(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildMembershipRequest,
			structssimulation.SimulateMsgGuildMembershipRequest(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgGuildMembershipJoin,
			structssimulation.SimulateMsgGuildMembershipJoin(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgPlanetExplore,
			structssimulation.SimulateMsgPlanetExplore(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgReactorInfuse,
			structssimulation.SimulateMsgReactorInfuse(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightCommandShipBuildInitiate,
			structssimulation.SimulateCommandShipBuildInitiate(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightCommandShipBuildComplete,
			structssimulation.SimulateCommandShipBuildComplete(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightGiftUalpha,
			structssimulation.SimulateGiftUalpha(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgAllocationCreate,
			structssimulation.SimulateMsgAllocationCreate(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgSubstationCreate,
			structssimulation.SimulateMsgSubstationCreate(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgProviderCreate,
			structssimulation.SimulateMsgProviderCreate(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		simulation.NewWeightedOperation(
			weightMsgAgreementOpen,
			structssimulation.SimulateMsgAgreementOpen(am.keeper, am.accountKeeper, am.bankKeeper),
		),
		// Agreement operations
		simulation.NewWeightedOperation(weightMsgAgreementClose, structssimulation.SimulateMsgAgreementClose(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgAgreementCapacityIncrease, structssimulation.SimulateMsgAgreementCapacityIncrease(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgAgreementCapacityDecrease, structssimulation.SimulateMsgAgreementCapacityDecrease(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgAgreementDurationIncrease, structssimulation.SimulateMsgAgreementDurationIncrease(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Allocation operations
		simulation.NewWeightedOperation(weightMsgAllocationDelete, structssimulation.SimulateMsgAllocationDelete(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgAllocationUpdate, structssimulation.SimulateMsgAllocationUpdate(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgAllocationTransfer, structssimulation.SimulateMsgAllocationTransfer(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Fleet operations
		simulation.NewWeightedOperation(weightMsgFleetMove, structssimulation.SimulateMsgFleetMove(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Struct operations
		simulation.NewWeightedOperation(weightMsgStructBuildComplete, structssimulation.SimulateMsgStructBuildComplete(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgStructBuildCancel, structssimulation.SimulateMsgStructBuildCancel(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgStructActivate, structssimulation.SimulateMsgStructActivate(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgStructDeactivate, structssimulation.SimulateMsgStructDeactivate(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Provider operations
		simulation.NewWeightedOperation(weightMsgProviderWithdrawBalance, structssimulation.SimulateMsgProviderWithdrawBalance(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgProviderUpdateCapacityMin, structssimulation.SimulateMsgProviderUpdateCapacityMinimum(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgProviderUpdateCapacityMax, structssimulation.SimulateMsgProviderUpdateCapacityMaximum(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgProviderUpdateDurationMin, structssimulation.SimulateMsgProviderUpdateDurationMinimum(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgProviderUpdateDurationMax, structssimulation.SimulateMsgProviderUpdateDurationMaximum(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgProviderUpdateAccessPolicy, structssimulation.SimulateMsgProviderUpdateAccessPolicy(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgProviderDelete, structssimulation.SimulateMsgProviderDelete(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Substation operations
		simulation.NewWeightedOperation(weightMsgSubstationAllocationConnect, structssimulation.SimulateMsgSubstationAllocationConnect(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgSubstationAllocationDisconnect, structssimulation.SimulateMsgSubstationAllocationDisconnect(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgSubstationPlayerConnect, structssimulation.SimulateMsgSubstationPlayerConnect(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgSubstationPlayerDisconnect, structssimulation.SimulateMsgSubstationPlayerDisconnect(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgSubstationPlayerMigrate, structssimulation.SimulateMsgSubstationPlayerMigrate(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgSubstationDelete, structssimulation.SimulateMsgSubstationDelete(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Address operations
		simulation.NewWeightedOperation(weightMsgAddressRevoke, structssimulation.SimulateMsgAddressRevoke(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Player operations
		simulation.NewWeightedOperation(weightMsgPlayerUpdatePrimaryAddress, structssimulation.SimulateMsgPlayerUpdatePrimaryAddress(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgPlayerResume, structssimulation.SimulateMsgPlayerResume(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Planet operations
		simulation.NewWeightedOperation(weightMsgPlanetRaidComplete, structssimulation.SimulateMsgPlanetRaidComplete(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Reactor operations
		simulation.NewWeightedOperation(weightMsgReactorDefuse, structssimulation.SimulateMsgReactorDefuse(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgReactorBeginMigration, structssimulation.SimulateMsgReactorBeginMigration(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgReactorCancelDefusion, structssimulation.SimulateMsgReactorCancelDefusion(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Guild membership operations
		simulation.NewWeightedOperation(weightMsgGuildMembershipInvite, structssimulation.SimulateMsgGuildMembershipInvite(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipInviteApprove, structssimulation.SimulateMsgGuildMembershipInviteApprove(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipInviteDeny, structssimulation.SimulateMsgGuildMembershipInviteDeny(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipInviteRevoke, structssimulation.SimulateMsgGuildMembershipInviteRevoke(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipJoinProxy, structssimulation.SimulateMsgGuildMembershipJoinProxy(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipKick, structssimulation.SimulateMsgGuildMembershipKick(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipRequestApprove, structssimulation.SimulateMsgGuildMembershipRequestApprove(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipRequestDeny, structssimulation.SimulateMsgGuildMembershipRequestDeny(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildMembershipRequestRevoke, structssimulation.SimulateMsgGuildMembershipRequestRevoke(am.keeper, am.accountKeeper, am.bankKeeper)),
		// Guild update operations
		simulation.NewWeightedOperation(weightMsgGuildUpdateOwnerId, structssimulation.SimulateMsgGuildUpdateOwnerId(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildUpdateEntrySubstationId, structssimulation.SimulateMsgGuildUpdateEntrySubstationId(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildUpdateEndpoint, structssimulation.SimulateMsgGuildUpdateEndpoint(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildUpdateJoinInfusionMin, structssimulation.SimulateMsgGuildUpdateJoinInfusionMinimum(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildUpdateJoinInfusionBypassInvite, structssimulation.SimulateMsgGuildUpdateJoinInfusionMinimumBypassByInvite(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildUpdateJoinInfusionBypassRequest, structssimulation.SimulateMsgGuildUpdateJoinInfusionMinimumBypassByRequest(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgGuildUpdateEntryRank, structssimulation.SimulateMsgGuildUpdateEntryRank(am.keeper, am.accountKeeper, am.bankKeeper)),
		// UGC operations
		simulation.NewWeightedOperation(weightMsgGuildUpdateName, structssimulation.SimulateMsgGuildUpdateName(am.keeper, am.accountKeeper, am.bankKeeper)),
		simulation.NewWeightedOperation(weightMsgPlayerUpdateName, structssimulation.SimulateMsgPlayerUpdateName(am.keeper, am.accountKeeper, am.bankKeeper)),
	)

	return operations
}

// ProposalMsgs returns msgs used for governance proposals for simulations.
func (am AppModule) ProposalMsgs(simState module.SimulationState) []simtypes.WeightedProposalMsg {
	return []simtypes.WeightedProposalMsg{
		// this line is used by starport scaffolding # simapp/module/OpMsg
	}
}
