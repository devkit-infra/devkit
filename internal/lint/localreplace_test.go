package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
