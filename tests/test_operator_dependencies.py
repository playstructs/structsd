"""Negative controls for relayer dependencies and the two-validator rehearsal."""
import copy
import importlib.util
from pathlib import Path
import tempfile
import tomllib
import unittest
from unittest.mock import Mock

from run_v024_consensus import compare, configure

HERMES = Path(__file__).resolve().parents[1] / "tools/hermes"
SPEC = importlib.util.spec_from_file_location("check_dependencies", HERMES / "check_dependencies.py")
dependencies = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(dependencies)


class RelayerDependencies(unittest.TestCase):
    def setUp(self):
        packages = tomllib.loads((HERMES / "Cargo.lock").read_text())["package"]
        self.tree = "".join(f"{p['name']} v{p['version']}\n" for p in packages)

    def test_lock_and_parallel_versions(self):
        dependencies.verify(self.tree)
        for name, version in dependencies.PINS.items():
            with self.subTest(crate=name):
                dependencies.verify(self.tree + f"{name} v{version} (*)\n")
                with self.assertRaisesRegex(ValueError, name):
                    dependencies.verify(self.tree + f"{name} v0.0.1\n")
                with self.assertRaisesRegex(ValueError, name):
                    dependencies.verify(self.tree.replace(f"{name} v{version}\n", ""))
                with self.assertRaisesRegex(ValueError, name):
                    dependencies.verify(self.tree.replace(f"{name} v{version}\n", f"{name} v{version}-rc.1\n"))


class ValidatorConsensus(unittest.TestCase):
    def setUp(self):
        self.nodes = [Mock(id="local-1") for _ in range(3)]
        for n in self.nodes:
            n.http.return_value = {"block_id": {"hash": "block"}, "block": {"header": {
                "chain_id": "local-1", "height": "9", "app_hash": "app", "last_results_hash": "results",
                "time": "2026-12-16T00:00:00Z"}}}

    def test_matching_application_state_does_not_mask_different_results(self):
        self.assertEqual(compare(self.nodes, 9)["results"], "results")
        fresh = self.nodes[-1]
        good = fresh.http.return_value
        for key in good["block"]["header"]:
            with self.subTest(field=key):
                fresh.http.return_value = copy.deepcopy(good)
                fresh.http.return_value["block"]["header"][key] = "10"
                with self.assertRaises(RuntimeError):
                    compare(self.nodes, 9)
        fresh.http.return_value = copy.deepcopy(good)
        fresh.http.return_value["block_id"]["hash"] = "other"
        with self.assertRaises(RuntimeError):
            compare(self.nodes, 9)

    def test_configuration_edits_are_unique_and_atomic(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "config.toml"
            original = 'enable = false\n[a]\nport = 3\n[b]\nport = 4\n'
            path.write_text(original)
            for key in ("port", "missing"):
                with self.assertRaises(RuntimeError):
                    configure(path, enable=True, **{key: 7})
                self.assertEqual(path.read_text(), original)
            configure(path, enable=True)
            self.assertTrue(tomllib.loads(path.read_text())["enable"])
