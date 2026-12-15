# v0.24 raid campaign rerun

**Selected for v0.24.0 on 120b** — 75% of the first 200 bonus shield points, Command Ship range 160, Mobile Artillery primary charge 5. Retain the 31-bit opening, all power draws, the five-block clearance, all other charges and all other build ranges, including Mobile Artillery at 305.

The December 10 structstestnet-111 headers at heights 4,029,714 and 4,039,714 span 17,241.689 seconds, or 1.724 seconds per block. The closest tested cadence was 1.8 seconds. At this cadence the selected settings gave 60.4 settlements and 1,437.8 gross Ore per world versus 62.2 and 1,430.5 with full shield credit and Command range 200. First-planet losses fell from 106.5 to 95.8 Ore. These are modeled means. Defense coverage is uncertain and an unguarded beginner remains exposed. If blocks approach one second for a sustained period, playtest charge 9 before changing the static charge. The one-second results below describe that sensitivity test.

## Evidence for the combination

Across 112 matched worlds per case, each four-guild world averaged 162.1 deployments over 90 days. A breach means Command fell. A settlement means the raid proof beat restoration or defeat, even when the payout was zero. Gross counts repeat theft. Net sums positive guild changes after balancing raid gains against losses.

| Bonus | Command | Block seconds | Artillery charge | Breaches | Settlements | Gross Ore | Net Ore | First-planet losses |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 100% | 200 | 1 | 5 | 29.5 | 29.4 | 186.9 | 85.7 | 99.9 |
| 70% | 160 | 1 | 9 | 64.7 | 62.2 | 1,481.8 | 453.8 | 94.5 |
| 75% | 160 | 1 | 9 | 65.2 | 62.3 | 1,433.1 | 443.8 | 96.8 |
| 100% | 160 | 1 | 9 | 66.9 | 62.7 | 1,328.5 | 445.8 | 107.0 |
| 75% | 200 | 1 | 9 | 65.4 | 64.6 | 1,713.0 | 501.8 | 96.8 |
| 75% | 160 | 1 | 5 | 26.9 | 26.8 | 178.9 | 82.4 | 88.6 |
| 75% | 160 | 1.8 | 5 | 62.5 | 60.4 | 1,437.8 | 469.8 | 95.8 |

* **Charge controls the opening.** A precharged defender can make its third attack at block 11 with charge 5 or 19 with charge 9. At one second, even giving human pilots exact five-block intervals after their first input produced only 33.7 breaches and 408.6 gross Ore in the 75% / 160 case. Charge 9 came close to the 1.8-second comparison on both breaches and receipts. The most important uncertainty is actual defense coverage. Halving precharged coverage by deployment raised breaches from 26.9 to 98.1 at charge 5, and from 65.2 to 115.3 at charge 9. Measure opening survival on live clients before adopting 9.
* **Range 160 makes the shield decision matter.** At 225 displayed shield, effective range is 165 at 70% or 175 at 75%. The respective opening ages are 96 and 101. A fast Command rebuild at range 160 opens after 5 + 93 blocks. With range 200 both raid gates open first. The shorter rebuild cut gross theft by 16.3% at 75% and charge 9.
* **Prefer 75% for fast workers.** Moving the attack worker from 3 to 200 MH/s raised gross theft from 1,482 to 1,716 at 70%. At 75% it stayed near 1,433. At 70%, fast attackers won all 183 encounters ending with 225 shield. At 75% they won zero of 219. These conditional observations depend on the targeting paths. The 75% curve reduced gross transfers in each of the seven paired calendar averages. The net effect at 3 MH/s was only 10 Ore per world. Full credit pushed more losses onto first planets. The original tradeoff remains that some advanced players could spend less power on guards and layers.
* **Repeat attacks still help.** Reserving future deployments for immediate returns against damaged positions raised gross transfers to 1,499.8 at 75% and 1,544.6 at 70%. This assumes replacements arrive before fortification repairs. Travel and replacement availability need live measurements.

## Player impact

At the recommended one-second settings, 61.8 settlements paid something. Of 1,433.1 gross Ore, 359.7 had changed hands before. Opening stock averaged 2,377.0 per world, nearly ten times the earlier uniform-212 benchmark. The December snapshot includes rare inventories up to 1,616. This makes any single campaign a poor estimate.

