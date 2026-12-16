"""Offline guards for the disposable Hermes rehearsal. No node or keys required."""
import base64
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, patch

import run_hermes_recovery as rehearsal


class HermesRehearsalTest(unittest.TestCase):
    def test_detector_requires_each_phase_and_healthy_worker_on_both_chains(self):
        a, b = Mock(id="local-1"), Mock(id="remote-2")

        def line(host, peer, message, **fields):
            return json.dumps(dict(fields=dict(host=host.id, peer=peer.id, client_id=rehearsal.CLIENT,
                                                message=message, **fields)))

        logs = []
        for host, peer in ((a, b), (b, a)):
            for phase in ("history", "live"):
                logs.append(line(host, peer, "ibc_header_verified", trusted_height="2-9", phase=phase))
            logs.append(line(host, peer, "ibc_detector_heartbeat", retrying=False))
        with TemporaryDirectory() as tmp:
            path = Path(tmp) / "worker.log"

            def covered(records):
                path.write_text("\n".join(records))
                return rehearsal.detector_coverage(path, (a, b))

            self.assertTrue(covered(logs + ['{"partial":']))
            self.assertFalse(covered([]))
            for i in range(len(logs)):
                with self.subTest(missing=i):
                    self.assertFalse(covered(logs[:i] + logs[i+1:]))
                    self.assertFalse(covered(logs[:i] + [logs[i].replace(rehearsal.CLIENT, "other")] + logs[i+1:]))
            retry = line(a, b, "ibc_detector_heartbeat", retrying=True)
            self.assertFalse(covered(logs + [retry]))
            self.assertTrue(covered(logs + [retry, logs[2]]))
            for marker in ("ibc_detector_starting", "ibc_verification_error"):
                self.assertFalse(covered(logs + [line(a, b, marker)]))
            for marker in ("ibc_history_time_limit", "ibc_detector_backlog_full",
                           "misbehaviour checking is being disabled"):
                with self.subTest(marker=marker), self.assertRaises(RuntimeError):
                    covered(logs + [line(a, b, marker)])

    def test_peer_timestamp_precision(self):
        stamp = rehearsal.utc_parts
        self.assertEqual(stamp("2026-12-16T14:01:54.230420Z"), stamp("2026-12-16T14:01:54.23042Z"))
        self.assertEqual(stamp("2026-12-16T14:01:54Z"), stamp("2026-12-16T14:01:54.000Z"))
        self.assertNotEqual(stamp("2026-12-16T14:01:54.230420001Z"), stamp("2026-12-16T14:01:54.23042Z"))

    def test_peer_consensus_comparison(self):
        header = dict(chain_id="peer-2", height="33", time="2026-12-16T00:00:00Z",
                      next_validators_hash="EF" * 32, app_hash="AB" * 32)
        state = dict(timestamp=header["time"], next_validators_hash=header["next_validators_hash"],
                     root={"hash": base64.b64encode(bytes.fromhex(header["app_hash"])).decode()})
        rehearsal.verify_consensus(state, header)
        for key in ("time", "app_hash", "next_validators_hash"):
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                rehearsal.verify_consensus(state, dict(header, **{key: "00" * 32}))

    def test_expired_update_must_fail_for_the_right_reason(self):
        with TemporaryDirectory() as tmp, patch.object(rehearsal.subprocess, "run") as run:
            run.return_value = Mock(returncode=1, stdout='{"status":"error","result":"client is expired"}', stderr="")
            rehearsal.hermes(Path(tmp), "update", "client", expect_expired=True)
            run.return_value.stdout = '{"status":"error","result":"connection refused"}'
            with self.assertRaises(RuntimeError):
                rehearsal.hermes(Path(tmp), "update", "client", expect_expired=True)

    def test_overlay_isolation(self):
        with TemporaryDirectory() as tmp, patch.object(rehearsal, "run") as run:
            directory = Path(tmp)
            a, b = [rehearsal.Chain(directory, i, None) for i in range(2)]
            review = dict(chain_id=b.id, height="43", time="2026-12-16T01:02:03Z",
                          app_hash="01" * 32, next_validators_hash="02" * 32)
            for reviews in (None, {a.id: review}):
                out = rehearsal.build(directory, b.id, reviews).parent
                files = json.loads((out / "overlay.json").read_text())["Replace"]
                self.assertIn("-overlay", run.call_args.args)
                for path in files.values():
                    self.assertEqual(Path(path).parent, out)
                self.assertIn("int64 = 10", (out / "governance.go").read_text())
                gate = (out / "ibc_transfer.go").read_text()
                self.assertIn(f'ChainID() == "{b.id}"', gate)
                self.assertNotIn(a.id, gate)
                routes = (out / "ibc_alpha.go").read_text()
                self.assertIn(f'Host: "{a.id}"', routes)
                self.assertIn(f'Peer: "{b.id}"', routes)
                self.assertNotIn(f'Host: "{b.id}"', routes)
                self.assertIn('EscrowLimit: 32, RollingLimit: 39', routes)
                handler = out / "local_recovery.go"
                self.assertEqual(handler.exists(), bool(reviews))
                if reviews:
                    source = handler.read_text()
                    self.assertIn(f'reviewedBlock("{a.id}", "{b.id}", 2, 43,', source)
                    self.assertIn(review["app_hash"], source)
                    self.assertIn(review["next_validators_hash"], source)
                    self.assertIn(rehearsal.PLAN, source)
                    self.assertIn("ibcpolicy.RecoverClients", source)
            self.assertNotIn(rehearsal.PLAN, (rehearsal.ROOT / "app/app.go").read_text())

    def test_expiry_requires_each_stage_on_each_chain(self):
        chains = [Mock(id=key, directory=Path(".")) for key in ("a", "b")]
        with patch("builtins.print"), patch.object(rehearsal.time, "sleep"), patch.object(rehearsal, "monitor") as monitor:
            monitor.side_effect = ["healthy"] * 2 + ["warning"] * 2 + ["critical", "stalled"] * 2 + ["expired"] * 2
            rehearsal.wait_expiry(chains)
            monitor.side_effect = ["healthy"] * 2 + ["warning", "critical", "stalled", "critical", "stalled", "critical"] + ["expired"] * 2
            with self.assertRaises(RuntimeError):
                rehearsal.wait_expiry(chains)
            monitor.side_effect = ["healthy"] * 2 + ["warning"] * 2 + ["critical", "not covered"]
            with self.assertRaisesRegex(RuntimeError, "missed stopped"):
                rehearsal.wait_expiry(chains)


if __name__ == "__main__":
    unittest.main()
