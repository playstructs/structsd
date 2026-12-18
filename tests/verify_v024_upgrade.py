"""Independent export, block event and post-upgrade checks for v0.24."""
import base64
from collections import defaultdict
import copy
from datetime import datetime
import hashlib
import json
import subprocess
import time

from prepare_upgrade_rehearsal import fixture_arguments
from verify_upgrade_bank import attributes, balances, coins
from verify_upgrade_staking import staking_projection

RULES = dict(work='600000000', windowSeconds=86400, mineSteps=3, refineSteps=6)
# Signer, blocks, mW. Staggered starts at odd capacities exercise the
# half-rate holdback and the distinction between reserves and whole coins.
AGREEMENTS = (('bob', 5000, 101), ('alice', 7500, 201))


def legacy_proof(prefix):
    for nonce in range(1_000_000):
        proof = hashlib.sha256((prefix + 'NONCE' + str(nonce)).encode()).hexdigest()
        if proof.startswith('0'):
            return proof, str(nonce)
    raise ValueError('legacy proof not found')


def require(condition, message):
    if not condition:
        raise ValueError(message)


def verify_open(fixture, tx, row, signer, duration, capacity):
    height = int(tx['height'])
    require(row['owner'] == fixture['players'][signer] and row['providerId'] == fixture['provider']['id']
            and int(row['startBlock']) == height and int(row['endBlock']) == height + duration
            and int(row['capacity']) == capacity, 'unexpected legacy agreement terms')
    source = fixture['vaults'][signer]
    payments = [attributes(e) for e in tx['events'] if e['type'] == 'transfer']
    deposits = [(p['sender'], p['amount']) for p in payments if p['recipient'] == fixture['collateral']]
    require(deposits == [(source, f'{3 * duration * capacity}ualpha')], 'incorrect agreement deposit')


def verify_funded(before, after, fixture):
    state = before['app_state']['structs']
    provider, = state['providerList']
    pid = provider['id']
    require(pid == fixture['provider']['id'] and provider['rate'] == dict(amount='3', denom='ualpha')
            and provider['providerCancellationPenalty'] == '0.500000000000000000'
            and provider['consumerCancellationPenalty'] == '0.250000000000000000',
            'unexpected legacy provider terms')
    accounts = [fixture['collateral'], fixture['earnings'], *fixture['vaults'].values()]
    require(len(set(accounts)) == 4 and all(accounts), 'fixture accounts must be distinct')
    rows = state['agreementList']
    grid = {r['attributeId']: int(r['value']) for r in state['gridList']}
    checkpoint = grid['14-' + pid]
    require(len(rows) == len(AGREEMENTS) and len({r['id'] for r in rows}) == len(rows)
            and len({r['allocationId'] for r in rows}) == len(rows), 'expected two distinct agreements')
    allocations = {r['id']: r for r in state['allocationList']}
    principal = load = earned = 0
    starts = []
    for signer, duration, capacity in AGREEMENTS:
        row = fixture['funded'][signer]
        start = int(row['startBlock'])
        require(row in rows and row['providerId'] == pid and row['owner'] == fixture['players'][signer]
                and int(row['capacity']) == capacity and int(row['endBlock']) == start + duration
                and 0 < start <= checkpoint < int(before['initial_height'])
                and start + duration > int(after['initial_height']), 'agreement not live across upgrade')
        aid = row['allocationId']
        allocation = allocations.get(aid, {})
        require(allocation.get('type') == 'providerAgreement' and allocation['controller'] == row['owner']
                and allocation['sourceObjectId'] == provider['substationId'] and grid.get('5-' + aid) == capacity,
                'agreement allocation mismatch')
        starts.append(start)
        principal += 3 * capacity * duration
        load += capacity
        earned += 3 * capacity * (checkpoint - start)
    require(starts[0] < starts[1] == checkpoint and grid['3-' + pid] == load, 'wrong checkpoint or provider load')
    # The second open releases half the first contract's earned service,
    # truncated to whole coins. The expired 1,000 x 100 seed has paid in full.
    held = principal - earned // 2
    earnings = 300000 + earned // 2
    for document in (before, after):
        bank = balances(document)
        require(bank.get((fixture['collateral'], 'ualpha')) == held
                and bank.get((fixture['earnings'], 'ualpha')) == earnings, 'provider pool balance mismatch')
    migrated, = after['app_state']['structs']['providerList']
    return dict(ids=[fixture['funded'][s]['id'] for s, _, _ in AGREEMENTS], checkpoint=checkpoint,
                principal=principal, collateral=held, earnings=earnings, reserve=migrated['collateralReserve'])


