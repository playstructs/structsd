#!/usr/bin/env python3
"""Fresh local v0.22.0 -> v0.23.0 governance/halt/restart rehearsal.

Only loopback endpoints and freshly generated test keys are used. Requires two
explicit, provenance-checked binaries. Artifacts are retained in a fresh directory.
The focused fixture is not the full gameplay suite or a production-scale test.
"""
import argparse
from collections import defaultdict
import copy
import hashlib
import json
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import tempfile
import time
from urllib.request import urlopen

from prepare_upgrade_rehearsal import bootstrap
from run_export_restart import assert_no_nodes
from run_upgrade_rehearsal import Rehearsal
from seed_upgrade_agreements import created_object
from upgrade_checkpoint import matches_daemon_version
from verify_upgrade_bank import attributes, balances, coins
from verify_upgrade_staking import staking_projection


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify_transition(before, after, blocks):
    """Require exact Structs preservation except sectors; replay every bank delta."""
    expected = list(range(int(before['initial_height']), int(after['initial_height'])))
    if [int(block['height']) for block in blocks] != expected or not expected:
        raise ValueError('incomplete comparison block window')
    old, new = copy.deepcopy(before['app_state']['structs']), copy.deepcopy(after['app_state']['structs'])
    original = {row['id']: row for row in old['planetList']}
    final = {row['id']: row for row in new['planetList']}
    if not original or original.keys() != final.keys():
        raise ValueError('fixture planets missing or changed')
    sector_events = {}
    bank = defaultdict(int, balances(before))
    bank_events = 0
    for block in blocks:
        if block.get('txs_results'):
            raise ValueError('unexpected transactions in quiet upgrade window')
        for event in block.get('finalize_block_events') or []:
            kind = event['type']
            if kind == 'structs.structs.EventVaultAddress':
                raise ValueError('v0.22 vault provisioning unexpectedly replayed')
            if kind == 'structs.structs.EventPlanet':
                row = json.loads(attributes(event)['planet'])
                if row['id'] in sector_events:
                    raise ValueError('duplicate planet migration event')
                sector_events[row['id']] = row
            if kind in ('coin_spent', 'coin_received'):
                data = attributes(event)
                address = data['spender' if kind == 'coin_spent' else 'receiver']
                for denom, amount in coins(data['amount']).items():
                    bank[address, denom] += (-1 if kind == 'coin_spent' else 1) * amount
                bank_events += 1
    for identity, row in final.items():
        if int(row.get('sector', 0)) not in (127, 999, 44):
            raise ValueError('invalid sector')
        if int(original[identity].get('sector', 0)) == 0:
            if sector_events.get(identity) != row:
                raise ValueError('planet event does not reconstruct migrated planet')
        elif row['sector'] != original[identity]['sector']:
            raise ValueError('existing sector changed')
        row.pop('sector', None)
        original[identity].pop('sector', None)
    if sector_events.keys() - original.keys():
        raise ValueError('unexpected planet event')
    if old != new:
        changed = [key for key in old.keys() | new.keys() if old.get(key) != new.get(key)]
        raise ValueError('unexpected Structs state changes: ' + ', '.join(sorted(changed)))
    if staking_projection(before['app_state']) != staking_projection(after['app_state']):
        raise ValueError('delegations or pending staking records changed')
    actual = balances(after)
    if any(bank[key] != actual.get(key, 0) for key in bank.keys() | actual.keys()):
        raise ValueError('bank events do not reconcile all balances')
    return {'planet_events': len(sector_events), 'bank_events': bank_events,
            'structs_preserved_except_sectors': True, 'staking_positions_preserved': True,
            'all_bank_balances_replayed': True, 'no_vault_migration_replayed': True}


