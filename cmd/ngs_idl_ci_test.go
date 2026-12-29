package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devkit-infra/devkit/internal/registry"
	"gopkg.in/yaml.v3"
)

type idlCISource struct {
	registry.Source
	dir string
}

func (s idlCISource) Fetch(context.Context, string, string) (string, error) { return s.dir, nil }

func TestWriteIDLCI(t *testing.T) {
	ctx := context.Background()
	for _, component := range []string{"kitex-service", "hertz-service"} {
		comp := filepath.Join("..", "..", "devkit-registry", "components", component)
		if _, err := os.Stat(comp); err != nil {
			t.Skip("sibling devkit-registry not available")
		}
		for _, ci := range []string{"both", "github", "gitlab", "none"} {
			t.Run(component+"/"+ci, func(t *testing.T) {
				dir := t.TempDir()
				if !emptyIDLRepo(ctx, dir) {
					t.Fatal("empty directory should be new")
				}
				vars := map[string]string{"Service": "order", "Module": "example.com/shop/order", "CI": ci}
				log := func(string, ...any) {}
				if err := writeIDLCI(ctx, idlCISource{dir: comp}, component, "", dir, vars, t.TempDir(), log); err != nil {
					t.Fatal(err)
				}
				for file, want := range map[string]bool{
					".github/workflows/idl-compat.yml": ci == "both" || ci == "github",
					".gitlab-ci.yml":                   ci == "both" || ci == "gitlab",
					"retired-fields.json":              true,
				} {
					b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
					if !want {
						if !os.IsNotExist(err) {
							t.Errorf("%s should not exist: %v", file, err)
						}
						continue
					}
					if err != nil {
						t.Fatal(err)
					}
					var doc any
					if err := yaml.Unmarshal(b, &doc); err != nil {
						t.Errorf("%s: %v", file, err)
					}
					if strings.HasSuffix(file, ".yml") || strings.HasSuffix(file, ".yaml") {
						if !strings.Contains(string(b), "--idl-base") || !strings.Contains(string(b), minIDLCompatDevkit) {
							// A newer template may pin a later devkit.
							if !strings.Contains(string(b), "--idl-base") {
								t.Errorf("%s does not run the compatibility check", file)
							}
						}
					}
				}
				if emptyIDLRepo(ctx, dir) {
					t.Fatal("repository with files is existing")
				}
				target := filepath.Join(dir, "retired-fields.json")
				if err := os.WriteFile(target, []byte("custom"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := writeIDLCI(ctx, idlCISource{dir: comp}, component, "", dir, vars, t.TempDir(), log); err != nil {
					t.Fatal(err)
				}
				if b, _ := os.ReadFile(target); string(b) != "custom" {
					t.Fatalf("existing file overwritten: %s", b)
				}
			})
		}
	}
}

func TestEmptyIDLRepoAndSymlinks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if !emptyIDLRepo(ctx, dir) {
		t.Fatal("new git repository should be empty")
	}
	git("commit", "-q", "--allow-empty", "-m", "existing")
	if emptyIDLRepo(ctx, dir) {
		t.Fatal("repository with history is existing")
	}

	comp := t.TempDir()
	if err := os.WriteFile(filepath.Join(comp, "component.json"), []byte(`{"name":"kitex-service","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(comp, "idl-ci", ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(comp, "idl-ci", ".github", "ci.yml"), []byte("ci"), 0o644); err != nil {
		t.Fatal(err)
	}
	idl := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(idl, ".github")); err != nil {
		t.Fatal(err)
	}
	if err := writeIDLCI(ctx, idlCISource{dir: comp}, "kitex-service", "", idl, map[string]string{}, t.TempDir(), func(string, ...any) {}); err == nil {
		t.Fatal("writing through a symlink must fail")
	}
	if _, err := os.Stat(filepath.Join(outside, "ci.yml")); !os.IsNotExist(err) {
		t.Fatal("file written outside the IDL repository")
	}
}