def number(value):
    return int(value).to_bytes(8, 'big')


def string(value):
    raw = value.encode()
    return len(raw).to_bytes(2, 'big') + raw


def challenge(payload):
    return base64.b64encode(hashlib.sha256(payload).digest()).decode()


def expected_state(before, header, fixture):
    """Apply the exact expected delta to a copy of the legacy export."""
    state = copy.deepcopy(before['app_state']['structs'])
    block = header['block']['header']
    require(int(block['height']) == int(before['initial_height']) and
            block['chain_id'] == before['chain_id'], 'wrong upgrade block')
    raw = bytes.fromhex(header['block_id']['hash'])
    require(len(raw) == 32, 'invalid upgrade header hash')
    day = int(datetime.fromisoformat(block['time'].replace('Z', '+00:00')).timestamp()) // 86400
    clock = dict(version=1, chainId=before['chain_id'], day=str(day), rules=RULES)
    # The v0.23 fixture has no IBC exports. Migration must create no usage
    # records, and the new repeated field must still be present in the export.
    state.update(productionClock=clock, productionVersion=1, productionOwners=[],
                 providerRecoveries=[], ibcAlphaWindows=[])
    # Each healthy legacy guild gets a disconnected depot and an empty vault.
    # The native fixture has no pre-existing conflicts in the depot namespace.
    state['skippedFleetDepotGuilds'] = []
    state['fleetDepotList'] = [
        dict(id='12-' + guild['id'].removeprefix('0-'), substationId='',
             listings=[dict(typeId=str(i), bid='0', ask='0', maximum='0', stock='0')
                       for i in range(2, 14)])
        for guild in sorted(state['guildList'], key=lambda row: row['id'])]
    state['vaultOwnerList'] = sorted(state['vaultOwnerList'] + [d['id'] for d in state['fleetDepotList']])
    for key, field in (('permissionList', 'permissionId'), ('guildRankPermissionList', 'objectId')):
        state[key] = [row for row in state[key] if not row[field].startswith(('5-', '12-'))]
    # Compute the exact v0.23 ledger at each original checkpoint. No
    # service from the pending upgrade block belongs to this balance.
    checkpoints = {r['attributeId']: int(r['value']) for r in state['gridList']}
    scale = 10**18
    for provider in state['providerList']:
        checkpoint = checkpoints.get('14-' + provider['id'], 0)
        reserved = 0
        for agreement in state.get('agreementList', []):
            if agreement['providerId'] != provider['id']:
                continue
            start, end = int(agreement['startBlock']), int(agreement['endBlock'])
            require(start <= checkpoint <= int(block['height']) < end, 'invalid agreement clock')
            penalty = provider['providerCancellationPenalty'].split('.')
            fraction = int(penalty[0]) * scale + int(penalty[1].ljust(18, '0'))
            price = int(provider['rate']['amount']) * int(agreement['capacity'])
            reserved += price * ((end-checkpoint)*scale + (checkpoint-start)*fraction)
        provider.update(rateCapacity='1', closing=False, pendingEarnings='', reserveSetAside=False,
                        collateralReserve=f'{reserved//scale}.{reserved%scale:018d}' if reserved else '')
    state['params']['production'] = RULES
    owner = fixture['players']['alice']
    grid = {r['attributeId']: r for r in state['gridList']}
    require(grid['0-' + owner]['value'] == '1', 'legacy Ore missing')
    load = grid['4-' + owner]
    load['value'] = str(int(load['value']) - 1_000_000)
    status = {r['attributeId']: r for r in state['structAttributeList']}
    for kind in ('mine', 'refine'):
        flags = status['1-' + fixture[kind]]
        require(int(flags['value']) == 7, 'legacy producer not built and online')
        flags['value'] = '3'
    state['structAttributeList'] = [r for r in state['structAttributeList']
                                    if not r['attributeId'].startswith(('3-', '4-'))]
    mirrors = {r['attributeId']: int(r['value']) for r in state['planetAttributeList']}
    for prefix in ('12-', '13-', '14-', '15-'):
        require(mirrors[prefix + fixture['planet']] > 0, 'missing legacy job')
    state['planetAttributeList'] = [r for r in state['planetAttributeList']
                                    if not r['attributeId'].startswith(('12-', '13-', '14-', '15-'))]
    build, raid = fixture['build_start'], fixture['raid_start']
    require(int(status['2-' + fixture['build']]['value']) == build and
            mirrors['10-' + fixture['target']] == raid and 0 < min(build, raid) and
            max(build, raid) < int(block['height']), 'fixture opening mismatch')
    for rows, key, identity, start in (
            ('structList', 'buildOpening', fixture['build'], build),
            ('planetList', 'raidOpening', fixture['target'], raid)):
        for row in state[rows]:
            row[key] = (dict(startHeight=str(start), header=base64.b64encode(raw).decode())
                        if row['id'] == identity else None)
    chain = string(before['chain_id'])
    challenges = {
        'build': challenge(b'structs/build/v1' + chain + string(fixture['players']['bob']) +
                           string(fixture['build']) + number(9) + number(build) + raw),
        'raid': challenge(b'structs/raid/v1' + chain + string(fixture['fleet']) +
                          string(fixture['target']) + number(raid) + raw),
    }
    return state, challenges


