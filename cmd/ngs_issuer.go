package cmd

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/devkit-infra/devkit/internal/project"
	"github.com/devkit-infra/devkit/internal/workspace"
)

// issuerFromEnv is what a service's conf says when the deployment names the
// issuer: kit-common reads AUTH_JWT_ISSUER and refuses to start without one.
const issuerFromEnv = "${AUTH_JWT_ISSUER:-}"

// projectIssuer is the token issuer shared by every service of a project,
// and a note for the developer when it could not be told.
// Resolution order:
//  1. project.auth_issuer (or project.vars.AuthIssuer) from idl/devkit.yaml / workspace devkit.yaml.
//  2. Sibling services' conf/*.yaml: one static issuer that all of them agree
//     on is reused; an issuer that comes from the environment
//     ("${AUTH_JWT_ISSUER:-}") is kept as that.
//  3. A project whose services say nothing about authentication: the project
//     directory's default module prefix.
//
// What it does not do is guess between 2 and 3. Siblings that have
// authentication on and name no issuer ran on kit-common's former default
// (up to v0.85.0), and siblings that name different issuers disagree: a new
// service that took the directory name there would refuse every token the
// project's authentication service issues, and nothing would say why. Such a
// service gets the environment form, which does not start until somebody has
// decided, and the note says where to decide it.
func projectIssuer(wsDir string) (issuer, note string) {
	if cfg, err := workspace.LoadConfig(wsDir); err == nil && cfg != nil {
		if v := strings.TrimSpace(cfg.AuthIssuer); v != "" {
			return v, ""
		}
		if v := strings.TrimSpace(cfg.Vars["AuthIssuer"]); v != "" {
			return v, ""
		}
	}
	static := map[string]bool{}
	usesEnv := false
	var unnamed []string // services with authentication on and no issuer
	if services, err := project.Services(wsDir); err == nil {
		for _, svc := range services {
			for _, env := range []string{"prod", "uat", "dev", "local"} {
				b, err := os.ReadFile(filepath.Join(svc, "conf", env+".yaml"))
				if err != nil {
					continue
				}
				var cfg struct {
					Auth struct {
						Enabled any    `yaml:"enabled"`
						Issuer  string `yaml:"issuer"`
					} `yaml:"auth"`
					Identity struct {
						Issuer string `yaml:"issuer"`
					} `yaml:"identity"`
				}
				if yaml.Unmarshal(b, &cfg) != nil {
					continue
				}
				named := false
				for _, v := range []string{cfg.Auth.Issuer, cfg.Identity.Issuer} {
					v = strings.TrimSpace(v)
					if v == "" {
						continue
					}
					named = true
					if strings.Contains(v, "${") {
						usesEnv = true
						continue
					}
					static[v] = true
				}
				if !named && confSwitchedOn(cfg.Auth.Enabled) {
					if name := filepath.Base(svc); len(unnamed) == 0 || unnamed[len(unnamed)-1] != name {
						unnamed = append(unnamed, name)
					}
				}
			}
		}
	}
	const decide = "set project.auth_issuer in idl/devkit.yaml (or auth.issuer in the service's conf/*.yaml) to the issuer the project's tokens carry"
	switch {
	case len(static) > 1:
		var names []string
		for v := range static {
			names = append(names, v)
		}
		sort.Strings(names)
		return issuerFromEnv, "the services of this project name different issuers (" + strings.Join(names, ", ") + "); the new service reads AUTH_JWT_ISSUER and does not start without it: " + decide
	case len(static) == 1 && len(unnamed) == 0:
		for v := range static {
			return v, ""
		}
	case len(unnamed) > 0:
		return issuerFromEnv, strings.Join(unnamed, ", ") + ": authentication is on and no issuer is named (kit-common up to v0.85.0 filled one in, v0.86.0 refuses to start without); the new service reads AUTH_JWT_ISSUER and does not start without it either: " + decide
	case usesEnv:
		return issuerFromEnv, ""
	}
	return workspace.DefaultModulePrefix(wsDir), ""
}

// confSwitchedOn reports whether a conf value switches something on: true, or
// an environment variable whose default is true.
func confSwitchedOn(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		x = strings.ToLower(strings.TrimSpace(x))
		return x == "true" || strings.HasSuffix(x, ":-true}")
	}
	return false
}
