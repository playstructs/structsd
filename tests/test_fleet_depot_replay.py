import json
from pathlib import Path
import subprocess
import unittest

from fleet_depot_replay import PREFIX, replay


def stock(index, start, end):
    return dict(depotId=f"12-{index}", guildId=f"0-{index}", denom=f"uguild.0-{index}",
                stockBefore=str(start), stockAfter=str(end), drawBefore=str(300000 * start),
                drawAfter=str(300000 * end))


def payment(payer, recipient, amount):
    return dict(payerId=payer, payeeId=recipient, denom="uguild.0-1",
                unitPrice=str(amount), total=str(amount))


def tx(index, action, **detail):
    detail.update(typeId="9", quantity="1")
    attr = dict(key="eventFleetDepot" + action + "Detail", value=json.dumps(detail))
    return dict(txhash=f"{index:064X}", height=str(index), code=0,
                events=[dict(type=PREFIX + action, attributes=[attr])])


def trades():
    def sale(index, ship, mask):
        return tx(index, "ShipOut", structId=ship, terminalStatus=mask,
                  depotId="12-1", playerId="1-2", stock=stock(1, 0, 1),
                  payment=payment("12-1", "1-2", 90))
    return [
        sale(1, "5-89", "256"),
        tx(2, "ShipIn", structId="5-90", initialStatus="135", playerId="1-2", depotId="12-1",
           stock=stock(1, 1, 0), payment=payment("1-2", "12-1", 110)),
        sale(3, "5-90", "384"),
        tx(4, "Import", source=stock(1, 1, 0), receiver=stock(2, 0, 1),
           payment=payment("12-2", "12-1", 110)),
        tx(5, "Sabotage", stock=stock(2, 1, 0)),
    ]


class FleetDepotReplayTests(unittest.TestCase):
    def test_sale_requires_one_matching_delete_and_no_casualty(self):
        sale = trades()[0]
        for value in ("256", "0"):
            record = dict(attributeId="1-5-89", value=value)
            sale["events"].append(dict(type="structs.structs.EventStructAttribute",
                                       attributes=[dict(key="structAttributeRecord", value=json.dumps(record))]))
        sale["events"].append(dict(type="structs.structs.EventHashSuccess"))
        delete = dict(type="structs.structs.EventDelete", attributes=[dict(key="objectId", value='"5-89"')])
        other = dict(type=delete["type"], attributes=[dict(key="objectId", value='"5-90"')])
        casualty = dict(type="structs.structs.EventStructDestroyed")
        script = '''
set -eu
source "$1"
LAST_TX_OUTPUT=$2 fd_a=12-1 fd_coin=uguild.0-1 fd_sales=0
run_compute() { :; }
_tx_json() { printf '%s' "$1"; }
query() { printf '%s' "$LAST_TX_OUTPUT"; }
jqr() { jq -r "$2" <<< "$1"; }
assert_eq() { test "$2" = "$3"; }
assert_object_missing() { :; }
fd_sell 5-89 256
test "$fd_sales" = 1
'''
        for extra in ([delete], [], [other], [delete, delete], [delete, casualty]):
            with self.subTest(events=extra):
                receipt = dict(sale, events=sale["events"] + extra)
                result = subprocess.run(["bash", "-c", script, "test", Path(__file__).with_name("fleet_depot.sh"),
                                         json.dumps(receipt)], capture_output=True, text=True)
                self.assertEqual(result.returncode == 0, extra == [delete], result.stderr)

    def test_consumer_restart_and_duplicate_transaction(self):
        entries = trades()
        replay(entries + entries)

    def test_distinct_events_in_one_transaction(self):
        entries = trades()
        entries[2]["events"].extend(entries.pop(3)["events"])
        replay(entries)

    def test_failed_missing_or_conflicting_receipts(self):
        entries = trades()
        with self.assertRaisesRegex(ValueError, "missing"):
            replay(entries[:-1])
        duplicate = trades()[0]
        duplicate["events"][0]["attributes"][0]["value"] = duplicate["events"][0]["attributes"][0]["value"].replace("5-89", "5-90")
        with self.assertRaisesRegex(ValueError, "conflicting"):
            replay(entries + [duplicate])
        entries[0]["code"] = 1
        with self.assertRaisesRegex(ValueError, "uncommitted"):
            replay(entries)

    def test_wrong_denom_and_false_inventory(self):
        for field, value, expected in (("payment", payment("12-2", "12-1", 1), "settlement"),
                                       ("receiver", stock(2, 1, 2), "discontinuity")):
            entries = trades()
            attribute = entries[3]["events"][0]["attributes"][0]
            attribute["value"] = json.dumps(dict(json.loads(attribute["value"]), **{field: value}))
            with self.assertRaisesRegex(ValueError, expected):
                replay(entries)