def verify_transition(before, after, blocks, header, fixture):
    expected, challenges = expected_state(before, header, fixture)
    # Replays recorded before field 53 omit the list. They still have to
    # match every expected depot, vault and event.
    new = {'skippedFleetDepotGuilds': [], **after['app_state']['structs']}
    changed = sorted(k for k in new.keys() | expected.keys() if new.get(k) != expected.get(k))
    require(expected == new, f'unexpected Structs changes {changed}')
    allowed = {'/ibc.applications.transfer.v1.MsgTransfer', '/ibc.core.channel.v1.MsgRecvPacket'}
    old_circuit = before['app_state']['circuit']
    circuit = after['app_state']['circuit']
    require(circuit['account_permissions'] == [], 'circuit operator survived upgrade')
    require(sorted(circuit['disabled_type_urls']) == sorted(allowed.intersection(old_circuit['disabled_type_urls'])),
            'unexpected circuit pauses')
    start = int(before['initial_height'])
    require(before['chain_id'] == after['chain_id'] and int(after['initial_height']) == start + 4 and
            [int(b['height']) for b in blocks] == list(range(start, start + 4)), 'wrong comparison window')
    bank = defaultdict(int, balances(before))
    seen, clocks, catalog, depots = {}, [], [], []
    for block in blocks:
        require(not block.get('txs_results'), 'unexpected transaction during upgrade')
        for event in block.get('finalize_block_events') or []:
            kind = event['type']
            if kind in ('coin_spent', 'coin_received'):
                data = attributes(event)
                debit = kind == 'coin_spent'
                for denom, amount in coins(data['amount']).items():
                    bank[data['spender' if debit else 'receiver'], denom] += -amount if debit else amount
            elif kind == 'structs.structs.EventWork':
                data = attributes(event)
                job = json.loads(data['job'])
                category = job['category']
                require(int(block['height']) == start and category not in seen and
                        json.loads(data['action']) == 'replaced', 'unexpected work event')
                seen[category] = job['challenge']
            elif kind == 'structs.structs.EventProductionDay':
                clocks.append((int(block['height']), json.loads(attributes(event)['clock'])))
            elif kind == 'structs.structs.EventFleetDepot':
                data = attributes(event)
                depots.append((int(block['height']), json.loads(data['guildId']),
                               json.loads(data['denom']), json.loads(data['depot'])))
            elif kind == 'structs.structs.EventStructType':
                row = json.loads(attributes(event)['structType'])
                require(int(block['height']) == start and row['id'] == '1' and
                        int(row['buildDifficulty']) == 160, 'unexpected catalog change')
                catalog.append(row)
    require(seen == challenges, 'missing or incorrect replacement challenges')
    guilds = sorted(g['id'] for g in expected['guildList'])
    require(depots == [(start, guild, 'uguild.' + guild, depot)
                       for guild, depot in zip(guilds, expected['fleetDepotList'])],
            'fleet depot migration events differ from the expected guild snapshots')
    require(clocks == [(start, new['productionClock'])], 'production clock event mismatch')
    actual = balances(after)
    require(all(bank[k] == actual.get(k, 0) for k in bank.keys() | actual.keys()), 'unexplained bank changes')
    require(staking_projection(before['app_state']) == staking_projection(after['app_state']),
            'staking position changed')
    return dict(upgrade_height=start, challenges=challenges, catalog_updates=[r['id'] for r in catalog],
                funded=verify_funded(before, after, fixture),
                released_draw=1_000_000, legacy_jobs_cleared=True, assets_reconciled=True)


