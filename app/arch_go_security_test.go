package app_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

func TestArch_GoSecurityAndNormalizationVersions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "go.mod"))
	require.NoError(t, err)
	mod, err := modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	require.NotNil(t, mod.Go)
	require.GreaterOrEqual(t, semver.Compare("v"+mod.Go.Version, "v1.27.5"), 0,
		"release builds must include the December 2026 Go security fixes")

	for _, pin := range []struct{ file, marker string }{
		{"Makefile", "REQUIRE_GO_VERSION = " + mod.Go.Version + "\n"},
		{".github/workflows/release.yml", "go-version: '" + mod.Go.Version + "'"},
	} {
		data, err := os.ReadFile(filepath.Join(moduleRoot(t), pin.file))
		require.NoError(t, err)
		require.Contains(t, string(data), pin.marker, "keep %s in sync with go.mod", pin.file)
	}

	floors := map[string]string{
		"github.com/klauspost/compress":                         "v1.20.5",
		"github.com/go-jose/go-jose/v4":                         "v4.1.9",
		"github.com/cloudflare/circl":                           "v1.6.5",
		"golang.org/x/crypto":                                   "v0.62.0",
		"go.opentelemetry.io/otel":                              "v1.47.0",
		"google.golang.org/protobuf":                            "v1.36.12",
		"golang.org/x/net":                                      "v0.65.0",
		"google.golang.org/grpc":                                "v1.86.0",
		"github.com/hashicorp/go-getter":                        "v1.8.10",
		"github.com/ulikunitz/xz":                               "v0.5.18",
		"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream": "v1.7.8",
		"github.com/aws/aws-sdk-go-v2/service/s3":               "v1.97.3",
	}
	resolved := requireSecurityFloors(t, mod, floors)
	require.Equal(t, "v0.28.0", resolved["golang.org/x/text"],
		"normalization is consensus state: dependency bumps must not change its implementation")

	// Cosmovisor runs as its own process, with no consensus normalization constraint.
	data, err = os.ReadFile(filepath.Join(moduleRoot(t), "tools/cosmovisor/go.mod"))
	require.NoError(t, err)
	visor, err := modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	require.NotNil(t, visor.Go)
	require.Equal(t, mod.Go.Version, visor.Go.Version)
	floors["cosmossdk.io/tools/cosmovisor"] = "v1.7.3"
	floors["golang.org/x/text"] = "v0.45.0"
	for _, dep := range dependencyFloors {
		if dep.path != "github.com/cosmos/ibc-go/v10" {
			floors[dep.path] = dep.floor
		}
	}
	requireSecurityFloors(t, visor, floors)
}

func requireSecurityFloors(t *testing.T, mod *modfile.File, floors map[string]string) map[string]string {
	t.Helper()
	resolved := make(map[string]string)
	for _, req := range mod.Require {
		resolved[req.Mod.Path] = req.Mod.Version
	}
	for _, rep := range mod.Replace {
		if _, guarded := floors[rep.Old.Path]; !guarded && rep.Old.Path != "golang.org/x/text" {
			continue
		}
		if rep.Old.Version != "" && rep.Old.Version != resolved[rep.Old.Path] {
			continue
		}
		require.Equal(t, rep.Old.Path, rep.New.Path, "security checks require the upstream module")
		resolved[rep.Old.Path] = rep.New.Version
	}
	for path, floor := range floors {
		require.True(t, semver.IsValid(resolved[path]), path)
		require.GreaterOrEqual(t, semver.Compare(resolved[path], floor), 0,
			"%s must retain its security fixes", path)
	}
	return resolved
}
