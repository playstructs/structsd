# Structs Cosmovisor build

Build this supervisor separately from the validator daemon. An existing
Cosmovisor installation keeps its own compiler and download libraries when
it switches daemons.

```sh
make build-cosmovisor test-cosmovisor
go version -m build/cosmovisor
shasum -a 256 build/cosmovisor
```

The [operator module](go.mod) builds the upstream v1.7.3 command using Go
1.27.5 and its own checksums. It selects SDK 0.53.9 with the SDK's x/tx
0.14.0 in place of the older alpha requested by Cosmovisor. It uses
x/text 0.45.0 independently of the validator's consensus pin. Check for
go-getter 1.8.10, XZ 0.5.18 and klauspost/compress 1.20.5 in build metadata.
The command's version number alone does not distinguish this build.

The fixture test copies the upstream scripts into a private writable
directory under build/ and restores executable bits there. It exercises
the process switch and shutdown behavior without external binary downloads.
Run the [validator rehearsal](../../tests/README.md#validator-switch-and-state-sync)
using the exact binaries intended for the target platform.

For deployment, verify the separately distributed checksums of both executables
and the scheduled plan. Pre-stage the verified daemon in
`$DAEMON_HOME/cosmovisor/upgrades/v0.24.0/bin/structsd`. Set
`DAEMON_ALLOW_DOWNLOAD_BINARIES=false` and `DAEMON_DOWNLOAD_MUST_HAVE_CHECKSUM=true`.
Keep backups enabled and verify capacity and restore procedures. Review
[upstream configuration](https://docs.cosmos.network/sdk/latest/guides/upgrades/cosmovisor)
and the actual service environment. Nothing here installs a service, replaces
the operator's current binary or schedules a plan.
