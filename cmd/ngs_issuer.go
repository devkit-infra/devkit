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
// An issuer already written in a sibling service wins, so a new service joins
// an existing project (also one that kept its previous issuer during an
// upgrade); otherwise it is derived from the project directory's name.
func projectIssuer(wsDir string) string {
	if services, err := project.Services(wsDir); err == nil {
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
					if strings.TrimSpace(v) != "" && !strings.Contains(v, "${") {
						return v
					}
				}
			}
		}
	}
	return workspace.DefaultModulePrefix(wsDir)
}
