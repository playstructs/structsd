"""Replay confirmed Tank trades from test_chain.sh as a small downstream consumer.

Each line is one query tx response. Verify the first delivery, close the DB
and replay again to catch duplicate stock updates after a consumer restart.
"""
import json
from pathlib import Path
import sqlite3
import sys
from tempfile import TemporaryDirectory

PREFIX = "structs.structs.EventFleetDepot"


def check(value, message):
    if not value:
        raise ValueError(message)


def update_stock(db, row, delta):
    depot = row["depotId"]
    check(depot == "12-" + row["guildId"].removeprefix("0-"), "wrong depot owner")
    check(row["denom"] == "uguild." + row["guildId"], "wrong issuer")
    old = db.execute("select quantity from stock where depot=?", (depot,)).fetchone()
    before = old[0] if old else 0
    after = before + delta
    check(after >= 0 and int(row["stockBefore"]) == before and int(row["stockAfter"]) == after,
          "stock discontinuity")
    check(int(row["drawBefore"]) == 300000 * before and int(row["drawAfter"]) == 300000 * after,
          "draw discontinuity")
    db.execute("insert or replace into stock values (?,?)", (depot, after))


def apply(db, tx):
    check(int(tx.get("code", 0)) == 0 and int(tx["height"]) > 0, "uncommitted trade")
    with db:
        for ordinal, event in enumerate(tx["events"]):
            if not event["type"].startswith(PREFIX):
                continue
            name = event["type"][len(PREFIX):]
            key = "eventFleetDepot" + name + "Detail"
            details = [json.loads(a["value"]) for a in event["attributes"] if a["key"] == key]
            check(len(details) == 1, "missing or duplicate detail")
            detail = details[0]
            check(int(detail["typeId"]) == 9 and int(detail["quantity"]) == 1, "unexpected fixture")
            payload = json.dumps(detail, sort_keys=True)
            identity = (tx["txhash"], ordinal)
            old = db.execute("select action,payload from receipts where hash=? and ordinal=?", identity).fetchone()
            if old:
                check(old == (name, payload), "conflicting receipt")
                continue
            db.execute("insert into receipts values (?,?,?,?)", (*identity, name, payload))
            if name == "Import":
                source, dest = detail["source"], detail["receiver"]
                check(source["depotId"] != dest["depotId"], "self import")
                update_stock(db, source, -1)
                update_stock(db, dest, 1)
                payer, payee = dest["depotId"], source["depotId"]
            elif name == "Sabotage":
                check("payment" not in detail, "paid sabotage")
                update_stock(db, detail["stock"], -1)
                continue
            else:
                check(name in ("ShipOut", "ShipIn"), "unexpected receipt")
                source = detail["stock"]
                check(detail["depotId"] == source["depotId"], "wrong counterparty")
                sale = name == "ShipOut"
                update_stock(db, source, 1 if sale else -1)
                payer, payee = detail["playerId"], detail["depotId"]
                if sale:
                    payer, payee = payee, payer
            payment = detail["payment"]
            check((payment["payerId"], payment["payeeId"]) == (payer, payee), "payment reversed")
            check(payment["denom"] == source["denom"] and int(payment["unitPrice"]) ==
                  int(payment["total"]) == (90 if name == "ShipOut" else 110), "wrong settlement")


def replay(transactions):
    with TemporaryDirectory() as folder:
        path = Path(folder) / "replay.db"
        for _ in range(2):
            db = sqlite3.connect(path)
            try:
                db.executescript("""
                    create table if not exists receipts(hash, ordinal, action, payload, primary key(hash,ordinal));
                    create table if not exists stock(depot primary key, quantity);
                """)
                for tx in transactions:
                    apply(db, tx)
                rows = db.execute("select action,payload from receipts order by rowid").fetchall()
                check([r[0] for r in rows] == ["ShipOut", "ShipIn", "ShipOut", "Import", "Sabotage"],
                      "missing or extra trade")
                sold, bought, resold = (json.loads(r[1]) for r in rows[:3])
                check(sold["structId"] != bought["structId"] == resold["structId"], "shipment identity")
                check([int(sold["terminalStatus"]), int(bought["initialStatus"]),
                       int(resold["terminalStatus"])] == [256, 135, 384], "shipment flags")
                check(db.execute("select count(*),sum(quantity) from stock").fetchone() == (2, 0),
                      "inventory remains")
            finally:
                db.close()


if __name__ == "__main__":
    replay([json.loads(line) for line in sys.stdin])
    print("Verified five committed market receipts across two database passes")
