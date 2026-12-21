#!/usr/bin/env python3
"""Local v0.23.0 -> v0.24.0 native upgrade with real governance and work."""
import argparse
import json
from pathlib import Path
import shutil
import signal
import time

from run_v023_upgrade_rehearsal import V23Rehearsal, digest, prepare
from seed_upgrade_agreements import created_object
from verify_v024_upgrade import AGREEMENTS, continuation, legacy_proof, verify_open, verify_transition


class V24Rehearsal(V23Rehearsal):
    def query(self, *args):
        return self.cli(self.old, 'query', 'structs', *args)

    def fund_agreements(self, fixture):
        provider = fixture['provider']['id']
        for pool in ('collateral', 'earnings'):
            association, = self.query('provider-' + pool + '-address', provider)['internalAddressAssociation']
            if association['objectId'] != provider or not association['address']:
                raise ValueError('incorrect provider pool association')
            fixture[pool] = association['address']
        fixture['funded'] = {}
        for signer, duration, capacity in AGREEMENTS:
            tx = self.send('open-' + signer, 'structs', 'agreement-open', provider,
                           str(duration), str(capacity), signer=signer)
            row = created_object(tx, 'Agreement', 'agreement')
            verify_open(fixture, tx, row, signer, duration, capacity)
            fixture['funded'][signer] = row

    def populate(self, node):
        fixture = self.seed()
        alice, bob = (self.query('player', fixture['players'][key])['Player'] for key in ('alice', 'bob'))
        fixture.update(planet=alice['planetId'], target=bob['planetId'], fleet=alice['fleetId'])
        command = self.query('fleet', bob['fleetId'])['Fleet']['commandStruct']

        def initiate(label, owner, kind, slot):
            tx = self.send(label, 'structs', 'struct-build-initiate', fixture['players'][owner],
                           str(kind), 'land', str(slot), signer=owner)
            fixture[label] = created_object(tx, 'Struct', 'structure')['id']
            return int(tx['height'])

        def complete(label, start, age):
            self.wait_height(self.old, node, start + age)
            proof = legacy_proof(fixture[label] + 'BUILD' + str(start))
            self.send('built-' + label, 'structs', 'struct-build-complete', fixture[label], *proof)

        complete('mine', initiate('mine', 'alice', 14, 1), 10)
        complete('refine', initiate('refine', 'alice', 15, 2), 700)
        start = self.query('planet', fixture['planet'])['planetAttributes']['blockStartOreMine']
        print('Waiting for the released 14,000-block Ore range', flush=True)
        self.wait_height(self.old, node, int(start) + 14000, timeout=1800)
        proof = legacy_proof(fixture['mine'] + 'MINE' + start)
        self.send('legacy-ore', 'structs', 'struct-ore-mine-complete', fixture['mine'], *proof)
        # The short seed contract has expired. Fund both consumers after the
        # longest wait so their contracts span the halt and the first restart.
        self.fund_agreements(fixture)
        fixture['build_start'] = initiate('build', 'bob', 9, 1)
        self.send('move', 'structs', 'fleet-move', fixture['fleet'], fixture['target'])
        self.send('drop-shield', 'structs', 'struct-deactivate', command, signer='bob')
        fixture['raid_start'] = int(self.query('planet', fixture['target'])['planetAttributes']['blockStartRaid'])
        self.save('fixture.json', fixture)
        return fixture

    def execute(self):
        if digest(self.old) != self.manifest['binary_sha256'] or digest(self.new) != self.manifest['new_binary_sha256']:
            raise ValueError('binary changed after preparation')
        node = self.node(self.old, 'old-node.log')
        self.wait_height(self.old, node, 5)
        fixture = self.populate(node)
        height = self.govern('v0.24.0', 950)
        self.name = 'v0.24.0'
        if self.approved_upgrade_height() != height:
            raise ValueError('approved height mismatch')
        print('Waiting for upgrade at', height, flush=True)
        marker = self.home / 'data/upgrade-info.json'
        deadline = time.monotonic() + 240
        while not marker.exists():
            if node.poll() is not None or time.monotonic() > deadline:
                raise RuntimeError('old node did not reach upgrade halt')
            time.sleep(.2)
        self.stop(node)
        plan = json.loads(marker.read_text())
        if plan['name'] != self.name or int(plan['height']) != height:
            raise ValueError('unexpected halt plan')
        before = self.export(self.old, height - 1, 'before.json')
        shutil.copytree(self.home, self.directory / 'checkpoint')
        self.run_candidate(before, fixture, height)

    def run_candidate(self, before, fixture, height):
        node = self.node(self.new, 'new-node.log')
        self.wait_height(self.new, node, height + 3)
        blocks = [self.rpc('block_results?height=' + str(h)) for h in range(height, height + 4)]
        header = self.rpc('block?height=' + str(height))
        self.save('upgrade-blocks.json', blocks)
        self.save('upgrade-block.json', header)
        self.stop(node)
        after = self.export(self.new, height + 3, 'after.json')
        result = verify_transition(before, after, blocks, header, fixture)
        if result['catalog_updates'] != ['1']:
            raise ValueError('expected one Command Ship update')
        self.save('transition-verification.json', result)
        self.old = self.new
        continuation(self, fixture, height, result)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--old-binary', type=Path, required=True)
    parser.add_argument('--new-binary', type=Path, required=True)
    parser.add_argument('--output-parent', type=Path, required=True)
    args = parser.parse_args()
    old, new = args.old_binary.resolve(strict=True), args.new_binary.resolve(strict=True)
    directory = prepare(args.output_parent.resolve(strict=True), old, new, versions=('v0.23.0', 'v0.24.0'),
                        chain_id='structs-local-v024-rehearsal', commit_ms=15,
                        scripts=('run_v024_upgrade_rehearsal.py', 'verify_v024_upgrade.py'))
    print('Artifacts:', directory, flush=True)
    runner = V24Rehearsal(directory, new)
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
