"""Matched 90-day balance experiment. Python 3.11+, standard library only."""
import argparse
import csv
import io
import json
import math
import random
import zipfile
from bisect import bisect_left
from collections import Counter, defaultdict
from functools import cache
from itertools import product
from pathlib import Path

OPENING = 31
SHIPS = (1, 2, 6, 8, 9, 11)
NAMES = ('Command Ship', 'Battleship', 'Stealth Bomber', 'Mobile Artillery', 'Tank', 'Cruiser')
POLICIES = list(product((70, 75, 100), (160, 200), ((1, 5), (1, 9), (1.8, 5))))


@cache
def ages(r):
    # Integer inverse of the consensus curve. Repeated ages skip tiers.
    out = []
    for bits in range(OPENING, 3, -1):
        threshold = r ** (256 - bits)
        lo, hi = 1, r
        while lo + 1 < hi:
            mid = (lo + hi) // 2
            if mid ** 252 >= threshold:
                hi = mid
            else:
                lo = mid
        out.append(hi)
    return out


@cache
def cdf(r, mh, seconds, notice):
    gates = ages(r)
    blocks = []
    probabilities = []
    # At height h the current threshold applies to ALL previous hashes.
    # Monotone targets allow one paired uniform to sample the crossing.
    for h in range(gates[0], r + 2):
        bits = OPENING + 1 - bisect_left(gates, h + 1)
        count = int(mh * 1e6 * max(0, h * seconds - notice))
        probabilities.append(-math.expm1(count * math.log1p(-2.0 ** -bits)))
        blocks.append(h)
        if probabilities[-1] == 1:
            break
    assert probabilities[-1] == 1
    return probabilities, blocks


def solve(r, mh, seconds, uniform, notice=0):
    probs, blocks = cdf(r, mh, seconds, notice)
    return blocks[bisect_left(probs, uniform)]


def effective(shield, percent):
    band = min(shield - 25, 200)
    return shield - band + band * percent // 100


@cache
def layout(shield, watts):
    # Prefer an exact match, then the closest affordable online subset
    # (the measured draw includes structures under construction).
    options = []
    for g, j, b, c in product(range(5), repeat=4):
        if g + j > 4 or 25 + 25*g + 12*j + 50*b + 13*c != shield:
            continue
        cost = 200*g + 600*j + 750*b + 600*c
        options.append((cost > watts, abs(watts-cost), b, c, g, j))
    _, _, b, c, g, j = min(options)
    return b, c, g, j


