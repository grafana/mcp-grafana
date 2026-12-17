package mcpgrafana

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVizContractVersionsMatch(t *testing.T) {
	goModFile, err := os.Open("go.mod")
	require.NoError(t, err)
	defer func() { _ = goModFile.Close() }()

	var goVersion string
	scanner := bufio.NewScanner(goModFile)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "github.com/grafana/viz-contract" {
			goVersion = fields[1]
			break
		}
	}
	require.NoError(t, scanner.Err())
	require.NotEmpty(t, goVersion, "github.com/grafana/viz-contract not found in go.mod")

	pkgJSON, err := os.ReadFile(filepath.Join("ui", "mcp-apps", "package.json"))
	require.NoError(t, err)

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	require.NoError(t, json.Unmarshal(pkgJSON, &pkg))

	npmVersion := pkg.Dependencies["@grafana/viz-contract"]
	if npmVersion == "" {
		npmVersion = pkg.DevDependencies["@grafana/viz-contract"]
	}
	require.NotEmpty(t, npmVersion, "@grafana/viz-contract not found in ui/mcp-apps/package.json")

	require.Equal(
		t,
		strings.TrimPrefix(goVersion, "v"),
		strings.TrimLeft(npmVersion, "^~v"),
		"viz-contract version mismatch: go.mod has %s, ui/mcp-apps/package.json has %s",
		goVersion,
		npmVersion,
	)
}
