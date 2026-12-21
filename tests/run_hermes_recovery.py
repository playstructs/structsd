#!/usr/bin/env python3
"""Run two disposable Structs validators and Hermes on loopback. See tests/README.md."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import time
from urllib.request import urlopen

from hermes_tls import verify_tls
from run_export_restart import assert_no_nodes, save, stop
from upgrade_checkpoint import file_hash

ROOT = Path(__file__).resolve().parents[1]
CLIENT = "07-tendermint-0"
CHANNEL = "channel-0"
PLAN = "local-ibc-recovery"
TRUST = 120
PORTS = [(37656, 37657, 39091), (38656, 38657, 39092)]


def check(ok, message):
    if not ok:
        raise RuntimeError(message)


def wait_for(fn, label, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = fn()
        if value:
            return value
        time.sleep(.3)
    raise TimeoutError(label)


def run(*args, timeout=40, **kwargs):
    result = subprocess.run(args, text=True, capture_output=True, timeout=timeout, **kwargs)
    if result.returncode:
        raise RuntimeError(f"{args[0]} {args[1:4]} exited {result.returncode}: {result.stderr[-1500:]}")
    return result.stdout.strip()


def build(directory, peer, reviews=None):
    # A Go overlay changes only the disposable binaries. The peer can originate
    # two fixture coins. The Structs side always enforces the release asset gate.
    label = "recovered" if reviews else "initial"
    out = directory / label
    out.mkdir()
    replace = {}

    def patch(name, old, new):
        source = ROOT / "app" / name
        text = source.read_text()
        check(text.count(old) == 1, f"review overlay for {source}")
        (out / name).write_text(text.replace(old, new))
        replace[str(source)] = str(out / name)

    patch("governance.go", "MinimumUpgradeLeadBlocks int64 = 100_000", "MinimumUpgradeLeadBlocks int64 = 10")
    # Exactly one reviewed route exists in the fixture. The reverse path may
    # return vouchers but cannot export its domestic Alpha.
    host = f"structs-{directory.name}-1"
    check(peer == f"structs-{directory.name}-2", "unexpected fixture peer")
    patch("ibc_alpha.go", "return map[alphaPath]alphaApproval{}",
          'return map[alphaPath]alphaApproval{'
          f'{{Host: {json.dumps(host)}, Channel: "channel-0"}}: '
          f'{{Connection: "connection-0", Client: "{CLIENT}", Peer: {json.dumps(peer)}, '
          'PeerChannel: "channel-0", EscrowLimit: 32, RollingLimit: 39}}')
    patch("ibc_transfer.go", 'if coin.Denom == "ualpha" {',
          f'if coin.Denom == "ualpha" || (sdk.UnwrapSDKContext(ctx).ChainID() == "{peer}" && (coin.Denom == "uosmo" || coin.Denom == "uatom")) {{')
    if reviews:
        patch("app.go", "upgradeKeepers := app.upgradeKeepers()", "upgradeKeepers := app.upgradeKeepers()\n\tapp.registerLocalRecovery()")
        extra = out / "local_recovery.go"
        extra.write_text(recovery_source(reviews))
        replace[str(ROOT / "app" / extra.name)] = str(extra)
    save(out / "overlay.json", {"Replace": replace})
    run("go", "build", "-mod=readonly", "-overlay", out / "overlay.json", "-o", out / "structsd", "./cmd/structsd",
        cwd=ROOT, timeout=600)
    return out / "structsd"


class Chain:
    def __init__(self, directory, index, binary):
        self.directory, self.index, self.binary = directory, index, binary
        self.id = f"structs-{directory.name}-{index+1}"
        self.home = directory / self.id
        self.p2p, self.rpc, self.grpc = PORTS[index]
        self.url = f"http://127.0.0.1:{self.rpc}"
        self.process = None

    def cli(self, *args):
        return run(self.binary, *args, "--home", self.home)

    def query(self, *args):
        return json.loads(self.cli("query", *args, "--node", self.url, "--output", "json"))

    def prepare(self):
        self.cli("init", "local", "--chain-id", self.id)
        for key in ("alice", "relay"):
            account = json.loads(self.cli("keys", "add", key, "--keyring-backend", "test", "--output", "json"))
            coins = "4000000000000ualpha"
            if key == "alice":
                self.address = account["address"]
                if self.index:
                    coins += ",1000000uosmo,1000000uatom"
            self.cli("genesis", "add-genesis-account", account["address"], coins)
        genesis = self.home / "config/genesis.json"
        doc = json.loads(genesis.read_text())
        state = doc["app_state"]
        state["staking"]["params"]["bond_denom"] = "ualpha"
        state["ibc"]["connection_genesis"]["params"]["max_expected_time_per_block"] = "2000000000"
        state["gov"]["params"].update(voting_period="6s", expedited_voting_period="3s",
            min_deposit=[dict(denom="ualpha", amount="10000000")],
            expedited_min_deposit=[dict(denom="ualpha", amount="50000000")])
        save(genesis, doc)
        self.cli("genesis", "gentx", "alice", "100000000ualpha", "--chain-id", self.id, "--keyring-backend", "test")
        self.cli("genesis", "collect-gentxs")
        self.cli("genesis", "validate")
        for filename, key, value in [("config.toml", "timeout_commit", "250ms"), ("config.toml", "pprof_laddr", ""),
                                     ("app.toml", "minimum-gas-prices", "0ualpha")]:
            path = self.home / "config" / filename
            text, count = re.subn(rf"(?m)^{key}\s*=.*$", f'{key} = "{value}"', path.read_text())
            check(count == 1, key)
            path.write_text(text)
        return account["mnemonic"]

    def http(self, path):
        with urlopen(self.url + "/" + path, timeout=5) as response:
            data = json.load(response)
        check("result" in data, str(data.get("error")))
        return data["result"]

    def height(self):
        status = self.http("status")
        check(status["node_info"]["network"] == self.id, "wrong local RPC")
        return int(status["sync_info"]["latest_block_height"])

    def start(self, label, after=0):
        log = self.home / f"{label}.log"
        with log.open("xb") as f:
            self.process = subprocess.Popen([self.binary, "start", "--home", self.home, "--pruning", "nothing",
                "--rpc.laddr", f"tcp://127.0.0.1:{self.rpc}", "--p2p.laddr", f"tcp://127.0.0.1:{self.p2p}",
                "--p2p.seeds", "", "--p2p.persistent_peers", "", "--p2p.pex=false",
                "--api.enable=false", "--grpc.enable=true", "--grpc.address", f"127.0.0.1:{self.grpc}",
                "--grpc-web.enable=false"], stdout=f, stderr=f, start_new_session=True)
        def ready():
            check(self.process.poll() is None, f"node exited, see {log}")
            try:
                return self.height() > after
            except OSError:
                return False
        wait_for(ready, f"start {log}")

    def stop(self):
        stop(self.process)

    def tx(self, *args, reject=None):
        cmd = [self.binary, "tx", *args, "--home", self.home, "--chain-id", self.id, "--node", self.url,
               "--from", "alice", "--keyring-backend", "test", "--gas", "3000000", "--output", "json", "-y"]
        result = subprocess.run(cmd, text=True, capture_output=True, timeout=30)
        check(result.returncode == 0, result.stderr[-900:])
        tx = json.loads(result.stdout)
        check(not int(tx.get("code", 0)), str(tx)[:500])
        def delivered():
            try:
                return self.query("tx", tx["txhash"])
            except RuntimeError as error:
                if "not found" not in str(error):
                    raise
        receipt = wait_for(delivered, tx["txhash"], 15)
        save(self.home / (tx["txhash"] + ".json"), receipt)
        if reject:
            check(int(receipt.get("code", 0)) and reject in receipt["raw_log"], f"expected {reject}: {str(receipt)[:600]}")
        else:
            check(not int(receipt.get("code", 0)), f"{args[:3]}: {receipt.get('raw_log')}")
        return receipt

    def balance(self, address, denom="ualpha"):
        coins = self.query("bank", "balances", address).get("balances", [])
        return next((int(c["amount"]) for c in coins if c["denom"] == denom), 0)

    def fund(self, address, amount):
        self.tx("bank", "send", self.address, address, str(amount) + "ualpha")

    def transfer(self, receiver, coin, owner=None, timeout=300, reject=None):
        if owner:
            return self.tx("structs", "vault-ibc-transfer", owner, CHANNEL, receiver, coin,
                           "--packet-timeout-timestamp", str(time.time_ns() + timeout * 10**9), reject=reject)
        return self.tx("ibc-transfer", "transfer", "transfer", CHANNEL, receiver, coin,
                       "--packet-timeout-timestamp", str(timeout * 10**9), reject=reject)

    def vaults(self):
        player = self.query("structs", "player", "1-1")["Player"]
        check(player["primaryAddress"] == self.address, "wrong founder")
        vault = self.query("structs", "vault", player["id"])["address"]
        self.fund(vault, 3000000)
        reactor = self.query("structs", "reactor-all")["Reactor"][0]["id"]
        self.tx("structs", "guild-create", reactor, "ibc.local", "")
        guild = self.query("structs", "player", player["id"])["Player"]["guildId"]
        treasury = self.query("structs", "vault", guild)["address"]
        self.fund(treasury, 1000000)
        return {None: self.address, player["id"]: vault, guild: treasury}

    def commitments(self):
        return self.query("ibc", "channel", "packet-commitments", "transfer", CHANNEL).get("commitments") or []

    def config(self):
        return f"""
