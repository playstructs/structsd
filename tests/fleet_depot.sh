# Sourced by test_chain.sh. Each fixture uses the actual funded guild vaults
# and the current fleet. A sale always solves the production commercial target.
fd_receipt() {
    local hash delivered
    hash=$(_tx_json "$LAST_TX_OUTPUT" | jq -er '.txhash | select(length==64)') || return 1
    delivered=$(query query tx "$hash" | jq -ec --arg hash "$hash" 'select(.txhash==$hash)') || return 1
    fd_transactions+=("$delivered")
    receipt=$(printf '%s\n' "$delivered" | jq -ec --arg event "structs.structs.EventFleetDepot$1" '
        select((.code // 0 | tonumber)==0)
        | [.events[] | select(.type==$event) | .attributes[] | select(.key|endswith("Detail")) | .value|fromjson]
        | select(length==1) | .[0]')
}

fd_sell() {
    local id="$1" terminal="$2" receipt hash result
    run_compute "Commercial sale of $id" tx structs fleet-depot-sell-compute "$id" "$fd_a" "$fd_coin" 90 --from player_2
    fd_receipt ShipOut || return 1
    assert_eq "Retired the sold ID" "$id" "$(jqr "$receipt" '.structId')"
    assert_eq "Terminal mask" "$terminal" "$(jqr "$receipt" '.terminalStatus')"
    hash=$(_tx_json "$LAST_TX_OUTPUT" | jq -er '.txhash') || return 1
    result=$(query query tx "$hash" | jq -er --arg id "$id" --arg terminal "$terminal" '
      ([.events[] | select(.type=="structs.structs.EventStructAttribute") | .attributes[] |
         select(.key=="structAttributeRecord") | .value | fromjson | select(.attributeId==("1-"+$id)) |
         (.value // "0" | tostring)] == [$terminal,"0"]) and
      ([.events[] | select(.type=="structs.structs.EventHashSuccess")]|length==1) and
      ([.events[] | select(.type=="structs.structs.EventDelete") |
         [.attributes[] | select(.key=="objectId") | .value | fromjson]] == [[$id]]) and
      ([.events[] | select(.type=="structs.structs.EventStructDestroyed")]|length==0)') || return 1
    assert_eq "Status history preserved without a casualty" true "$result"
    assert_object_missing "No live sold hull" struct "$id"
    fd_sales=$((fd_sales+1))
}

fleet_depot_lifecycle() {
    local fd_a="12-${GUILD_ID#0-}" fd_b="12-${GUILD_B_ID#0-}" fd_coin="uguild.$GUILD_ID"
    local -a fd_transactions=()
    local va vb allocation station slot original replacement receipt state fd_sales=0 view
    section "FD1: Depot identity, custody and authorization"
    va=$(get_vault_address "$fd_a") || return 1
    vb=$(get_vault_address "$fd_b") || return 1
    assert_eq "Separate depot and treasury accounts" true "$([ "$va" != "$(get_vault_address "$GUILD_ID")" ] && [ "$va" != "$vb" ] && echo true)"
    run_tx_expect_fail "Reject Alpha funding" tx structs vault-send "$GUILD_ID" "$fd_a" 1ualpha --from alice
    run_tx_expect_fail "Reject unrelated depositor" tx structs vault-send "$PLAYER_2_ID" "$fd_a" "1$fd_coin" --from player_2
    run_tx "Fund two bids" tx structs vault-send "$GUILD_ID" "$fd_a" "180$fd_coin" --from alice
    run_tx "Supply import currency" tx structs vault-send "$GUILD_ID" "$GUILD_B_ID" "110$fd_coin" --from alice
    run_tx "Authorize foreign token funding" tx structs vault-send "$GUILD_B_ID" "$fd_b" "110$fd_coin" --from guild_leader_b
    run_tx "Fund retail spread" tx structs vault-send "$GUILD_ID" "$PLAYER_2_ID" "20$fd_coin" --from alice
    section "FD2: Shared station, separate listings"
    run_tx "Power a dedicated depot station" tx structs allocation-create "$SUBSTATION_ID" 1000000 --controller "$GUILD_ID" --allocation-type dynamic --from alice
    allocation=$(get_created_grid_id allocation "$SUBSTATION_ID" "$GUILD_ID") || return 1
    run_tx "Create the station" tx structs substation-create "$GUILD_ID" "$allocation" --from alice
    station=$(get_created_grid_id substation "$GUILD_ID" "$allocation") || return 1
    run_tx "Connect A" tx structs substation-fleet-depot-connect "$fd_a" "$station" --from alice
    run_tx "Allow Alice to connect B" tx structs permission-grant-on-object "$fd_b" "$PLAYER_1_ID" "$PERM_SUBSTATION_CONNECTION" --from guild_leader_b
    run_tx "Connect B" tx structs substation-fleet-depot-connect "$fd_b" "$station" --from alice
    assert_eq "Both depots in station index" 2 "$(query query structs fleet-depots-by-substation "$station" | jq -r '.depots|length')"
    run_tx_expect_fail "No trading permission from station control" tx structs fleet-depot-update-listing "$fd_b" 9 90 110 2 --from alice
    run_tx "Post Tank prices" tx structs fleet-depot-update-listing "$fd_a" 9 90 110 2 --from alice
    run_tx "Allow intake with both prices closed" tx structs fleet-depot-update-listing "$fd_b" 9 0 0 1 --from guild_leader_b
    view=$(query query structs fleet-depot "$fd_a") || return 1
    assert_eq "One share per connected depot" 450000 "$(jqr "$view" '.view.supply')"
    assert_eq "Twelve fixed listings" 12 "$(echo "$view" | jq '.view.depot.listings|length')"
    section "FD3: Build and supply a Tank"
    combat_move_fleet 2 "$PLAYER_2_PLANET_ID" || return 1
    combat_require_command FD_COMMAND 2 "Depot Command Ship" || return 1
    slot=$(wait_for_free_slot fleet "$PLAYER_2_FLEET_ID" land) || return 1
    wait_for_charge "$PLAYER_2_ID" "$CHARGE_BUILD" || return 1
    run_tx "Build supplier Tank" tx structs struct-build-initiate "$PLAYER_2_ID" 9 land "$slot" --from player_2
    original=$(get_created_struct_id "$PLAYER_2_ID" 9) || return 1
    assert_eq "Work available during construction" 600000000 "$(query query structs fleet-depot-sell-work "$original" | jq -r '.work')"
    run_compute "Finish supplier Tank" tx structs struct-build-compute "$original" --from player_2
    if [ "$(query query structs struct "$original" | jq -r '.structAttributes.isOnline // false')" != true ]; then
        wait_for_charge "$PLAYER_2_ID" "$CHARGE_ACTIVATE" || return 1
        run_tx "Activate supplier Tank" tx structs struct-activate "$original" --from player_2
    fi
    fd_sell "$original" 256 || return 1
    section "FD4: Refill the same slot, resell and import"
    run_tx_expect_fail "A stale price ceiling fails" tx structs fleet-depot-buy "$fd_a" 9 "$fd_coin" 109 land "$slot" --from player_2
    run_tx "Buy a fresh Tank" tx structs fleet-depot-buy "$fd_a" 9 "$fd_coin" 110 land "$slot" --from player_2
    fd_receipt ShipIn || return 1
    replacement=$(echo "$receipt" | jq -er --arg old "$original" '.structId | select(. != $old and startswith("5-"))') || return 1
    state=$(query query structs struct "$replacement") || return 1
    assert_eq "Purchased Tank status" 135 "$(jqr "$state" '.structAttributes.status')"
    assert_eq "Original slot reused" "$slot" "$(jqr "$state" '.Struct.slot' 0)"
    fd_sell "$replacement" 384 || return 1
    run_tx "Import in A tokens" tx structs fleet-depot-import "$fd_a" 9 "$fd_coin" 110 "$fd_b" 1 --from guild_leader_b
    fd_receipt Import || return 1
    assert_eq "Import receiver" "$fd_b" "$(jqr "$receipt" '.receiver.depotId')"
    assert_eq "Imported stock" 1 "$(jqr "$receipt" '.receiver.stockAfter')"
    section "FD5: Ejection and sabotage"
    run_tx_expect_fail "No attack on a powered depot" tx structs fleet-depot-sabotage "$fd_b" 9 --from player_2
    run_tx "Revoke delegated connection right" tx structs permission-revoke-on-object "$fd_b" "$PLAYER_1_ID" "$PERM_SUBSTATION_CONNECTION" --from guild_leader_b
    run_tx "Station owner ejects depot" tx structs substation-fleet-depot-disconnect "$fd_b" "$station" --from alice
    run_tx "Station owner strikes the exposed inventory" tx structs fleet-depot-sabotage "$fd_b" 9 --from alice
    fd_receipt Sabotage || return 1
    assert_eq "Destroyed one stored Tank" 1 "$(jqr "$receipt" '.quantity')"
    section "FD6: Closure and treasury settlement"
    run_tx "Delete station with A attached" tx structs substation-delete "$station" "" --from alice
    assert_eq "Depot detached" "" "$(query query structs fleet-depot "$fd_a" | jq -r '.view.depot.substationId // ""')"
    assert_eq "Two 90 payouts and two 110 payments" 220 "$(get_balance "$va" "$fd_coin")"
    run_tx "Withdraw remaining funds" tx structs vault-send "$fd_a" "$GUILD_ID" "220$fd_coin" --from alice
    section "FD7: Reconcile receipts and final state"
    assert_eq "Two completed shipments" 2 "$fd_sales"
    printf '%s\n' "${fd_transactions[@]}" | python3 "$(dirname "${BASH_SOURCE[0]}")/fleet_depot_replay.py" || return 1
    local id
    for id in "$fd_a" "$fd_b"; do
        view=$(query query structs fleet-depot "$id") || return 1
        assert_eq "No stock or draw remains at $id" true "$(echo "$view" | jq -r '(.view.draw // 0 | tonumber)==0 and ([.view.depot.listings[].stock // 0 | tonumber]|add)==0')"
        assert_eq "Exact final vault balance" 0 "$(get_balance "$(get_vault_address "$id")" "$fd_coin")"
    done
}
