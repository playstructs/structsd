"""Run the production portions of the real shell script with offline responses."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import unittest

SOURCE = Path(__file__).with_name('test_chain.sh').read_text()
HELPERS = '\n'.join(
    re.search(rf'(?ms)^{name}\(\) \{{.*?^\}}', SOURCE).group()
    for name in ('production_config', 'production_day', 'production_wait_day', 'production_activate',
                 'production_credit', 'production_raid_jobs', '_tx_json', 'assert_eq'))
ROUNDS = SOURCE[SOURCE.index('    production_config\n    FIRST_DAY='):SOURCE.index("    # The event's legacy primaryAddress")]


def run_shell(script, **env):
    return subprocess.run(['bash', '-c', '''set -euo pipefail
FAIL_COUNT=0 PASS_COUNT=0 RED="" GREEN="" NC=""
PLAYER_2_ID=1-1 PLAYER_2_PLANET_ID=2-1 PLAYER_2_VAULT=vault CHARGE_ACTIVATE=2
MINER_STRUCT_ID=5-1 REFINERY_STRUCT_ID=5-2
PRODUCTION_DAY=20000
info() { :; }
sleep() { return 99; }
wait_for_charge() { :; }
''' + HELPERS + '\n' + script], capture_output=True, text=True, timeout=10,
                          env=dict(os.environ, **env))


class ProductionScriptTests(unittest.TestCase):
    def test_disposable_genesis_overrides_are_opt_in(self):
        runner = str(Path(__file__).with_name('run_full_lifecycle.py'))
        for flags, reason in [
            (['--production-work', '1'], 'require --fast-production'),
            (['--fast-production', '--skip-mining'], 'not allowed'),
            (['--fast-production', '--production-window-seconds', '0'], 'windowSeconds'),
            (['--fast-production', '--production-mine-steps', '256'], 'mineSteps'),
            (['--fast-production', '--production-max-change-bps', '10001'], 'unrecognized arguments'),
        ]:
            result = subprocess.run([sys.executable, '-B', runner, *flags],
                                    capture_output=True, text=True, timeout=10)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(reason, result.stderr)

    def test_schedule(self):
        harness = '''
production_day() { echo 20000; }
production_wait_day() { echo "day $1"; }
production_activate() { echo "activate $1 $2"; }
production_credit() {
    echo "credit $1 $3/$4"
    LAST_TX_OUTPUT=$(printf '{"txhash":"%064d"}' "$ROUND")
}
run_tx() { echo cancel; }
run_tx_expect_reject_matching() { echo lock; }
query() {
    case "$3" in
        production-window) echo "$CONFIG";;
        production) echo "{\\"production\\":{\\"job\\":{\\"challenge\\":\\"$OLD_CHALLENGE!\\"}}}";;
        production-by-player) echo '{"mine":{"online":true,"job":{"work":"600","challenge":"a"}},"refine":{"online":true,"job":{"work":"600","challenge":"b"}}}';;
        *) return 8;;
    esac
}
OLD_CHALLENGE=a
'''
        for mine, refine, window in ((3, 6, 86400), (2, 3, 120), (1, 1, 60), (4, 2, 3600), (1, 7, 30)):
            config = dict(window=dict(version=1, work='4096', rules=dict(work='4096',
                windowSeconds=window, mineSteps=mine, refineSteps=refine)))
            start = 20000 + (window < 3600)
            for smoke in (True, False):
                with self.subTest(mine=mine, refine=refine, smoke=smoke):
                    r = run_shell(harness + ROUNDS + '\necho "receipt $REFINE_TX_HASH"',
                                  CONFIG=json.dumps(config), PRODUCTION_SMOKE=str(smoke).lower())
                    self.assertEqual(r.returncode, 0, r.stderr)
                    expected = []
                    for day in range(1, 2 if smoke else max(mine * 2, mine + refine - 1) + 1):
                        expected.append(f'day {start + day - 1}')
                        step = (day-1) % mine + 1
                        if day <= mine * 2:
                            expected.append(f'activate 5-1 {step}')
                        if day == 1:
                            expected += ['cancel', 'activate 5-1 1']
                        if mine < day < mine + refine:
                            expected.append(f'activate 5-2 {day-mine+1}')
                        if day <= mine * 2:
                            expected.append(f'credit mine {step}/{mine}')
                        if day == 1:
                            expected.append('lock')
                            if smoke:
                                break
                        if day == mine:
                            expected.append('activate 5-2 1')
                        if mine <= day < mine + refine:
                            expected.append(f'credit refine {day-mine+1}/{refine}')
                    if not smoke:
                        expected.append(f'receipt {mine+refine-1:064d}')
                    self.assertEqual(r.stdout.splitlines(), expected)

    def test_config_rejects_unsafe_arithmetic_inputs(self):
        for field, value in [('mineSteps', 0), ('windowSeconds', '1+1'), ('refineSteps', 256),
                             ('mineSteps', 1.1), ('windowSeconds', 0)]:
            rules = dict(mineSteps=3, refineSteps=6, windowSeconds=86400)
            rules[field] = value
            result = run_shell('query() { echo "$CONFIG"; }\nproduction_config',
                               CONFIG=json.dumps(dict(window=dict(version=1, work="1", rules=rules))))
            self.assertNotEqual(result.returncode, 0, field)

    def test_chain_day_and_activation(self):
        script = '''
query() { echo "$REPLY"; }
run_tx() { [ "$4" = struct-activate ] && [ "$5" = 5-1 ]; }
production_wait_day 20000
production_activate 5-1 2
'''
        for day, work, start, ok in [('20000', '600', '5', True), ('20001', '600', '5', False),
                                     ('20000', '1', '5', False), ('20000', '600', None, False),
                                     ('bad', '600', '5', False)]:
            reply = {'window': {'day': day, 'work': '600', 'version': 1}, 'production': {
                'structId': '5-1', 'online': True, 'firstLegalHeight': '6', 'job': {'step': 2, 'day': day, 'work': work,
                'challenge': 'abc', 'startHeight': start}}}
            r = run_shell(script, REPLY=json.dumps(reply))
            self.assertEqual(r.returncode == 0, ok, r.stderr)

    def test_raid_jobs_survive_theft(self):
        script = """