[[chains]]
id = "{self.id}"
type = "CosmosSdk"
rpc_addr = "{self.url}"
grpc_addr = "http://127.0.0.1:{self.grpc}"
event_source = {{ mode = 'push', url = 'ws://127.0.0.1:{self.rpc}/websocket', batch_delay = '200ms' }}
rpc_timeout = "10s"
account_prefix = "structs"
key_name = "relay"
store_prefix = "ibc"
default_gas = 500000
max_gas = 5000000
gas_price = {{ price = 0.0, denom = "ualpha" }}
gas_multiplier = 1.5
clock_drift = "2s"
max_block_time = "2s"
trusting_period = "{TRUST}s"
trust_threshold = {{ numerator = "1", denominator = "3" }}
address_type = {{ derivation = "cosmos" }}
"""


def hermes(directory, *args, mnemonic=None, expect_expired=False):
    command = [directory / "hermes", "--config", directory / "config.toml", "--json", *args]
    result = subprocess.run(command, input=mnemonic, text=True, capture_output=True, timeout=120,
                            env=dict(os.environ, HOME=str(directory)), cwd=directory)
    with (directory / "hermes.log").open("a") as log:
        log.write(f"{args}\n{result.stderr}\n{result.stdout}\n")
    check(result.stdout.strip(), f"Hermes {args}: {result.stderr[-550:]}")
    response = json.loads(result.stdout.strip().splitlines()[-1])
    if expect_expired:
        check(result.returncode != 0 and response["status"] == "error" and "expired" in response["result"],
              f"expected an expired client refusal, got {response}")
        return
    check(result.returncode == 0, f"Hermes {args}: {result.stdout[-600:]} {result.stderr[-550:]}")
    check(response["status"] == "success", str(response)[:500])
    return response["result"]


def setup(directory, chains):
    (directory / "config.toml").write_text("[global]\nlog_level = 'info'\n" + "".join(c.config() for c in chains))
    for c in chains:
        mnemonic = c.prepare()
        hermes(directory, "keys", "add", "--chain", c.id, "--mnemonic-file", "/dev/stdin", mnemonic=mnemonic)
        c.start("initial")
    a, b = chains
    hermes(directory, "create", "channel", "--a-chain", a.id, "--b-chain", b.id, "--a-port", "transfer",
           "--b-port", "transfer", "--new-client-connection", "--yes")


def recovery_source(reviews):
    entries = []
    for local, h in reviews.items():
        revision = int(h["chain_id"].rsplit("-", 1)[1])
        values = [local, h["chain_id"], revision, int(h["height"]), h["time"], h["app_hash"], h["next_validators_hash"]]
        args = ", ".join(json.dumps(v) for v in values)
        entries.append(f'{json.dumps(local)}: reviewedBlock({args}),')
    template = (ROOT / "tests/fixtures/hermes_recovery.go.tmpl").read_text()
    return template.replace("// CHECKPOINTS", "\n\t\t".join(entries))


def voucher(denom):
    return "ibc/" + hashlib.sha256(f"transfer/{CHANNEL}/{denom}".encode()).hexdigest().upper()


def relay(a, b):
    events = hermes(a.directory, "clear", "packets", "--chain", a.id, "--port", "transfer", "--channel", CHANNEL)
    check(not a.commitments() and not b.commitments(), "outstanding packets after Hermes relay")
    return events


def detector_coverage(path, chains):
    # An empty log or an unpatched binary must never produce a pass.
    text = path.read_text()
    check("misbehaviour checking is being disabled" not in text, f"disabled detector in {path}")
    seen = {c.id: set() for c in chains}
    for line in text.splitlines():
        if not line.startswith("{"):
            continue
        try:
            record = json.loads(line)
        except json.JSONDecodeError:
            continue  # the daemon may still be writing the last line
        fields = record.get("fields", {})
        for c, peer in (chains, chains[::-1]):
            if (fields.get("host"), fields.get("peer"), fields.get("client_id")) != (c.id, peer.id, CLIENT):
                continue
            message = fields.get("message")
            check(message not in ("ibc_detector_backlog_full", "ibc_history_time_limit"),
                  f"incomplete detector coverage in {path}")
            if message == "ibc_detector_starting":
                seen[c.id].clear()
            elif message == "ibc_header_verified" and fields.get("trusted_height"):
                phase = fields.get("phase")
                if phase in ("live", "history"):
                    seen[c.id].add(phase)
            elif message in ("ibc_detector_heartbeat", "ibc_verification_error"):
                seen[c.id].discard("heartbeat")
                if message == "ibc_detector_heartbeat" and fields.get("retrying") is False:
                    seen[c.id].add("heartbeat")
    return all({"history", "live", "heartbeat"} <= stages for stages in seen.values())


def relay_daemon(a, b, label):
    # Exercise the Hermes supervisor and its startup scan with queued traffic.
    directory = a.directory
    check(a.commitments() or b.commitments(), "no packets for daemon")
    path = directory / f"hermes-{label}.log"
    with path.open("xb") as log:
        process = subprocess.Popen([directory / "hermes", "--config", directory / "config.toml",
                                    "--json", "start", "--full-scan"], cwd=directory,
                                   env=dict(os.environ, HOME=str(directory), RUST_LOG="ibc_relayer=info"),
                                   start_new_session=True,
                                   stdout=log, stderr=log)
    try:
        def drained():
            check(process.poll() is None, f"Hermes exited, see {path}")
            return not a.commitments() and not b.commitments()
        wait_for(drained, f"daemon did not clear packets, see {path}", 40)
        def covered():
            check(process.poll() is None, f"Hermes exited, see {path}")
            if not detector_coverage(path, (a, b)):
                return False
            return all(monitor(host, peer, path) == "healthy" for host, peer in ((a, b), (b, a)))
        wait_for(covered, f"missing historical or live verification, see {path}", 35)
    finally:
        stop(process)
    check(detector_coverage(path, (a, b)), "detector stopped early")


def verify_path(c, peer):
    end = c.query("ibc", "channel", "end", "transfer", CHANNEL)["channel"]
    check(end["state"] == "STATE_OPEN" and end["version"] == "ics20-1" and
          end["connection_hops"] == ["connection-0"] and end["counterparty"]["channel_id"] == CHANNEL, str(end))
    conn = c.query("ibc", "connection", "end", "connection-0")["connection"]
    check(conn["state"] == "STATE_OPEN" and conn["client_id"] == CLIENT, str(conn))
    state = c.query("ibc", "client", "state", CLIENT)["client_state"]
    check(state["chain_id"] == peer.id and state["trusting_period"] == f"{TRUST}s", "wrong counterparty or period")
    return int(state["latest_height"]["revision_height"])


def escrow(c, amount, denom="ualpha"):
    address = c.cli("query", "ibc-transfer", "escrow-address", "transfer", CHANNEL, "--node", c.url)
    total = c.query("ibc-transfer", "total-escrow", denom)["amount"]
    check(c.balance(address, denom) == amount == int(total["amount"]), f"{c.id} expected {amount} in {denom} escrow, got {total}")


def supply(c):
    return {coin["denom"]: int(coin["amount"]) for coin in c.query("bank", "total")["supply"]}


def test_assets(a, b, owners):
    guild = next(k for k in owners if k and k.startswith("0-"))
    guild_coin = f"uguild.{guild}"
    check(a.balance(owners[guild], guild_coin) > 0, "guild token fixture")
    for owner, denom in [(guild, guild_coin), (None, "ore"), (None, "structs"), (None, "uosmo")]:
        a.transfer(b.address, "1" + denom, owner, reject="only ualpha and IBC vouchers")
    check(not a.commitments(), "blocked send committed a packet")
    b.transfer(a.address, "1ualpha", reject="unapproved native Alpha IBC route")
    check(not b.commitments(), "unapproved peer committed an Alpha packet")
    for denom in ("uosmo", "uatom"):
        for address in owners.values():
            b.transfer(address, "19" + denom)
    relay(a, b)
    for denom in ("uosmo", "uatom"):
        escrow(b, 57, denom)
        for owner, address in owners.items():
            check(a.balance(address, voucher(denom)) == 19 and not a.balance(address, denom), "wrong foreign credit")
            a.transfer(b.address, "19" + voucher(denom), owner)
    relay(a, b)
    for denom in ("uosmo", "uatom"):
        escrow(b, 0, denom)
        check(b.balance(b.address, denom) == 1000000, "foreign round trip failed")
    for owner in owners:
        a.transfer(b.address, "7ualpha", owner)
    relay_daemon(a, b, "before")
    escrow(a, 21)
    check(b.balance(b.address, voucher("ualpha")) == 21, "missing remote Alpha")


def monitor(c, peer, detector_log=None):
    result = subprocess.run([c.directory / "ibc_monitor", "-local", c.id, "-remote", peer.id, "-client", CLIENT,
                             "-grpc", f"127.0.0.1:{c.grpc}", "-warn", "60s", "-critical", "25s",
                             "-witness-grpc", f"127.0.0.1:{peer.grpc}",
                             *(["-hermes-log", detector_log] if detector_log else [])],
                            capture_output=True, text=True, timeout=15)
    with (c.directory / "monitor.log").open("a") as f:
        f.write(result.stdout + result.stderr)
    check(result.returncode in (0, 1, 2), f"monitor unavailable: {result.stdout} {result.stderr}")
    if detector_log and result.returncode == 2:
        if "missing or stalled Hermes detector heartbeat" in result.stdout:
            return "stalled"
        return "not covered"
    if "status=Expired" in result.stdout:
        check(result.returncode == 2, "expected critical exit for expiry")
        return "expired"
    check("remaining=" in result.stdout, result.stdout)
    return ["healthy", "warning", "critical"][result.returncode]


def wait_expiry(chains):
    # Hermes is stopped. Observe the actual transition on both clients.
    stages = {c: [] for c in chains}
    def expired():
        for c, peer in (chains, chains[::-1]):
            stage = monitor(c, peer)
            if not stages[c] or stages[c][-1] != stage:
                stages[c].append(stage)
                print(c.id, stage, flush=True)
                if stage == "critical":
                    check(monitor(c, peer, c.directory / "hermes-before.log") == "stalled",
                          f"monitor missed stopped Hermes worker on {c.id}")
        if all(s[-1] == "expired" for s in stages.values()):
            return True
        time.sleep(2)
    wait_for(expired, "expire clients", TRUST + 30)
    for history in stages.values():
        check(history == ["healthy", "warning", "critical", "expired"], str(history))


def vote(c):
    gov = c.query("auth", "module-account", "gov")["account"]["value"]["address"]
    height = c.height() + 60
    path = c.home / "proposal.json"
    save(path, dict(messages=[{"@type": "/cosmos.upgrade.v1beta1.MsgSoftwareUpgrade", "authority": gov,
                               "plan": dict(name=PLAN, height=str(height), info="local")}],
                    deposit="10000000ualpha", title="Local recovery", summary="Rehearse IBC recovery", metadata=""))
    c.tx("gov", "submit-proposal", path)
    c.tx("gov", "vote", "1", "yes")
    return height


def utc_parts(value):
    # Go's RFC3339Nano trims fractional zeros. Proto JSON uses groups of
    # three digits. Keep full nanosecond precision on both sides.
    match = re.fullmatch(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z", value)
    check(match, f"malformed block time {value}")
    return match[1], (match[2] or "").ljust(9, "0")


def verify_consensus(stored, header):
    check(utc_parts(stored["timestamp"]) == utc_parts(header["time"]) and stored["next_validators_hash"] == header["next_validators_hash"]
          and base64.b64decode(stored["root"]["hash"], validate=True).hex().upper() == header["app_hash"],
          f"consensus mismatch for {header['chain_id']} at {header['height']}")


def audit_clients(chains, clients, label):
    # Hermes cannot extract headers from IBC-Go v10.7 update events. Compare
    # every retained consensus state in this small fixture to the peer directly.
    checked = {}
    for c, peer in (chains, chains[::-1]):
        checked[c.id] = {}
        for client in clients:
            response = c.query("ibc", "client", "consensus-states", client, "--limit", "100")
            rows = response["consensus_states"]
            check(rows and not response["pagination"].get("next_key"), "incomplete consensus history")
            heights = []
            for row in rows:
                height = int(row["height"]["revision_height"])
                check(int(row["height"]["revision_number"]) == peer.index + 1, "unexpected revision")
                signed = peer.http(f"commit?height={height}")["signed_header"]
                h = signed["header"]
                check(h["chain_id"] == peer.id and int(h["height"]) == height, "wrong peer header")
                verify_consensus(row["consensus_state"], h)
                heights.append(height)
            checked[c.id][client] = heights
    save(chains[0].directory / f"consensus-{label}.json", checked)
    return sum(len(rows) for side in checked.values() for rows in side.values())


def verify_recovery(c, peer, h, upgrade):
    events = c.http(f"block_results?height={upgrade}")["finalize_block_events"]
    matches = [{a["key"]: a["value"] for a in event["attributes"]} for event in events if event["type"] == "ibc_client_recovery"]
    save(c.home / "recovery-events.json", matches)
    check(len(matches) == 1, str(matches))
    event = matches[0]
    check(event["applied"] == "true" and event["local_chain_id"] == c.id and event["chain_id"] == peer.id
          and event["subject"] == CLIENT and event["substitute"] == "07-tendermint-1"
          and event["height"] == f'{peer.index+1}-{h["height"]}', str(event))
    check(verify_path(c, peer) == int(h["height"]), "wrong recovered height")
    for client in (CLIENT, event["substitute"]):
        stored = c.query("ibc", "client", "consensus-state", client, event["height"], "--prove=false")["consensus_state"]
        verify_consensus(stored, h)


def recover(chains):
    directory = chains[0].directory
    reviews = {}
    for c, peer in (chains, chains[::-1]):
        check(c.query("ibc", "client", "status", CLIENT)["status"] == "Expired", "client still live")
        signed = peer.http("commit")["signed_header"]
        header = signed["header"]
        check(header["chain_id"] == peer.id and signed["commit"]["height"] == header["height"], "unexpected checkpoint")
        reviews[c.id] = header
    save(directory / "checkpoints.json", reviews)
    binary = build(directory, chains[1].id, reviews)
    heights = {c: vote(c) for c in chains}
    for c in chains:
        path = c.home / "data/upgrade-info.json"
        wait_for(path.exists, "waiting for scheduled halt", 45)
        info = json.loads(path.read_text())
        check(info["name"] == PLAN and int(info["height"]) == heights[c], str(info))
        c.stop()
        c.binary = binary
    for c in chains:
        c.start("upgrade", heights[c])
    for c, peer in (chains, chains[::-1]):
        verify_recovery(c, peer, reviews[c.id], heights[c])
        hermes(directory, "update", "client", "--host-chain", c.id, "--client", CLIENT)
        check(verify_path(c, peer) > int(reviews[c.id]["height"]), "no client progress")
        check(monitor(c, peer) == "healthy", "did not recover")
    return {c.id: heights[c] for c in chains}


def exercise(chains):
    a, b = chains
    for c, peer in (chains, chains[::-1]):
        verify_path(c, peer)
        check(monitor(c, peer) == "healthy", "new client unhealthy")
    print("Hermes opened channel, testing asset flows", flush=True)
    owners = a.vaults()
    before = [supply(c) for c in chains]
    balances = {key: a.balance(address) for key, address in owners.items()}
    test_assets(a, b, owners)
    for key, address in owners.items():
        check(a.balance(address) == balances[key] - 7, "unexpected Alpha debit")
    checked = audit_clients(chains, [CLIENT], "before")
    print("Asset transfers verified, pausing Hermes with a packet in flight", flush=True)
    source = owners["1-1"]
    held = a.balance(source)
    a.transfer(b.address, "11ualpha", "1-1", timeout=15)
    outstanding = a.commitments()
    check(len(outstanding) == 1, "expected one outstanding packet")
    escrow(a, 32)
    a.transfer(b.address, "1ualpha", reject="Alpha channel escrow limit exceeded")
    check(a.commitments() == outstanding, "escrow rejection changed commitments")
    wait_expiry(chains)
    check(a.commitments() == outstanding and a.balance(source) == held - 11, "unexpected refund during outage")
    for c in chains:
        hermes(c.directory, "update", "client", "--host-chain", c.id, "--client", CLIENT, expect_expired=True)
    print("Building checkpoint release and voting on both chains", flush=True)
    heights = recover(chains)
    print("Recovered original clients, relaying timeout and returning Alpha", flush=True)
    check(a.commitments() == outstanding and a.balance(source) == held - 11, "upgrade changed pending packet")
    timeouts = [e["TimeoutPacket"] for e in relay(a, b) if "TimeoutPacket" in e]
    check(len(timeouts) == 1 and str(timeouts[0]["packet"]["sequence"]) == outstanding[0]["sequence"],
          f"unexpected timeout events: {timeouts}")
    check(a.balance(source) == held, "missing refund")
    escrow(a, 21)
    relay(a, b)
    check(a.balance(source) == held, "timeout refunded twice")
    a.transfer(b.address, "7ualpha")
    relay(a, b)
    escrow(a, 28)
    a.transfer(b.address, "1ualpha", "1-1", reject="Alpha rolling export limit exceeded")
    check(not a.commitments(), "timeout or restart restored gross capacity")
    check(b.balance(b.address, voucher("ualpha")) == 28, "different vouchers after recovery")
    for owner, address in owners.items():
        b.transfer(address, ("7" if owner else "14") + voucher("ualpha"))
    relay_daemon(a, b, "after")
    last = {c: c.height() for c in chains}
    for c in chains:
        c.stop()
    for c in chains:
        c.start("restart", last[c] + 2)
    for c, peer in (chains, chains[::-1]):
        verify_path(c, peer)
        check(monitor(c, peer) == "healthy" and not c.commitments(), "client or packet state after restart")
    for key, address in owners.items():
        check(a.balance(address) == balances[key], f"Alpha did not return to {key}")
    escrow(a, 0)
    a.transfer(b.address, "1ualpha", reject="Alpha rolling export limit exceeded")
    check(not a.commitments(), "returns or restart restored gross capacity")
    check(before == [supply(c) for c in chains], "supply drift")
    checked += audit_clients(chains, [CLIENT, "07-tendermint-1"], "after")
    daemon_logs = [path.read_text() for path in a.directory.glob("hermes-*.log")]
    disabled = any("misbehaviour checking is being disabled" in log for log in daemon_logs)
    check(not disabled, "Hermes disabled misbehaviour verification")
    check(len(daemon_logs) == 2, "missing Hermes logs")
    return dict(upgrades=heights, timeout_sequence=outstanding[0]["sequence"], refunded_ualpha=11,
                hermes_reported_misbehaviour_disabled=disabled, verified_history_and_live_both_chains=True,
                stalled_workers_detected_both_chains=True, consensus_records_checked=checked,
                alpha_route_and_caps_verified=True,
                final_heights={c.id: c.height() for c in chains}, supplies=before)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--hermes", default=str(ROOT / "build/hermes/hermes"), help="Patched Hermes executable")
    parser.add_argument("--output-root", type=Path, required=True)
    args = parser.parse_args()
    executable = shutil.which(args.hermes)
    if not executable:
        parser.error("Run make build-hermes or set --hermes to a compatible patched executable")
    os.umask(0o077)
    assert_no_nodes(sum(PORTS, ()))
    directory = Path(tempfile.mkdtemp(prefix="hermes-", dir=args.output_root.resolve(strict=True)))
    print("Evidence:", directory, flush=True)
    shutil.copy2(executable, directory / "hermes")
    chains = [Chain(directory, i, None) for i in range(2)]
    report = dict(status="running", commit=run("git", "rev-parse", "HEAD", cwd=ROOT),
                  runner_sha256=file_hash(Path(__file__)), hermes=run(directory / "hermes", "version"),
                  hermes_sha256=file_hash(directory / "hermes"), release_approved=False)
    status = directory / "status.json"
    save(status, report)
    try:
        binary = build(directory, chains[1].id)
        for c in chains:
            c.binary = binary
        run("go", "build", "-mod=readonly", "-o", directory / "ibc_monitor", "./tools/ibc_monitor", cwd=ROOT, timeout=600)
        setup(directory, chains)
        report["tls"] = verify_tls(*chains, CLIENT)
        report.update(exercise(chains))
        report.update(status="passed", initial_sha256=file_hash(binary), recovered_sha256=file_hash(chains[0].binary))
    except BaseException as error:
        report.update(status="failed", error=str(error))
        raise
    finally:
        try:
            chains[0].stop()
        finally:
            chains[1].stop()
        save(status, report)
    print(json.dumps(report), flush=True)


if __name__ == "__main__":
    main()
