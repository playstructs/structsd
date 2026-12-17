"""Offline negative controls for the native upgrade comparison."""
import copy
import json
import unittest

from verify_v024_upgrade import expected_state, verify_transition


def fixture():
    data = dict(players=dict(alice='1-1', bob='1-2'), planet='2-1', target='2-2',
                mine='5-3', refine='5-4', build='5-5', fleet='9-1', build_start=2, raid_start=3)

    def rows(pairs):
        return [dict(attributeId=k, value=str(v)) for k, v in pairs]

    old = dict(params={}, providerList=[{'id': '10-1', 'rate': {'denom': 'ualpha', 'amount': '2'}}],
               guildList=[dict(id='0-1')], vaultOwnerList=['0-1', '1-1'],
               permissionList=[dict(permissionId=k, value='1') for k in ('0-1@1-1', '5-3@1-1')],
               guildRankPermissionList=[dict(objectId='12-1')],
               structList=[{'id': data[k]} for k in ('mine', 'refine', 'build')],
               planetList=[{'id': data['target'], 'locationListStart': data['fleet']}],
               gridList=rows([('0-1-1', 1), ('4-1-1', 1100000)]),
               structAttributeList=rows([('1-5-3', 7), ('1-5-4', 7), ('2-5-5', 2)]),
               planetAttributeList=rows([('10-2-2', 3)] + [(str(i) + '-2-1', 1) for i in range(12, 16)]))
    chain = 'structs-local-v024-rehearsal'
    before = dict(initial_height='100', chain_id=chain, app_state=dict(structs=old,
        circuit=dict(account_permissions=[{'address': 'operator'}],
                     disabled_type_urls=['/ibc.applications.transfer.v1.MsgTransfer', '/cosmos.gov.v1.MsgVote']),
        bank=dict(balances=[]), staking=dict(delegations=[], unbonding_delegations=[], redelegations=[])))
    header = dict(block_id=dict(hash='01' * 32),
                  block=dict(header=dict(height='100', time='2026-12-15T00:00:00Z', chain_id=chain)))
    after = copy.deepcopy(before)
    after['initial_height'] = '104'
    after['app_state']['circuit'] = dict(account_permissions=[],
                                       disabled_type_urls=['/ibc.applications.transfer.v1.MsgTransfer'])
    state, seeds = expected_state(before, header, data)
    after['app_state']['structs'] = state
    blocks = [dict(height=str(i), finalize_block_events=[]) for i in range(100, 104)]

    def emit(kind, **fields):
        blocks[0]['finalize_block_events'].append(dict(type='structs.structs.Event' + kind,
            attributes=[dict(key=k, value=json.dumps(v)) for k, v in fields.items()]))

    emit('ProductionDay', clock=state['productionClock'])
    emit('FleetDepot', guildId='0-1', denom='uguild.0-1', depot=state['fleetDepotList'][0])
    for category, seed in seeds.items():
        emit('Work', action='replaced', job=dict(category=category, challenge=seed))
    return before, after, blocks, header, data


