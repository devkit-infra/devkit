package cmd

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/devkit-infra/devkit/internal/project"
	"github.com/devkit-infra/devkit/internal/workspace"
)

// projectIssuer is the token issuer shared by every service of a project.
// Resolution order:
//  1. project.auth_issuer (or project.vars.AuthIssuer) from idl/devkit.yaml / workspace devkit.yaml.
//  2. Sibling services' conf/*.yaml: if siblings rely on an environment variable
//     (e.g. "${AUTH_JWT_ISSUER:-}"), preserve "${AUTH_JWT_ISSUER:-}" so the new
//     service stays consistent with them instead of hardcoding a directory name;
//     if all detected static issuers agree, reuse that static value.
//  3. Fallback to the project directory's default module prefix.
func projectIssuer(wsDir string) string {
	if cfg, err := workspace.LoadConfig(wsDir); err == nil && cfg != nil {
		if v := strings.TrimSpace(cfg.AuthIssuer); v != "" {
			return v
		}
		if v := strings.TrimSpace(cfg.Vars["AuthIssuer"]); v != "" {
			return v
		}
	}
	if services, err := project.Services(wsDir); err == nil {
		staticSet := map[string]bool{}
		var staticVal string
		usesEnv := false
		for _, svc := range services {
			for _, env := range []string{"prod", "uat", "dev", "local"} {
				b, err := os.ReadFile(filepath.Join(svc, "conf", env+".yaml"))
				if err != nil {
					continue
				}
				var cfg struct {
					Auth struct {
						Issuer string `yaml:"issuer"`
					} `yaml:"auth"`
					Identity struct {
						Issuer string `yaml:"issuer"`
					} `yaml:"identity"`
				}
				if yaml.Unmarshal(b, &cfg) != nil {
					continue
				}
				for _, v := range []string{cfg.Auth.Issuer, cfg.Identity.Issuer} {
					v = strings.TrimSpace(v)
					if v == "" {
						continue
					}
					if strings.Contains(v, "${") {
						usesEnv = true
						continue
					}
					staticSet[v] = true
					staticVal = v
				}
			}
		}
		if len(staticSet) == 1 {
			return staticVal
		}
		if usesEnv && len(staticSet) == 0 {
			return "${AUTH_JWT_ISSUER:-}"
		}
	}
	return workspace.DefaultModulePrefix(wsDir)
}
