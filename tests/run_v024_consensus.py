#!/usr/bin/env python3
"""Switch two equal-power local validators through Cosmovisor, then state-sync a fresh node."""
import argparse
from contextlib import ExitStack
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import tempfile

from run_export_restart import assert_no_nodes, save
from run_hermes_recovery import Chain, check, run, wait_for
from upgrade_checkpoint import file_hash, matches_daemon_version

PLAN = "v0.24.0"
PORTS = [(41656, 41657, 41901), (42656, 42657, 42901), (43656, 43657, 43901)]


def verify_armor(directory, source, target):
    # Keep the disposable key, ciphertext and passphrase out of the report.
    with tempfile.TemporaryDirectory(dir=directory) as tmp:
        def keys(binary, home, *args, password=""):
            result = subprocess.run([binary, "keys", *args, "--home", Path(tmp) / home,
                                     "--keyring-backend", "test"], input=password, timeout=40,
                                    text=True, capture_output=True, check=True)
            return result.stdout.strip() or result.stderr.strip()

        keys(source, "original", "add", "fixture", "--output", "json")
        address = keys(source, "original", "show", "fixture", "-a")
        password = secrets.token_urlsafe(32) + "\n"
        armor = keys(source, "original", "export", "fixture", password=password * 2)
        check("BEGIN TENDERMINT PRIVATE KEY" in armor, "missing armored key")
        path = Path(tmp) / "fixture.asc"
        path.write_text(armor + "\n")
        keys(target, "restored", "import", "fixture", path, password=password)
        check(keys(target, "restored", "show", "fixture", "-a") == address, "key import changed address")


def configure(path, **values):
    text = path.read_text()
    for key, value in values.items():
        text, count = re.subn(rf"(?m)^{key}\s*=.*$", f"{key} = {json.dumps(value)}", text)
        check(count == 1, f"expected exactly one {key} in {path}")
    path.write_text(text)


def compare(nodes, height):
    headers = [n.http(f"block?height={height}") for n in nodes]
    result = []
    for data in headers:
        header = data["block"]["header"]
        check(header["chain_id"] == nodes[0].id and int(header["height"]) == height, "wrong header")
        item = dict(block=data["block_id"]["hash"], app=header["app_hash"],
                    results=header["last_results_hash"], time=header["time"])
        check(all(item.values()), "incomplete header")
        result.append(item)
    check(all(x == result[0] for x in result), f"consensus mismatch at {height}: {result}")
    return result[0]


class Node(Chain):
    def __init__(self, directory, index, binary):
        self.directory, self.index, self.binary = directory, index, binary
        self.process = None
        self.id = f"structs-{directory.name}-1"
        self.home = directory / f"node{index}"
        self.p2p, self.rpc, self.grpc = PORTS[index]
        self.url = f"http://127.0.0.1:{self.rpc}"
        self.genesis = self.home / "config/genesis.json"
        self.config_path = self.home / "config/config.toml"

    def initialize(self):
        self.cli("init", self.home.name, "--chain-id", self.id)
        self.node_id = self.cli("comet", "show-node-id")
        configure(self.config_path, timeout_commit="300ms", pprof_laddr="", addr_book_strict=False,
                  allow_duplicate_ip=True)
        configure(self.home / "config/app.toml", **{"minimum-gas-prices": "0ualpha"})

    def launch(self, validators, label, visor=None):
        peers = ",".join(f"{p.node_id}@127.0.0.1:{p.p2p}" for p in validators if p is not self)
        command = [self.binary]
        env = {k: v for k, v in os.environ.items() if not k.startswith(("DAEMON_", "COSMOVISOR_", "UNSAFE_"))}
        if visor:
            command = [visor, "run"]
            env.update(DAEMON_HOME=str(self.home), DAEMON_NAME="structsd", DAEMON_ALLOW_DOWNLOAD_BINARIES="false",
                       DAEMON_DOWNLOAD_MUST_HAVE_CHECKSUM="true", DAEMON_RESTART_AFTER_UPGRADE="true",
                       DAEMON_POLL_INTERVAL="100ms", DAEMON_DATA_BACKUP_DIR=str(self.home),
                       DAEMON_GRPC_ADDRESS=f"127.0.0.1:{self.grpc}")
        command += ["start", "--home", self.home, "--pruning", "nothing", "--rpc.laddr", f"tcp://127.0.0.1:{self.rpc}",
                    "--p2p.laddr", f"tcp://127.0.0.1:{self.p2p}", "--p2p.seeds", "", "--p2p.pex=false",
                    "--p2p.persistent_peers", peers, "--api.enable=false", "--grpc-web.enable=false",
                    "--grpc.address", f"127.0.0.1:{self.grpc}", "--state-sync.snapshot-interval", "10",
                    "--state-sync.snapshot-keep-recent", "8"]
        self.log = self.home / (label + ".log")
        with self.log.open("xb") as out:
            self.process = subprocess.Popen(command, env=env, stdout=out, stderr=out, start_new_session=True)

    def ready(self, height):
        check(self.process.poll() is None, f"process ended, see {self.log}")
        try:
            return self.height() >= height
        except OSError:
            return False