class V23Rehearsal(Rehearsal):
    def node(self, binary, log):
        return self.start([str(binary), 'start', '--home', str(self.home),
            '--p2p.laddr', 'tcp://127.0.0.1:26656', '--rpc.laddr', 'tcp://127.0.0.1:26657',
            '--p2p.seeds', '', '--p2p.persistent_peers', '', '--p2p.pex=false',
            '--api.enable=false', '--grpc.enable=true', '--grpc.address', '127.0.0.1:9090', '--grpc-web.enable=false',
            '--pruning', 'nothing'], log)

    def rpc(self, path):
        with urlopen('http://127.0.0.1:26657/' + path, timeout=30) as response:
            document = json.load(response)
        if 'error' in document:
            raise ValueError(str(document['error']))
        return document['result']

    def send(self, label, *args, signer='alice'):
        result = self.tx(*args, signer=signer)
        self.save(label + '.json', result)
        print(label + ': delivered at ' + result['height'], flush=True)
        return result

    def seed(self):
        validator = self.cli(self.old, 'query', 'staking', 'validators')['validators'][0]['operator_address']
        self.send('register-bob', 'staking', 'delegate', validator, '10000000ualpha', signer='bob')
        players, vaults = {}, {}
        for key in ('alice', 'bob'):
            address = self.cli(self.old, 'keys', 'show', key, '--keyring-backend', 'test')['address']
            players[key] = self.cli(self.old, 'query', 'structs', 'address', address)['playerId']
            vaults[key] = self.cli(self.old, 'query', 'structs', 'vault', players[key])['address']
            self.send('fund-vault-' + key, 'bank', 'send', address, vaults[key], '20000000ualpha', signer=key)
            self.send('provision-vault-' + key, 'structs', 'vault-send', players[key], players[key], '1ualpha', signer=key)
            self.send('planet-' + key, 'structs', 'planet-explore', players[key], signer=key)
        allocation = created_object(self.send('allocation', 'structs', 'allocation-create', players['alice'], '100000',
            '--allocation-type', 'static'), 'Allocation', 'allocation')
        station = created_object(self.send('substation', 'structs', 'substation-create', players['alice'], allocation['id']), 'Substation', 'substation')
        reactor = self.cli(self.old, 'query', 'structs', 'reactor-all')['Reactor'][0]['id']
        guild = created_object(self.send('guild', 'structs', 'guild-create', reactor, 'local-rehearsal', station['id']), 'Guild', 'guild')
        provider = created_object(self.send('provider', 'structs', 'provider-create', station['id'], '3ualpha',
            'open-market', '0.5', '0.25', '1', '1000', '1', '10000'), 'Provider', 'provider')
        agreement = created_object(self.send('agreement', 'structs', 'agreement-open', provider['id'], '1000', '100', signer='bob'), 'Agreement', 'agreement')
        self.send('pending-unbonding', 'staking', 'unbond', validator, '1000000ualpha', signer='bob')
        fixture = dict(players=players, vaults=vaults, validator=validator, station=station,
                       allocation=allocation, guild=guild, provider=provider, agreement=agreement)
        self.save('fixture.json', fixture)
        return fixture

    def govern(self, version="v0.23.0", lead=100):
        height = self.height(self.old) + lead
        receipt = self.send('proposal', 'upgrade', 'software-upgrade', version, '--title', f'Local {version} rehearsal',
            '--summary', 'Private fresh-chain upgrade test', '--upgrade-height', str(height),
            '--upgrade-info', '{}', '--no-validate', '--deposit', '10000000ualpha')
        ids = [a['value'] for e in receipt['events'] if e['type'] == 'submit_proposal'
               for a in e['attributes'] if a['key'] == 'proposal_id']
        if len(ids) != 1:
            raise ValueError('ambiguous upgrade proposal')
        self.send('vote', 'gov', 'vote', ids[0], 'yes')
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            proposal = self.cli(self.old, 'query', 'gov', 'proposal', ids[0])['proposal']
            if proposal['status'] in ('PROPOSAL_STATUS_PASSED', 3):
                self.save('passed-proposal.json', proposal)
                return height
            if proposal['status'] in ('PROPOSAL_STATUS_REJECTED', 'PROPOSAL_STATUS_FAILED', 4, 5):
                raise ValueError('upgrade proposal rejected')
            time.sleep(1)
        raise TimeoutError('proposal did not pass')

    def execute(self):
        if digest(self.old) != self.manifest['binary_sha256'] or digest(self.new) != self.manifest['new_binary_sha256']:
            raise ValueError('binary changed after preparation')
        node = self.node(self.old, 'old-node.log')
        self.wait_height(self.old, node, 5)
        fixture = self.seed()
        height = self.govern()
        print('Waiting for v0.22.0 halt at ' + str(height), flush=True)
        marker = self.home / 'data/upgrade-info.json'
        deadline = time.monotonic() + 240
        while not marker.exists():
            if node.poll() is not None or time.monotonic() > deadline:
                raise RuntimeError('old node did not reach upgrade halt')
            time.sleep(1)
        self.stop(node)
        plan = json.loads(marker.read_text())
        if plan['name'] != 'v0.23.0' or int(plan['height']) != height:
            raise ValueError('unexpected halt plan')
        before = self.export(self.old, height - 1, 'before.json')
        checkpoint = self.directory / 'checkpoint'
        shutil.copytree(self.home, checkpoint)
        print('Saved untouched pre-upgrade checkpoint', flush=True)
        node = self.node(self.new, 'new-node.log')
        self.wait_height(self.new, node, height + 3)
        blocks = [self.rpc('block_results?height=' + str(h)) for h in range(height, height + 4)]
        headers = [self.rpc('block?height=' + str(h))['block']['header'] for h in range(height - 1, height + 4)]
        self.save('upgrade-blocks.json', blocks)
        self.save('upgrade-headers.json', headers)
        self.stop(node)
        after = self.export(self.new, height + 3, 'after.json')
        verification = verify_transition(before, after, blocks)
        self.save('transition-verification.json', verification)
        print('Migration state and event checks passed', flush=True)
        # Native reopen, followed by real new-version transactions.
        node = self.node(self.new, 'cold-reopen.log')
        self.wait_height(self.new, node, height + 6)
        self.old = self.new  # Reuse the receipt-checking tx helper on the upgraded node.
        station = fixture['station']['id']
        initial = self.cli(self.new, 'query', 'structs', 'substation', station)
        if int(initial['gridAttributes'].get('connectionCapacityMaximum', 0)) != 0:
            raise ValueError('legacy station did not default to unlimited')
        cap_tx = self.send('cap-set', 'structs', 'substation-update-connection-capacity-maximum', station, '20000')
        grid_events = [json.loads(attributes(e)['gridRecord']) for e in cap_tx['events'] if e['type'] == 'structs.structs.EventGrid']
        if not any(row.get('attributeId') == '15-' + station and int(row['value']) == 20000 for row in grid_events):
            raise ValueError('cap change missing EventGrid')
        capped = self.cli(self.new, 'query', 'structs', 'substation', station)
        if int(capped['gridAttributes']['connectionCapacityMaximum']) != 20000 or int(capped['gridAttributes']['connectionCapacity']) > 20000:
            raise ValueError('new substation cap not applied')
        denied = False
        try:
            self.tx('structs', 'substation-update-connection-capacity-maximum', station, '1', signer='bob')
        except RuntimeError as error:
            if 'permission' not in str(error).lower():
                raise
            denied = True
            self.save('cap-denied.json', {'error': str(error)})
        if not denied or self.cli(self.new, 'query', 'structs', 'substation', station) != capped:
            raise ValueError('unauthorized cap update was not rejected without mutation')
        self.send('cap-clear', 'structs', 'substation-update-connection-capacity-maximum', station, '0')
        cleared = self.cli(self.new, 'query', 'structs', 'substation', station)
        if cleared != initial:
            raise ValueError('clearing cap did not restore station query')
        # Bob's already-created planet must retain its sector through ordinary writes.
        planet_id = self.cli(self.new, 'query', 'structs', 'player', fixture['players']['bob'])['Player']['planetId']
        planet = self.cli(self.new, 'query', 'structs', 'planet', planet_id)['Planet']
        self.send('planet-rename', 'structs', 'planet-update-name', planet_id, 'RehearsalWorld', signer='bob')
        renamed = self.cli(self.new, 'query', 'structs', 'planet', planet_id)['Planet']
        if planet['sector'] != renamed['sector']:
            raise ValueError('renaming changed sector')
        self.cli(self.new, 'keys', 'add', 'charlie', '--keyring-backend', 'test', '--no-backup')
        charlie = self.cli(self.new, 'keys', 'show', 'charlie', '--keyring-backend', 'test')['address']
        alice = self.cli(self.new, 'keys', 'show', 'alice', '--keyring-backend', 'test')['address']
        self.send('fund-charlie', 'bank', 'send', alice, charlie, '20000000ualpha')
        self.send('register-charlie', 'staking', 'delegate', fixture['validator'], '10000000ualpha', signer='charlie')
        charlie_id = self.cli(self.new, 'query', 'structs', 'address', charlie)['playerId']
        new_planet = created_object(self.send('new-planet', 'structs', 'planet-explore', charlie_id, signer='charlie'), 'Planet', 'planet')
        if int(new_planet['sector']) not in (127, 999, 44):
            raise ValueError('new planet missing a valid sector')
        last = self.height(self.new)
        self.stop(node)
        self.export(self.new, last, 'post-transactions.json')
        verification.update(upgrade_height=height, comparison_height=height + 3,
            cold_reopen=True, cap_set_clear_and_denial=True, sector_preserved_on_rename=True,
            new_planet_sector=True,
            scope='Fresh single-validator chain; focused fixture, not full lifecycle or production scale')
        self.save('result.json', verification)
        self.manifest['status'] = 'focused native upgrade and continuation checks passed'
        self.save('manifest.json', self.manifest)
        return verification


