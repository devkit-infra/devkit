package lint

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/devkit-infra/devkit/internal/manifest"
	"github.com/devkit-infra/devkit/internal/registry"
)

const idlCIVersionRule = "idl-ci-version"

// idlCIFiles are the pipelines a new IDL repository is seeded with
// (cmd/ngs_idl_ci.go), which is also where a project that added the
// compatibility check by hand keeps it.
var idlCIFiles = []string{".github/workflows/idl-compat.yml", ".gitlab-ci.yml"}

var idlCIVersion = regexp.MustCompile(`^\s*DEVKIT_VERSION:\s*["']?(v?[0-9][0-9A-Za-z.+-]*)["']?\s*(#.*)?$`)

// checkIDLCIVersion reports an IDL pipeline that runs an older devkit than
// this service's template. The team runs one devkit version, and the services
// get it from `devkit update`; the IDL repository's pipelines are written
// once, when the repository is created, and nothing raises the version they
// name. A service that has been updated knows the newer one, so it says so;
// one that has not is silent (only an older pipeline is a finding).
func checkIDLCIVersion(idlDir string, m *manifest.Manifest) []Finding {
	want := ""
	for _, c := range m.Components {
		if v := c.Vars["DevkitVersion"]; v != "" {
			want = v
		}
	}
	if idlDir == "" || want == "" {
		return nil
	}
	var out []Finding
	for _, name := range idlCIFiles {
		data, err := os.ReadFile(filepath.Join(idlDir, filepath.FromSlash(name)))
		if err != nil || !bytes.Contains(data, []byte("--idl-base")) {
			continue // no compatibility check in this pipeline
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			have := idlCIVersion.FindStringSubmatch(line)
			if have == nil || registry.CompareVersions(have[1], want) >= 0 {
				continue
			}
			if ignoredLines(lines, i, i+1, idlCIVersionRule) {
				continue
			}
			out = append(out, Finding{
				File: "idl/" + name,
				Line: i + 1,
				Rule: idlCIVersionRule,
				Message: "the IDL repository's compatibility check runs devkit " + have[1] + ", the team's version is " + want +
					": set DEVKIT_VERSION to " + want + " in idl/" + name + " and push the IDL repository (devkit update does not write there)",
			})
		}
	}
	return out
}
