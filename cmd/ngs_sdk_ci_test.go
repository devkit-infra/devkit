package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devkit-infra/devkit/internal/installer"
	"github.com/devkit-infra/devkit/internal/registry"
	"github.com/devkit-infra/devkit/internal/render"
	"gopkg.in/yaml.v3"
)

func TestGatewaySDKPublishingPipelines(t *testing.T) {
	compDir := filepath.Join("..", "..", "devkit-registry", "components", "hertz-service")
	if _, err := os.Stat(compDir); err != nil {
		t.Skip("sibling devkit-registry not available")
	}
	comp, err := registry.LoadComponent(compDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"", "example.com/shop"} {
		vars, err := installer.ResolveVars(t.TempDir(), comp, map[string]string{
			"Service": "gateway", "Module": "example.com/shop/gateway", "CI": "both", "GoPrivate": private,
		})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := render.Build(compDir, vars)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string][]byte{}
		for _, f := range plan.Files {
			files[f.Rel] = f.Content
		}
		parse := func(name string) map[string]any {
			t.Helper()
			b, ok := files[name]
			if !ok {
				t.Fatalf("%s was not rendered", name)
			}
			var doc map[string]any
			if err := yaml.Unmarshal(b, &doc); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return doc
		}

		gh := parse(".github/workflows/ci.yml")
		jobs, _ := gh["jobs"].(map[string]any)
		pub, _ := jobs["publish-sdk"].(map[string]any)
		if pub == nil {
			t.Fatal("GitHub publish-sdk job missing")
		}
		cond, _ := pub["if"].(string)
		for _, want := range []string{"vars.PUBLISH_SDK == 'true'", "github.event_name == 'push'", "github.ref_type == 'tag'"} {
			if !strings.Contains(cond, want) {
				t.Errorf("GitHub publish condition %q lacks %q", cond, want)
			}
		}
		if strings.Contains(cond, "||") {
			t.Errorf("GitHub publish condition allows alternatives: %q", cond)
		}
		if pub["needs"] != "build" {
			t.Errorf("GitHub publish must wait for build: %v", pub["needs"])
		}
		steps, _ := pub["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			if strings.Contains(run, "publish-sdk.mjs generate") {
				if env, ok := step["env"]; ok {
					t.Errorf("generation step should not receive credentials: %v", env)
				}
			}
		}

		gl := parse(".gitlab-ci.yml")
		job, _ := gl["publish-sdk"].(map[string]any)
		if job == nil {
			t.Fatal("GitLab publish-sdk job missing")
		}
		rules, _ := job["rules"].([]any)
		if len(rules) != 3 {
			t.Fatalf("unexpected GitLab rules: %v", rules)
		}
		for i, want := range []string{`$CI_PIPELINE_SOURCE == "merge_request_event"`, "$CI_MERGE_REQUEST_IID"} {
			r, _ := rules[i].(map[string]any)
			if r["if"] != want || r["when"] != "never" {
				t.Errorf("GitLab rule %d does not exclude merge requests: %v", i, r)
			}
		}
		last, _ := rules[2].(map[string]any)
		rule, _ := last["if"].(string)
		if !strings.Contains(rule, `$PUBLISH_SDK == "true" && $CI_COMMIT_TAG =~`) {
			t.Errorf("GitLab publish rule: %q", rule)
		}

		script, ok := files["scripts/publish-sdk.mjs"]
		if !ok {
			t.Fatal("SDK script was not rendered")
		}
		if !strings.Contains(string(script), "OPENAPI_TYPESCRIPT = '7.13.0'") {
			t.Error("SDK script does not pin openapi-typescript")
		}
		if node, err := exec.LookPath("node"); err == nil {
			p := filepath.Join(t.TempDir(), "publish-sdk.mjs")
			if err := os.WriteFile(p, script, 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(node, "--check", p).CombinedOutput(); err != nil {
				t.Errorf("rendered SDK script: %v\n%s", err, out)
			}
		}
	}
}