def check_binary_versions(old, new, versions):
    for path, version in ((old, versions[0]), (new, versions[1])):
        reported = subprocess.check_output([str(path), 'version'], text=True).strip()
        if not matches_daemon_version(reported, version):
            raise ValueError(f'binary version mismatch: {path} reported {reported!r}, expected {version}')


def prepare(parent, old, new, *, versions=("v0.22.0", "v0.23.0"), chain_id="structs-local-v023-rehearsal",
            commit_ms=500, scripts=()):
    check_binary_versions(old, new, versions)
    assert_no_nodes()
    with socket.socket() as connection:
        connection.bind(('127.0.0.1', 9090))
    directory = Path(tempfile.mkdtemp(prefix='fresh-chain-', dir=parent)).resolve()
    directory.chmod(0o700)
    manifest = {'binary': str(old), 'binary_sha256': digest(old), 'new_binary': str(new),
        'new_binary_sha256': digest(new), 'chain_home': str(directory / 'chain')}
    for label, binary in (('old', old), ('new', new)):
        (directory / (label + '-version.txt')).write_text(subprocess.check_output([str(binary), 'version', '--long'], text=True))
        (directory / (label + '-modules.txt')).write_text(subprocess.check_output(['go', 'version', '-m', str(binary)], text=True))
    manifest['scripts_sha256'] = {name: digest(Path(__file__).with_name(name)) for name in (
        'run_v023_upgrade_rehearsal.py', 'run_upgrade_rehearsal.py', 'prepare_upgrade_rehearsal.py',
        'upgrade_checkpoint.py', 'verify_upgrade_bank.py', 'verify_upgrade_staking.py', *scripts)}
    (directory / 'manifest.json').write_text(json.dumps(manifest, indent=2))
    bootstrap(directory, chain_id=chain_id)
    genesis_path = directory / 'chain/config/genesis.json'
    genesis = json.loads(genesis_path.read_text())
    genesis['app_state']['gov']['params'].update(voting_period='12s', expedited_voting_period='6s')
    genesis_path.write_text(json.dumps(genesis, indent=2))
    config = directory / 'chain/config/config.toml'
    config.write_text(re.sub(r'^timeout_commit = .*$', f'timeout_commit = "{commit_ms}ms"', config.read_text(), flags=re.M))
    with (directory / 'validate.log').open('w') as log:
        subprocess.run([str(old), 'genesis', 'validate', '--home', str(directory / 'chain')], stdout=log, stderr=log, check=True)
    manifest = json.loads((directory / 'manifest.json').read_text())
    manifest['genesis_sha256'] = digest(genesis_path)
    (directory / 'manifest.json').write_text(json.dumps(manifest, indent=2))
    return directory


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--old-binary', type=Path, required=True)
    parser.add_argument('--new-binary', type=Path, required=True)
    parser.add_argument('--output-parent', type=Path, required=True)
    args = parser.parse_args()
    directory = prepare(args.output_parent.resolve(strict=True), args.old_binary.resolve(strict=True), args.new_binary.resolve(strict=True))
    print('Rehearsal artifacts: ' + str(directory), flush=True)
    runner = V23Rehearsal(directory, args.new_binary)
    try:
        runner.execute()
    except BaseException as error:
        runner.save('failure.json', {'error': str(error)})
        raise
    finally:
        runner.cleanup()


if __name__ == '__main__':
    def terminated(*_):
        raise SystemExit('terminated')

    signal.signal(signal.SIGTERM, terminated)
    main()
