package lint

import (
	"path/filepath"
	"strings"
	"testing"
)

// The IDL repository's pipelines name the devkit they run and are written
// once; a service whose template has moved on says so, and says what to write.
func TestIDLCIVersion(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, idl := t.TempDir(), t.TempDir()
	uidWrite(t, filepath.Join(root, ".devkit", "manifest.json"), `{"schema":1,"components":{"kitex-service":{"version":"1.0.0","vars":{"Service":"svc","DevkitVersion":"v0.42.0"}}}}`)
	pipeline := func(version string) string {
		return "jobs:\n  idl-compat:\n    steps:\n      - env:\n          DEVKIT_VERSION: " + version + "\n        run: go run github.com/devkit-infra/devkit@\"${DEVKIT_VERSION}\" lint --idl . --idl-base \"$BASE\"\n"
	}
	run := func() string {
		t.Helper()
		fs, err := Run(Options{Root: root, IDLDir: idl, Disable: []string{"idl-service", "idl-lock", "idl-deps"}})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range fs {
			if f.Rule == idlCIVersionRule {
				out = append(out, f.String())
			}
		}
		return strings.Join(out, "\n")
	}

	if got := run(); got != "" {
		t.Fatalf("an IDL repository without pipelines: %s", got)
	}
	uidWrite(t, filepath.Join(idl, ".github", "workflows", "idl-compat.yml"), pipeline("v0.41.0"))
	uidWrite(t, filepath.Join(idl, ".gitlab-ci.yml"), strings.Replace(pipeline(`"v0.9.3"`), "jobs:", "stages: [test]", 1))
	got := run()
	for _, want := range []string{
		"idl/.github/workflows/idl-compat.yml:5:", "runs devkit v0.41.0", "set DEVKIT_VERSION to v0.42.0",
		"idl/.gitlab-ci.yml:5:", "runs devkit v0.9.3",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	// The same version, a newer one (another service is ahead of this one),
	// and a line that opts out.
	uidWrite(t, filepath.Join(idl, ".github", "workflows", "idl-compat.yml"), pipeline("v0.42.0"))
	uidWrite(t, filepath.Join(idl, ".gitlab-ci.yml"), pipeline(`"v0.43.1"`))
	if got := run(); got != "" {
		t.Fatalf("pipelines at or ahead of the service: %s", got)
	}
	uidWrite(t, filepath.Join(idl, ".gitlab-ci.yml"), pipeline("v0.41.0 # devkit:lint-ignore idl-ci-version"))
	if got := run(); got != "" {
		t.Fatalf("an opted-out line: %s", got)
	}

	// A pipeline of the project's own that does not run the check is not devkit's to judge.
	uidWrite(t, filepath.Join(idl, ".gitlab-ci.yml"), "variables:\n  DEVKIT_VERSION: v0.1.0\nbuild:\n  script: [make]\n")
	if got := run(); got != "" {
		t.Fatalf("a pipeline without the compatibility check: %s", got)
	}
}