def inputs(snapshot, archive):
    data = json.loads(Path(snapshot).read_text())
    assert data['cursor']['last_height'] == 4041930
    ships = [t for t in data['types'] if int(t['id']) <= 13 and
             ((int(t['primaryWeaponAmbits']) | int(t['secondaryWeaponAmbits'])) & 4 or
              int(t['possibleAmbit']) & 4 and int(t['primaryWeaponAmbits']) & 32)]
    assert tuple(s['type'] for s in ships) == NAMES
    rows = []
    for x in data['cohorts']:
        if x['home'] and x['cmd'] and x['pri'] + x['share'] >= x['outgoing'] + x['draw']:
            rows += [(x['shield'], x['ore'], x['fleet']//1000,
                      layout(x['shield'], x['fort']//1000))] * x['n']
    assert len(rows) == 13115
    with zipfile.ZipFile(archive) as z:
        def read(name):
            return csv.DictReader(io.TextIOWrapper(z.open(name + '.csv')))
        profiles = list(read('profiles'))
        guilds = list(read('rosters'))
        guild = {g['guild']: i for i, g in enumerate(guilds)}
        stages = [i for g in guilds for i, p in enumerate(profiles)
                  for _ in range(int(g[p['profile']]))]
        assert len(stages) == 400 and stages.count(0) == 48 and stages.count(1) == 61
        calendar = defaultdict(list)
        for e in read('encounters'):
            if (e['scenario'], e['curve']) == ('scouted', '70'):
                calendar[int(e['seed']), int(e['draw'])].append(
                    (int(e['day']), guild[e['attacking_guild']], guild[e['defending_guild']], int(e['trial'])))
    assert len(calendar) == 112 and sum(map(len, calendar.values())) == 1135 * 16
    return profiles, rows, stages, calendar


def encounter(policy, ship, defense, guards, seed, rate, mode):
    pct, command, (sec, charge) = policy
    raw, _, fleet, (b, c, g, j) = defense
    rng = random.Random(seed)
    raid, cmd, gun, tie, order = [rng.random() for _ in range(5)]
    # A water Command is the default home target. Tank needs its own water Command
    # for the breach. A lone Command cannot hit the land gun from water.
    # The land sensitivity moves both Commands onto land.
    armed = fleet >= 125
    if mode == 'half_armed':
        armed = armed and seed % 2 == 0
    land = mode == 'land'
    local = ship == 1 or ship == 9 and not land
    shot = 0
    gun_down = 0
    hits = 0
    def fire(cost):
        nonlocal shot
        delay = int(rng.triangular(3, 15, 8) / sec) + 1
        if mode == 'cadence' and shot:
            delay = 5
        shot += max(cost, delay) if shot else delay

    if armed and (ship != 1 or land):
        for _ in range(2):
            fire(3 if ship in (1, 9) else charge if ship == 8 else 5)
        gun_down = shot
        hits = sum(h < shot or h == shot and tie < .5 for h in (1, 1+charge, 1+2*charge))
        if hits == 3:
            return 0, 0, 1+2*charge, 0, 0, 0, None
    split = ship == (9 if land else 11)
    for volley in range(3):
        support = local or split and volley == 1
        fire(3 if support or ship == 9 else charge if ship == 8 else 5)
    if armed and ship == 1 and not land:
        return 0, 0, min(shot, 1+charge), 0, 0, 0, None
    breach = shot
    # A local Command takes two counters. A Cruiser in water (or Tank
    # in land) cannot survive both, so switch to the supporting Command
    # for the second volley and return for the kill. One shared charge.
    remaining = 3 - hits - (2 if local else int(split))
    if remaining <= 0:
        return 0, 0, shot, 0, 0, 0, None
    restore = 5 + solve(command, 200, sec, cmd)
    end = restore
    if gun_down:
        end = min(end, max(gun_down+5+solve(305, 200, sec, gun)+1-breach,
                           5+charge) + (remaining-1)*charge)
    # Saved scores survive each reduction. Observe a destroyed layer on
    # the next block. Guns use one shared player charge pool.
    def payout():
        return solve(effective(raw, pct), rate, sec, raid, 1)
    settle = payout()
    down = lost = 0
    plan = ['B']*(b-guards) + ['T','B']*guards + ['C']*c
    if ship == 2:
        plan += ['G']*g + ['J']*j
    if ship == 1 and not land:
        plan = []  # cannon assumed on land
    hp = (2*remaining if ship == 1 else 3-2*int(split))
    for item in plan:
        hits_needed = 2 if item == 'T' and ship == 2 else 3
        while hits_needed:
            fire(3 if ship in (1, 9) else charge if ship == 8 else 5)
            age = shot - breach
            if age >= min(end, settle):
                break
            guided = ship in (1, 6, 11) or item in ('G', 'J')
            if item == 'T' or not guided or rng.random() <= (2/3)**j:
                hits_needed -= 1
            # Only planetary targets trigger the cannon. Artillery is
            # indirect. An escort loss ends stripping, not the raid clock.
            if item == 'T' and ship == 9 and hits_needed:
                hp -= 1
            if item != 'T' and ship != 8:
                hp -= c - int(item == 'C' and not hits_needed)
            if hp <= 0:
                if ship == 1:
                    end = min(end, age)
                break
        if hits_needed:
            break
        if item == 'T':
            lost += 1
        else:
            b -= int(item == 'B')
            g -= int(item == 'G')
            c -= int(item == 'C')
            j -= int(item == 'J')
            raw -= dict(B=50, C=13, G=25, J=12)[item]
            down += 1
            settle = max(age+1, payout())
        if hp <= 0:
            break
    win = settle < end or (settle == end and order < .5)
    return 1, int(win), breach + min(end, settle), raw, down, lost, (raw, 0, fleet, (b,c,g,j))


def prepare(key, events, profiles, rows, stages):
    rng = random.Random(key[0]*1000 + key[1])
    # A first planet starts empty. Other profiles sample the observed joint
    # distribution without assuming a link between wealth and hash rate.
    defense = [rng.choice(rows) for _ in stages]
    for i, stage in enumerate(stages):
        if stage == 0:
            defense[i] = (25, 0, 50, (0, 0, 0, 0))
    pilots = [[i for i in range(g*100, g*100+100) if stages[i] >= 2] for g in range(4)]
    schedule = defaultdict(list)
    for n, (day, ga, gd, trial) in enumerate(events):
        # Rotate all hulls within the matched deployment budget.
        ship = SHIPS[(n+key[1]+key[0]) % len(SHIPS)]
        pilot = rng.choice(pilots[ga])
        targets = rng.sample(range(gd*100, gd*100+100), 6)
        schedule[day].append((n, ship, pilot, targets, trial+100000*key[1]+key[0]*10000000))
    plans = []
    for day in range(1, 91):
        daily = []
        for stage in stages:
            p = profiles[stage]
            rate = float(p['production_MHs'])
            present = rng.random() < float(p['attendance'])
            a, b = rng.expovariate(rate/600), rng.expovariate(rate/600)
            daily.append((present and a <= 3600, present and b <= 3600, a+b <= 3600, rng.random()))
        plans.append((daily, schedule[day]))
    return defense, plans


def run(policy, defense, plans, stages, mode):
    pct, _, (seconds, _) = policy
    ore = [row[1] for row in defense]
    opening = sum(ore)
    stolen = [0]*400
    mine, refine, alpha, buried = [0]*400, [0]*400, [0]*400, [5]*400
    victims = set()
    count = Counter()
    net = [0]*4
    bookings = set()
    reserves = defaultdict(list)
    if mode == 'return':
        for day, (_, events) in enumerate(plans, 1):
            for event in events:
                reserves[event[2]//100, event[3][0]//100].append((day, event))
    for day, (daily, events) in enumerate(plans, 1):
        blocked = set()
        queue = [(event, None) for event in events]
        for (num, ship, pilot, candidates, seed), follow in queue:
            if follow is None and num in bookings:
                continue
            if mode == 'peace':
                break
            if mode == 'artillery':
                ship = 8
            def rank(i):
                raw, _, _, (b, _, _, _) = defense[i]
                # Scout score uses expected removable layers, never the future random draw.
                r = effective(raw - (50*min(2, b) if ship != 1 else 0), pct)
                return ore[i] / max(1, ages(r)[0])
            i = max(candidates, key=rank)
            raw, _, fleet, (b, _, _, _) = defense[i]
            guards = min(b, max(0, (fleet-125)//75), (0,0,1,2,3,3)[stages[i]])
            if mode == 'exposed':
                guards = 0
            rate = 200 if mode == 'fast' else 3
            state = defense[i]
            if follow is not None:
                i, state, guards = follow
                count['returns'] += 1
            breach, win, blocks, live, down, lost, damaged = encounter(
                policy, ship, state, guards, seed, rate, mode)
            if mode == 'return' and follow is None and not win and ore[i] and (lost or down):
                for future, visit in reserves[pilot//100, i//100]:
                    if future > day and visit[0] not in bookings:
                        bookings.add(visit[0])
                        queue.append((visit, (i, damaged, guards-lost)))
                        break
            stage = stages[i]
            count['targets'+str(stage)] += 1
            count['breach'] += breach
            count['settled'] += win
            count['blocks'] += blocks
            count['seconds'+str(stage)] += blocks*seconds
            count['exposure'+str(stage)] += ore[i]
            count['layers'] += down
            count['guards'] += lost
            count['sorties'+str(ship)] += 1
            count['breach'+str(ship)] += breach
            count['won'+str(ship)] += win
            if live == 225:
                count['end225'] += 1
                count['won225'] += win
            if daily[i][3]*86400 < blocks*seconds:
                blocked.add(i)
            if win and ore[i]:
                amount = ore[i]
                if follow is not None:
                    count['return_ore'] += amount
                if i not in victims:
                    count['victims'+str(stage)] += 1
                victims.add(i)
                count['paid'] += 1
                count['gross'] += amount
                count['repeat'] += stolen[i]
                count['loss'+str(stage)] += amount
                net[pilot//100] += amount
                net[i//100] -= amount
                ore[pilot] += amount
                stolen[pilot] += amount
                ore[i] = stolen[i] = 0
        for i, (can_mine, can_refine, both, _) in enumerate(daily):
            if not buried[i] and not refine[i]:
                buried[i] = 5
            if i in blocked:
                can_mine = can_refine = False
            if can_mine and buried[i]:
                mine[i] += 1
                if mine[i] == 3:
                    ore[i] += 1
                    count['mined'] += 1
                    buried[i] -= 1
                    mine[i] = 0
                can_refine = can_refine and both
            else:
                mine[i] = 0
            if ore[i] and can_refine:
                refine[i] += 1
                if refine[i] == 6:
                    if stolen[i] == ore[i]:
                        stolen[i] -= 1
                    ore[i] -= 1
                    refine[i] = 0
                    alpha[i] += 1
                    count['alpha'] += 1
            else:
                if refine[i] and not ore[i] and can_refine:
                    count['lost_streak'] += 1
                    count['lost_streak'+str(stages[i])] += 1
                refine[i] = 0
        if day in (8, 30, 90):
            count['first'+str(day)] = sum(a > 0 and s == 0 for a, s in zip(alpha, stages))
    if mode != 'peace':
        assert sum(count['sorties'+str(s)] for s in SHIPS) == sum(len(e) for _,e in plans)
    assert opening + count['mined'] == sum(ore) + count['alpha'] and sum(net) == 0
    count['net'] = sum(max(0, v) for v in net)
    count['victims'] = len(victims)
    count['opening'] = opening
    count['ending'] = sum(ore)
    return count


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('snapshot')
    ap.add_argument('archive')
    ap.add_argument('output', type=Path)
    args = ap.parse_args()
    profiles, rows, stages, calendars = inputs(args.snapshot, args.archive)
    totals = defaultdict(Counter)
    by_calendar = defaultdict(Counter)
    for key, events in calendars.items():
        defense, plans = prepare(key, events, profiles, rows, stages)
        for policy in POLICIES:
            modes = ['mixed']
            if policy[1] == 160 and policy[2][0] == 1 and policy[0] != 100:
                modes.extend(['fast', 'artillery', 'exposed', 'land', 'half_armed', 'return'])
                if policy[2][1] == 5:
                    modes.append('cadence')
            if policy == POLICIES[0]:
                modes.append('peace')
            for mode in modes:
                result = run(policy, defense, plans, stages, mode)
                totals[mode, policy].update(result)
                if mode == 'mixed':
                    by_calendar[key[0], policy].update(result)
    with args.output.with_name("calendars.csv").open("w", newline="") as f:
        w = csv.writer(f, lineterminator='\n')
        metrics = ['breach','settled','gross','net','loss0','loss1','first90']
        w.writerow(['seed','percent','command','seconds','charge'] + metrics)
        for (seed,(pct, cmd,(sec, charge))), counts in sorted(by_calendar.items()):
            w.writerow([seed,pct,cmd,sec,charge]+[counts[k]/16 for k in metrics])
    keys = sorted(set().union(*totals.values()))
    with args.output.open('w', newline='') as f:
        w = csv.writer(f,lineterminator='\n')
        w.writerow(['mode','percent','command','seconds','charge'] + keys)
        for (mode,(pct, cmd,(sec, charge))), counts in totals.items():
            w.writerow([mode,pct,cmd,sec,charge]+[round(counts[k]/len(calendars),4) for k in keys])


if __name__ == '__main__':
    main()