def prepare(validators, old, new):
    a, b = validators
    for node in validators:
        node.initialize()
        node.address = json.loads(node.cli("keys", "add", "alice", "--keyring-backend", "test",
                                           "--output", "json"))["address"]
        a.cli("genesis", "add-genesis-account", node.address, "4000000000000ualpha")
        for folder, binary in [("genesis", old), (f"upgrades/{PLAN}", new)]:
            target = node.home / "cosmovisor" / folder / "bin/structsd"
            target.parent.mkdir(parents=True)
            shutil.copy2(binary, target)
            check(file_hash(binary) == file_hash(target), "staged daemon digest mismatch")
    doc = json.loads(a.genesis.read_text())
    state = doc["app_state"]
    state["staking"]["params"]["bond_denom"] = "ualpha"
    state["gov"]["params"].update(voting_period="12s", expedited_voting_period="6s",
                                  min_deposit=[dict(denom="ualpha", amount="10000000")],
                                  expedited_min_deposit=[dict(denom="ualpha", amount="50000000")])
    for node in validators:
        save(node.genesis, doc)
        node.cli("genesis", "gentx", "alice", "100000000ualpha", "--chain-id", node.id,
                 "--keyring-backend", "test", "--ip", "127.0.0.1", "--p2p-port", str(node.p2p))
    shutil.copytree(b.home / "config/gentx", a.home / "config/gentx", dirs_exist_ok=True)
    a.cli("genesis", "collect-gentxs")
    a.cli("genesis", "validate")
    shutil.copy2(a.genesis, b.genesis)


def rehearse(nodes, old, new, visor):
    a, b, fresh = nodes
    validators = [a, b]
    verify_armor(a.directory, old, new)
    verify_armor(a.directory, new, old)
    prepare(validators, old, new)
    for n in validators:
        n.launch(validators, "upgrade", visor)
    wait_for(lambda: all(n.ready(5) for n in validators), "start validators", 90)
    powers = [int(v["voting_power"]) for v in a.http("validators")["validators"]]
    check(len(powers) == 2 and powers[0] == powers[1] > 0, "expected two equal-power validators")
    height = a.height() + 80
    a.tx("upgrade", "software-upgrade", PLAN, "--title", "Local dependency test",
         "--summary", "Coordinate validator upgrade", "--upgrade-height", str(height),
         "--upgrade-info", "{}", "--no-validate", "--deposit", "10000000ualpha")
    for n in validators:
        n.tx("gov", "vote", "1", "yes")
    print("Waiting for coordinated upgrade at", height, flush=True)
    wait_for(lambda: all(n.ready(height + 15) for n in validators), "Cosmovisor upgrade", 150)
    for n in validators:
        n.binary = new
        current = n.home / "cosmovisor/current/bin/structsd"
        check(current.resolve() == n.home / f"cosmovisor/upgrades/{PLAN}/bin/structsd", "wrong upgrade path")
        check(file_hash(current) == file_hash(new), "wrong upgraded daemon")
        check(int(n.query("upgrade", "applied", PLAN)["height"]) == height, "unexpected applied height")
    evidence = {h: compare(validators, h) for h in range(height - 2, height + 6)}
    trust = height + 5
    fresh.initialize()
    shutil.copy2(a.genesis, fresh.genesis)
    configure(fresh.config_path, enable=True, rpc_servers=a.url + "," + b.url, trust_height=trust,
              trust_hash=evidence[trust]["block"], discovery_time="5s")
    fresh.launch(validators, "sync")
    print("Restoring snapshot into fresh non-validator", flush=True)
    wait_for(lambda: fresh.ready(height + 20) and "Snapshot restored" in fresh.log.read_text()
             and not fresh.http("status")["sync_info"]["catching_up"], "state sync", 150)
    # Require a new transaction after restore and verify the first header committing its results.
    balance = b.balance(b.address)
    receipt = a.tx("bank", "send", a.address, b.address, "17ualpha")
    after = int(receipt["height"]) + 1
    wait_for(lambda: all(n.ready(after) for n in nodes), "post-sync transaction")
    evidence[after] = compare(nodes, after)
    check(all(n.balance(b.address) == balance + 17 for n in nodes), "restored bank state mismatch")
    fresh.stop()
    configure(fresh.config_path, enable=False)
    fresh.launch(validators, "restart")
    wait_for(lambda: fresh.ready(after + 5), "restart after state sync", 90)
    evidence[after + 5] = compare(nodes, after + 5)
    check(fresh.balance(b.address) == balance + 17, "balance lost on restart")
    return dict(upgrade_height=height, powers=powers, headers=evidence, restored_and_restarted=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for flag in ("old-binary", "new-binary", "cosmovisor", "output-root"):
        parser.add_argument("--" + flag, type=Path, required=True)
    args = parser.parse_args()
    old, new, visor = [p.resolve(strict=True) for p in (args.old_binary, args.new_binary, args.cosmovisor)]
    check(matches_daemon_version(run(old, "version"), "v0.23.0") and matches_daemon_version(run(new, "version"), PLAN),
          "wrong daemon versions")
    os.umask(0o077)
    assert_no_nodes(sum(PORTS, ()))
    directory = Path(tempfile.mkdtemp(prefix="consensus-", dir=args.output_root.resolve(strict=True)))
    print("Evidence:", directory, flush=True)
    nodes = [Node(directory, i, old if i < 2 else new) for i in range(3)]
    report = dict(status="failed", old=file_hash(old), new=file_hash(new), cosmovisor=file_hash(visor))
    try:
        with ExitStack() as cleanup:
            for node in nodes:
                cleanup.callback(node.stop)
            report.update(rehearse(nodes, old, new, visor))
        report["status"] = "passed"
    finally:
        save(directory / "report.json", report)
    print("Validator upgrade, snapshot restore and restart passed", flush=True)


if __name__ == "__main__":
    def terminated(*_):
        raise SystemExit("terminated")

    signal.signal(signal.SIGTERM, terminated)
    main()