| Profile | Accounts | Targets | Distinct victims | Ore lost | Refinement streaks lost to empty stock |
|---|---:|---:|---:|---:|---:|
| First planet | 48 | 19.3 | 17.9 | 96.8 | 3.8 |
| Returning mobile | 61 | 22.5 | 6.5 | 162.8 | 2.4 |
| Regular browser | 59 | 27.6 | 7.9 | 232.1 | 4.1 |
| Raider | 74 | 30.7 | 8.8 | 292.0 | 4.9 |
| Cluster veteran | 79 | 31.7 | 9.3 | 329.1 | 5.5 |
| Automated | 79 | 30.4 | 8.5 | 320.4 | 5.3 |

First planets lost their full exposed inventory on every targeted visit in this deliberately undefended case. About 24.2 of 48 reached first Alpha by day 90 versus 25.0 without raids. Their assumed 60% attendance and shared hashing hour limit streaks in both cases. A higher universal shield percentage alone does little for base-only planets. Test access to early defenses before rollout.

| Attacking ship | Deployments | Breaches | Settlements |
|---|---:|---:|---:|
| Command Ship | 27.0 | 5.3 | 5.3 |
| Battleship | 27.0 | 17.5 | 16.3 |
| Stealth Bomber | 27.0 | 17.5 | 16.2 |
| Mobile Artillery | 27.0 | 15.5 | 15.1 |
| Tank | 27.0 | 4.8 | 4.8 |
| Cruiser | 27.0 | 4.6 | 4.6 |

The default water Command placement matters. Moving both Commands to land raised average breaches to 78.5. Using only Mobile Artillery produced 94.5. The Command Ship's local targeting flag allows land attacks only when operating on land. A Tank requires support against a water Command.

## Reproduce and interpret

Run from the repository root with Python 3.11+ and the two December evidence files. No node, credentials or network are needed.

```sh
python3 -B tools/raid_campaign/campaign.py \
  ../structs-coordinator/evidence/energy-balance-20261210/snapshot.json \
  /path/to/Structs-Shield-Curves-90-Days-Data.zip \
  tools/raid_campaign/results.csv
```

[Results](results.csv) contain 45 cases (5,040 worlds). [Calendar means](calendars.csv) break down the 18 principal cases. The 112 draws share seven histories. Do not treat them as 112 independent calendars. Values are means including zeros. Stage suffixes 0–5 follow the profile table. Ship suffixes are catalog IDs. Exposure sums the balances at targeting. Seconds sum modeled time blockaded. The first8, first30 and first90 columns count first-planet players reaching Alpha by each day. Every run checks deployment budgets, Ore conservation and balanced guild transfers.

* The [model](campaign.py) uses the archived scouted deployments, days, guild pairs and trial IDs with fresh matched draws. It resamples pilots, opponents, production and fights. This is a new simulation using the old calendars. The previous research archive supplies ledgers and outcomes.
* The source is structstestnet-111 at 4,041,930. Home, online Command and nonnegative power headroom select 13,115 weighted records, 4,323 holding Ore. Sample the observed shield, Ore, fortification and fleet draw together with replacement for all established profiles. First planets start empty at 25 shield. Snapshot age and exact loadouts are unknown. Infer layers from bonuses and the closest affordable draw. Treat fleet draw of at least 125 W as a precharged gun, with spare 75 W increments available for guards up to profile caps 0/0/1/2/3/3. The half-armed case removes this assumption in half of trial IDs.
* All 400 players are eligible targets. Established pilots scout six distinct opponents, ranking Ore divided by projected opening age after up to two bunker losses. Rotate the six land-capable hulls evenly. The defender focuses on an exposed Command. Human inputs use triangular 3/8/15 seconds, with charge enforced from the previous shot. The cadence case fixes subsequent inputs at five blocks. Other attacks use catalog charges. Shots remove the gun first if reachable, then Command, exposed bunkers, intervening guards and remaining reachable layers. Battleships can attack orbital layers. Use a shared charge pool, simplified counters, armor, interception, cannon fire, concurrent rebuilds and randomly ordered ties. Restore layouts between independent visits. The return case spends a future deployment against the same guild if a failed breach damaged layers or guards.
* A 200 MH/s defender hashes per concurrent rebuild. Attackers use 3 MH/s, or 200 in the fast case. Exact integer gates and the retained-best probability distribution apply to every block. Live reductions are observed on the next block. The worker gets one second of launch delay. This does not model transaction congestion, detailed signing queues, stealth play, all possible escorts, proactive defense, real travel, or sustained phone performance.
* Daily production follows the six archived attendance and speed profiles with an hour shared across extraction and refinement. Combat precedes daily settlement. A uniformly timed session overlapping the modeled blockade is skipped. Buried supply resets after five extractions when no partial refinement is pending. Refinement consumes original units before incoming stolen units. The ledger clears every stored unit on successful theft. No unit costs, bounties or inventory caps are introduced.
