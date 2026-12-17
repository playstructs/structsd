"""Offline evidence-verifier regressions. Never start a node."""
import copy
import json
import unittest
from unittest.mock import patch

from run_v023_upgrade_rehearsal import check_binary_versions, verify_transition
from upgrade_checkpoint import matches_daemon_version


class VersionTests(unittest.TestCase):
    def test_release_and_make_binaries(self):
        for version in ('0.22.0', '0.23.0', '0.24.0'):
            for prefix in ('', 'v'):
                self.assertTrue(matches_daemon_version(prefix + version + '\n', 'v' + version))

    def test_only_one_optional_prefix(self):
        for actual in ('', 'v', 'vv0.24.0', 'V0.24.0', '0.24', 'v0.24.1', '0.24.0-rc.1',
                       'v0.24.0+dirty', '0.24.0\n0.23.0', '0.24.0 extra'):
            with self.subTest(actual=actual):
                self.assertFalse(matches_daemon_version(actual, 'v0.24.0'))

    def test_old_and_new_versions_are_checked_separately(self):
        expected = ('v0.23.0', 'v0.24.0')
        for versions, mismatch in [(('0.23.0', '0.24.0'), None), (('v0.23.0', '0.24.0'), None),
                                   (('0.24.0', '0.23.0'), 'old'), (('0.23.0', '0.24.0-rc.1'), 'new')]:
            with self.subTest(versions=versions), patch('run_v023_upgrade_rehearsal.subprocess.check_output',
                                                       side_effect=versions):
                if mismatch:
                    with self.assertRaisesRegex(ValueError, 'binary version mismatch: ' + mismatch):
                        check_binary_versions('old', 'new', expected)
                else:
                    check_binary_versions('old', 'new', expected)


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
