"""Check the entire selected CLI dependency tree, including parallel older versions."""
import re
import sys
from pathlib import Path

PINS = {
    "bytes": "1.12.2",
    "crossbeam-epoch": "0.9.21",
    "h2": "0.4.21",
    "ring": "0.17.14",
    "rustls": "0.23.49",
    "rustls-webpki": "0.103.17",
    "serde_json": "1.0.157",
    "slab": "0.4.12",
    "tokio": "1.54.2",
    "tracing-subscriber": "0.3.24",
    "url": "2.5.9",
    "time": "0.3.47",
    "tendermint-rpc": "0.40.4",
}


def verify(tree):
    versions = {name: set() for name in PINS}
    for line in tree.splitlines():
        match = re.match(r"^(\S+) v(\S+)", line)
        if match and match[1] in versions:
            versions[match[1]].add(match[2])
    for name, expected in PINS.items():
        if versions[name] != {expected}:
            raise ValueError(f"{name} requires only {expected}, found {sorted(versions[name])}")


if __name__ == "__main__":
    verify(Path(sys.argv[1]).read_text())