query() {
    [ "$*" = 'query structs production-by-player 1-1 --height 108' ] || return 9
    echo "$REPLY"
}
production_raid_jobs 108 "$PHASE"
"""
        for phase in ('before', 'after'):
            raid = phase == 'before'
            reply = {'window': {'height': '108'}}
            for kind, rig in (('mine', '5-1'), ('refine', '5-2')):
                reply[kind] = dict(structId=rig, online=True, underRaid=raid, hasOre=raid or kind == 'mine',
                                   submissionBlocker='under_raid' if raid else ('no_ore' if kind == 'refine' else ''),
                                   job={'challenge': kind, 'startHeight': '100'})
            r = run_shell(script, REPLY=json.dumps(reply), PHASE=phase)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(json.loads(r.stdout), [reply['mine']['job'], reply['refine']['job']])
            for key, value in [('hasOre', not raid), ('job', None), ('online', False), ('submissionBlocker', '')]:
                changed = dict(reply, refine=dict(reply['refine'], **{key: value}))
                self.assertNotEqual(run_shell(script, REPLY=json.dumps(changed), PHASE=phase).returncode, 0)

    def test_committed_step_receipts(self):
        script = '''
fixture_ore=1 fixture_buried=10 fixture_alpha=0
get_balance() { echo "$fixture_alpha"; }
run_compute() {
    LAST_TX_OUTPUT=$(printf '{"txhash":"%064d"}' 1)
    fixture_ore=$ORE_AFTER fixture_buried=$BURIED_AFTER fixture_alpha=$ALPHA_AFTER
}
query() {
    case "$2" in tx) echo "$RECEIPT"; return;; esac
    case "$3" in
        production-by-player) echo "$AFTER";;
        player) printf '{"gridAttributes":{"ore":"%s"}}' "$fixture_ore";;
        planet) printf '{"gridAttributes":{"ore":"%s"}}' "$fixture_buried";;
        *) return 7;;
    esac
}
production_credit "$KIND" 5-1 "$STEP" "$LENGTH"
'''
        for kind, length in [('mine', 3), ('refine', 6)]:
            for step in (1, length):
                paid = step == length
                event = dict(action='credited', window={'day': '20000'}, creditedStep=step,
                             payout=paid, production={'structId': '5-1'})
                events = [{'type': 'structs.structs.EventHashSuccess'},
                          {'type': 'structs.structs.EventProduction',
                           'attributes': [{'key': 'production', 'value': json.dumps(event)}]}]
                payout = {'type': 'structs.structs.Event' + ('OreMine' if kind == 'mine' else 'AlphaRefine')}
                if paid:
                    events.append(payout)
                after = {'window': {'day': '20000'}, kind: {'solvedToday': True,
                         'activationBlocker': 'solved_today', 'progress': step % length}}
                env = dict(KIND=kind, STEP=str(step), LENGTH=str(length), AFTER=json.dumps(after),
                           ORE_AFTER=str(1 + paid * (1 if kind == 'mine' else -1)),
                           BURIED_AFTER=str(10 - (paid and kind == 'mine')),
                           ALPHA_AFTER=str(1000000 if paid and kind == 'refine' else 0))
                for fault in ('', 'failed', 'missing', 'extra', 'balance', 'unlocked'):
                    with self.subTest(kind=kind, step=step, fault=fault):
                        receipt = dict(code=int(fault == 'failed'), height='100', events=events)
                        if fault == 'missing':
                            receipt['events'] = events[:-1]
                        if fault == 'extra':
                            receipt['events'] = events + [payout]
                        args = dict(env, RECEIPT=json.dumps(receipt))
                        if fault == 'balance':
                            args['ORE_AFTER'] = '99'
                        if fault == 'unlocked':
                            args['AFTER'] = '{}'
                        result = run_shell(script, **args)
                        self.assertEqual(result.returncode == 0, not fault, result.stderr)
