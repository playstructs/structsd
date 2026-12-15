"""Offline evidence-verifier regressions. Never start a node."""
import copy
import json
import unittest

from run_v023_upgrade_rehearsal import verify_transition


def fixture():
    before = {'initial_height': '10', 'app_state': {
        'structs': {'planetList': [{'id': '2-1', 'name': 'Legacy'}], 'vaults': ['unchanged']},
        'staking': {'delegations': [], 'unbonding_delegations': [], 'redelegations': []},
        'bank': {'balances': [{'address': 'alice', 'coins': [{'denom': 'ualpha', 'amount': '100'}]}]}}}
    after = copy.deepcopy(before)
    after['initial_height'] = '11'
    after['app_state']['structs']['planetList'][0]['sector'] = '127'
    event = {'type': 'structs.structs.EventPlanet', 'attributes': [
        {'key': 'planet', 'value': json.dumps(after['app_state']['structs']['planetList'][0])}]}
    blocks = [{'height': '10', 'txs_results': [], 'finalize_block_events': [event]}]
    return before, after, blocks


class TransitionTests(unittest.TestCase):
    def test_sector_only_migration(self):
        before, after, blocks = fixture()
        original = copy.deepcopy((before, after, blocks))
        self.assertEqual(verify_transition(before, after, blocks)['planet_events'], 1)
        self.assertEqual((before, after, blocks), original)

    def test_rejects_missing_and_duplicate_events(self):
        for duplicate in (False, True):
            before, after, blocks = fixture()
            events = blocks[0]['finalize_block_events']
            if duplicate:
                events.append(copy.deepcopy(events[0]))
            else:
                events.clear()
            with self.assertRaises(ValueError):
                verify_transition(before, after, blocks)

    def test_rejects_unintended_state_or_asset_changes(self):
        for module in ('structs', 'bank', 'staking'):
            before, after, blocks = fixture()
            state = after['app_state'][module]
            if module == 'structs':
                state['vaults'] = []
            elif module == 'bank':
                state['balances'][0]['coins'][0]['amount'] = '101'
            else:
                state['delegations'] = [{'delegator_address': 'alice', 'validator_address': 'validator', 'shares': '1'}]
            with self.assertRaises(ValueError):
                verify_transition(before, after, blocks)

    def test_bank_delta_requires_public_event(self):
        before, after, blocks = fixture()
        after['app_state']['bank']['balances'][0]['coins'][0]['amount'] = '101'
        blocks[0]['finalize_block_events'].append({'type': 'coin_received', 'attributes': [
            {'key': 'receiver', 'value': 'alice'}, {'key': 'amount', 'value': '1ualpha'}]})
        self.assertEqual(verify_transition(before, after, blocks)['bank_events'], 1)

    def test_rejects_wrong_window_transactions_and_vault_replay(self):
        for mode in ('height', 'transaction', 'vault'):
            before, after, blocks = fixture()
            if mode == 'height':
                blocks[0]['height'] = '11'
            elif mode == 'transaction':
                blocks[0]['txs_results'] = [{'code': 0}]
            else:
                blocks[0]['finalize_block_events'].append({'type': 'structs.structs.EventVaultAddress'})
            with self.assertRaises(ValueError):
                verify_transition(before, after, blocks)


if __name__ == '__main__':
    unittest.main()
