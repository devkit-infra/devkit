package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devkit-infra/devkit/internal/workspace"
)

func TestCheckLocalReplace(t *testing.T) {
	dir := t.TempDir()
	// Service inside a multi-service monorepo subdirectory works cleanly.
	svcDir := filepath.Join(dir, "ser-user")
	if err := os.MkdirAll(svcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	goMod := `module github.com/acme/ser-user

go 1.26.0

replace github.com/acme/shared => ../shared
replace (
	github.com/acme/remote => github.com/acme/remote v1.2.3
	github.com/acme/abs => /tmp/local-lib
	github.com/acme/ignored => ./local-ok //devkit:lint-ignore no-local-replace
)
`
	if err := os.WriteFile(filepath.Join(svcDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}

	findings := checkLocalReplace(svcDir)
	if len(findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(findings), findings)
	}
	if findings[0].File != "go.mod" || findings[0].Line != 5 || findings[0].Rule != localReplaceRule || !strings.Contains(findings[0].Message, "../shared") {
		t.Errorf("unexpected first finding: %+v", findings[0])
	}
	if findings[1].File != "go.mod" || findings[1].Line != 8 || findings[1].Rule != localReplaceRule || !strings.Contains(findings[1].Message, "/tmp/local-lib") {
		t.Errorf("unexpected second finding: %+v", findings[1])
	}
}

// The rule is the project's to switch on (lint.no_local_replace in
// idl/devkit.yaml). A project whose lib lives next to its services builds
// through `replace <project>/lib => ../lib`; as a built-in rule it turned
// `make lint` red in every such service.
func TestLocalReplaceIsAProjectRule(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	uidWrite(t, filepath.Join(root, ".devkit", "manifest.json"), `{"schema":1,"components":{"kitex-service":{"version":"1.0.0","vars":{"Service":"svc"}}}}`)
	uidWrite(t, filepath.Join(root, "go.mod"), "module shop/svc\n\ngo 1.26.0\n\nreplace shop/lib => ../lib\n")

	fs, err := Run(Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(joinRules(fs), localReplaceRule) {
		t.Fatalf("the rule ran without being switched on: %v", fs)
	}

	fs, err = Run(Options{Root: root, NoLocalReplace: true})
	if err != nil || !strings.Contains(joinRules(fs), localReplaceRule) {
		t.Fatalf("NoLocalReplace: err=%v fs=%v", err, fs)
	}

	// From the IDL repository's devkit.yaml.
	idl := t.TempDir()
	uidWrite(t, filepath.Join(idl, "devkit.yaml"), "lint:\n  no_local_replace: true\n")
	rules, err := workspace.LoadProjectRules(idl)
	if err != nil {
		t.Fatal(err)
	}
	fs, err = Run(Options{Root: root, Rules: rules.Lint})
	if err != nil || !strings.Contains(joinRules(fs), localReplaceRule) {
		t.Fatalf("lint.no_local_replace: err=%v fs=%v", err, fs)
	}
	if rules.Lint.HasGrants() {
		t.Fatal("switching a rule on needs no signature")
	}
}