def solve(runner, operation, identity, signer, seed, work):
    args = fixture_arguments(['tx', 'structs', operation + '-compute', identity, '--proof-only',
                              '--from', signer, '--keyring-backend', 'test', '--output', 'json'],
                             str(runner.home), runner.manifest['chain_id'])
    start = time.monotonic()
    solution = json.loads(subprocess.check_output([str(runner.new), *args], text=True, timeout=1200))
    duration = time.monotonic() - start
    raw = base64.b64decode(seed, validate=True)
    digest = hashlib.sha256(raw + number(solution['nonce'])).digest()
    require(solution['challenge'] == raw.hex() and solution['proof'] == digest.hex() and
            int.from_bytes(digest[:8], 'big') <= (2**64 - 1) // work, 'invalid solution')
    tx = runner.send(operation, 'structs', operation + '-complete', identity, solution['proof'],
                     solution['nonce'], signer=signer)
    events = [json.loads(attributes(event)['eventHashSuccessDetail']) for event in tx['events']
              if event['type'] == 'structs.structs.EventHashSuccess']
    require(len(events) == 1 and events[0]['objectId'] == identity and int(events[0]['work']) == work
            and int(events[0]['limit']) == (2**64 - 1) // work and events[0]['proofVersion'] == 1,
            'missing proof receipt')
    return dict(height=int(tx['height']), seconds=round(duration, 3), attempts=int(solution['nonce']) + 1,
                gas=int(tx['gas_used']))


def deny(runner, reason, *args, signer='alice'):
    try:
        runner.tx('structs', *args, signer=signer)
    except RuntimeError as error:
        if reason not in str(error):
            raise
        return
    raise ValueError('accepted invalid transaction ' + args[0])


def wait_for_reopened_chain(runner, node, minimum):
    # The old process can commit beyond minimum while exporting block results.
    # RPC may already serve that height while the restarted node is replaying
    # consensus. Require a fresh commit before sending simulated transactions.
    runner.wait_height(runner.new, node, minimum)
    observed = runner.height(runner.new)
    runner.wait_height(runner.new, node, observed + 1)


def verify_close(fixture, signer, tx, collateral, remaining):
    row = fixture['funded'][signer]
    height = int(tx['height'])
    unused = 3 * int(row['capacity']) * (int(row['endBlock']) - height)
    require(unused > 0, 'agreement expired before settlement')
    refund = unused - (unused + 3) // 4
    # Reprice only the surviving agreement at the new checkpoint. Its full
    # unused service and half of elapsed service must remain backed.
    halves = 0
    if remaining:
        start, end = int(remaining['startBlock']), int(remaining['endBlock'])
        require(start < height < end, 'surviving agreement is not active')
        halves = 3 * int(remaining['capacity']) * (2 * (end - height) + height - start)
    reserve = f'{halves // 2}.{(halves % 2) * 10**17 * 5:018d}' if halves else ''
    held = (halves + 1) // 2
    revenue = collateral - held - refund
    payouts = defaultdict(int)
    ledgers, deleted = [], []
    for event in tx['events']:
        if event['type'] == 'transfer':
            data = attributes(event)
            if data['sender'] == fixture['collateral']:
                for denom, amount in coins(data['amount']).items():
                    payouts[data['recipient'], denom] += amount
        elif event['type'] == 'structs.structs.EventProviderLedger':
            data = attributes(event)
            ledgers.append(tuple(json.loads(data[k]) for k in
                                 ('providerId', 'collateralReserve', 'pendingEarnings', 'reserveSetAside')))
        elif event['type'] == 'structs.structs.EventDelete':
            deleted.append(json.loads(attributes(event)['objectId']))
    require(ledgers == [(row['providerId'], reserve, '', False)], 'incorrect settlement ledger')
    require(deleted.count(row['id']) == deleted.count(row['allocationId']) == 1, 'missing agreement teardown')
    require(payouts == {(fixture['vaults'][signer], 'ualpha'): refund, (fixture['earnings'], 'ualpha'): revenue},
            'incorrect agreement settlement transfers')
    return dict(id=row['id'], height=height, refund=refund, revenue=revenue, collateral=held, reserve=reserve)


def verify_settled(document, fixture, funded, settlements):
    state = document['app_state']['structs']
    require(state.get('skippedFleetDepotGuilds', []) == [], 'expected empty skippedFleetDepotGuilds after settlement')
    provider, = state['providerList']
    grid = {r['attributeId']: int(r['value']) for r in state['gridList']}
    retired = {r['allocationId'] for r in fixture['funded'].values()}
    require(not state['agreementList'] and not any(a['id'] in retired for a in state['allocationList'])
            and grid.get('3-' + provider['id'], 0) == 0 and provider['collateralReserve'] == ''
            and provider['pendingEarnings'] == '' and provider['reserveSetAside'] is False,
            'agreement or reserve left after settlement')
    bank = balances(document)
    require(bank.get((fixture['collateral'], 'ualpha'), 0) == 0 and bank.get((fixture['earnings'], 'ualpha'))
            == funded['earnings'] + sum(s['revenue'] for s in settlements), 'unreconciled settled pools')


def continuation(runner, fixture, height, result):
    node = runner.node(runner.new, 'cold-reopen.log')
    wait_for_reopened_chain(runner, node, height + 6)
    applied = runner.cli(runner.new, 'query', 'upgrade', 'applied', 'v0.24.0')
    require(int(applied['height']) == height, 'upgrade marker missing')
    funded = result['funded']
    held = funded['collateral']
    result['settlements'] = []
    for signer, remaining in (('bob', fixture['funded']['alice']), ('alice', None)):
        tx = runner.send('close-' + signer, 'structs', 'agreement-close', fixture['funded'][signer]['id'], signer=signer)
        settlement = verify_close(fixture, signer, tx, held, remaining)
        result['settlements'].append(settlement)
        held = settlement['collateral']
    query = runner.query
    types = [query('struct-type', i)['StructType'] for i in ('1', '8')]
    result['command_range'] = int(types[0]['buildDifficulty'])
    result['artillery_charge'] = int(types[1]['primaryWeaponCharge'])
    require(result['command_range'] == 160 and result['artillery_charge'] == 5,
            'wrong balance settings in the persisted catalog')
    for category, operation, key, signer, prefix in (
            ('build', 'struct-build', 'build', 'bob', fixture['build'] + 'BUILD'),
            ('raid', 'planet-raid', 'fleet', 'alice', fixture['fleet'] + '@' + fixture['target'] + 'RAID')):
        identity = fixture[key]
        job = query(category + '-work', identity)
        seed = result['challenges'][category]
        require(job['challenge'] == seed and int(job['work']) == 16 and
                int(job['startHeight']) == fixture[category + '_start'], 'migrated job mismatch')
        old = legacy_proof(prefix + job['startHeight'])
        deny(runner, 'proof_rejected', operation + '-complete', identity, *old, signer=signer)
        result[category] = solve(runner, operation, identity, signer, seed, 16)
        require(query(category + '-work', identity)['status'] == 'closed', 'job did not close')
    for kind in ('mine', 'refine'):
        identity = fixture[kind]
        v = query('production', identity)['production']
        require(not v.get('online') and not v.get('job') and not v.get('progress'), 'producer not reset')
        runner.send('activate-' + kind, 'structs', 'struct-activate', identity)
    for index, kind in enumerate(('mine', 'refine'), 1):
        identity = fixture[kind]
        snapshot = query('production', identity)
        window, v = snapshot['window'], snapshot['production']
        job = v['job']
        require(window['rules'] == RULES and job['work'] == RULES['work'] and job['step'] == 1,
                'unexpected work rules')
        block = runner.rpc('block?height=' + job['startHeight'])
        raw = bytes.fromhex(block['block_id']['hash'])
        seed = challenge(b'structs/production/v1' + string(window['chainId']) + bytes([index]) +
                         string(fixture['players']['alice']) + string(fixture['planet']) + string(identity) +
                         number(window['day']) + bytes([1]) + number(v['attempt']) + number(job['startHeight']) +
                         number(job['work']) + raw)
        require(seed == job['challenge'] and raw == base64.b64decode(job['header']), 'wrong job seed')
        result[kind] = solve(runner, 'struct-ore-' + kind, identity, 'alice', seed, int(job['work']))
        deny(runner, 'solved_today', 'struct-activate', identity)
        v = query('production', identity)['production']
        require(v['solvedToday'] and v['progress'] == 1 and not v.get('online') and not v.get('job'),
                'production credit missing')
    last = runner.height(runner.new)
    runner.stop(node)
    after = runner.export(runner.new, last, 'post-transactions.json')
    node = runner.node(runner.new, 'restart.log')
    wait_for_reopened_chain(runner, node, last + 8)
    end = runner.height(runner.new)
    runner.stop(node)
    final = runner.export(runner.new, end, 'restart.json')
    for document in (after, final):
        verify_settled(document, fixture, funded, result['settlements'])
    require(after['app_state']['structs'] == final['app_state']['structs'], 'Structs drift on restart')
    result.update(cold_reopen=True, final_height=end, restart_verified=True)
    runner.save('result.json', result)
    runner.manifest['status'] = 'native upgrade and continuation checks passed'
    runner.save('manifest.json', runner.manifest)
    print(json.dumps(result, indent=2), flush=True)