class TestV24Rehearsal(unittest.TestCase):
    def test_restart_waits_for_a_new_commit_beyond_saved_height(self):
        from unittest.mock import Mock, call
        from verify_v024_upgrade import wait_for_reopened_chain
        runner = Mock()
        node = object()
        runner.height.return_value = 15345
        wait_for_reopened_chain(runner, node, 15341)
        self.assertEqual(runner.wait_height.call_args_list,
                         [call(runner.new, node, 15341), call(runner.new, node, 15346)])

    def test_boundary(self):
        args = fixture()
        original = copy.deepcopy(args)
        result = verify_transition(*args)
        self.assertEqual(original, args)
        self.assertEqual(result['released_draw'], 1000000)
        state = args[1]['app_state']['structs']
        self.assertEqual(state['gridList'][1]['value'], '100000')
        self.assertEqual(state['structAttributeList'][0]['value'], '3')
        self.assertEqual(state['structList'][2]['buildOpening']['startHeight'], '2')
        self.assertEqual(state['planetList'][0]['raidOpening']['startHeight'], '3')

    def test_empty_depot_migration_and_permission_cleanup(self):
        args = fixture()
        state = args[1]['app_state']['structs']
        self.assertEqual(state['vaultOwnerList'], ['0-1', '1-1', '12-1'])
        self.assertEqual(state['permissionList'], [dict(permissionId='0-1@1-1', value='1')])
        self.assertEqual(state['guildRankPermissionList'], [])
        depot, = state['fleetDepotList']
        self.assertEqual((depot['id'], depot['substationId']), ('12-1', ''))
        self.assertEqual([row['typeId'] for row in depot['listings']], list(map(str, range(2, 14))))
        for fault in ('stock', 'vault', 'rank', 'grant', 'missing', 'duplicate', 'denom', 'reserve'):
            with self.subTest(fault=fault):
                altered = copy.deepcopy(args)
                after = altered[1]['app_state']['structs']
                events = altered[2][0]['finalize_block_events']
                event = next(e for e in events if e['type'].endswith('EventFleetDepot'))
                if fault == 'stock':
                    after['fleetDepotList'][0]['listings'][0]['stock'] = '1'
                elif fault == 'vault':
                    after['vaultOwnerList'].remove('12-1')
                elif fault == 'rank':
                    after['guildRankPermissionList'].append(dict(objectId='12-1'))
                elif fault == 'grant':
                    after['permissionList'].clear()
                elif fault == 'missing':
                    events.remove(event)
                elif fault == 'duplicate':
                    events.append(event)
                elif fault == 'denom':
                    next(a for a in event['attributes'] if a['key'] == 'denom')['value'] = '"uguild.0-2"'
                else:
                    after['providerList'][0]['reserveSetAside'] = True
                with self.assertRaises(ValueError):
                    verify_transition(*altered)

    def test_legacy_provider_price_is_preserved(self):
        args = fixture()
        provider = args[1]['app_state']['structs']['providerList'][0]
        self.assertEqual(provider['rateCapacity'], '1')
        provider['rateCapacity'] = '1000'
        with self.assertRaises(ValueError):
            verify_transition(*args)

    def test_funded_reserve_is_priced_at_checkpoint(self):
        before, _, _, header, data = fixture()
        old = before['app_state']['structs']
        old['gridList'].append(dict(attributeId='14-10-1', value='98'))
        old['providerList'][0]['providerCancellationPenalty'] = '0.100000000000000000'
        old['agreementList'] = [dict(providerId='10-1', capacity='3', startBlock='97', endBlock='110')]
        state, _ = expected_state(before, header, data)
        p = state['providerList'][0]
        self.assertEqual(p['collateralReserve'], '72.600000000000000000')
        self.assertFalse(p['closing'])
        self.assertEqual(p['pendingEarnings'], '')

    def test_upgrade_requires_empty_alpha_window_export(self):
        for value in (None, [], [{"channelId": "channel-0"}], {}):
            with self.subTest(value=value):
                args = fixture()
                state = args[1]['app_state']['structs']
                self.assertEqual(state.pop('ibcAlphaWindows'), [])
                if value is not None:
                    state['ibcAlphaWindows'] = value
                if value == []:
                    verify_transition(*args)
                else:
                    with self.assertRaisesRegex(ValueError, 'ibcAlphaWindows'):
                        verify_transition(*args)

    def test_reject_legacy_operator_pauses_and_unearned_recovery(self):
        for case in ('grant', 'pause', 'unpause', 'recovery'):
            with self.subTest(case=case):
                args = fixture()
                state = args[1]['app_state']
                if case == 'grant':
                    state['circuit']['account_permissions'].append({'address': 'operator'})
                elif case == 'pause':
                    state['circuit']['disabled_type_urls'].append('/cosmos.gov.v1.MsgVote')
                elif case == 'unpause':
                    state['circuit']['disabled_type_urls'].clear()
                else:
                    state['structs']['providerRecoveries'].append({'providerId': '10-1'})
                with self.assertRaises(ValueError):
                    verify_transition(*args)

    def test_unexpected_changes(self):
        for key in ('gridList', 'structAttributeList', 'planetList', 'structList', 'planetAttributeList'):
            with self.subTest(key=key):
                args = fixture()
                args[1]['app_state']['structs'][key].pop()
                with self.assertRaises(ValueError):
                    verify_transition(*args)

    def test_wrong_events_header_and_money(self):
        for change in ('duplicate', 'missing', 'header', 'bank', 'transaction', 'height'):
            with self.subTest(change=change):
                args = fixture()
                events = args[2][0]['finalize_block_events']
                if change == 'duplicate':
                    events.append(events[-1])
                elif change == 'missing':
                    events.pop()
                elif change == 'header':
                    args[3]['block_id']['hash'] = '02' * 32
                elif change == 'bank':
                    args[1]['app_state']['bank']['balances'].append(
                        dict(address='alice', coins=[dict(denom='ualpha', amount='1')]))
                elif change == 'transaction':
                    args[2][1]['txs_results'] = [{}]
                else:
                    args[2].pop()
                with self.assertRaises(ValueError):
                    verify_transition(*args)
