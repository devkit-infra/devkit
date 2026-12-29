package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/devkit-infra/devkit/internal/manifest"
)

func TestProjectIssuer(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "My Shop")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := projectIssuer(ws); got != "my-shop" {
		t.Fatalf("new project issuer = %q, want my-shop", got)
	}

	svc := filepath.Join(ws, "order")
	if err := os.MkdirAll(filepath.Join(svc, "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := manifest.New(svc).Save(); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(svc, "conf", "prod.yaml")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(conf, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("auth:\n  issuer: \"${AUTH_JWT_ISSUER}\"\nidentity:\n  issuer: existing-project\n")
	if got := projectIssuer(ws); got != "existing-project" {
		t.Fatalf("existing project issuer = %q, want existing-project", got)
	}
	write("auth:\n  enabled: false\n")
	if got := projectIssuer(ws); got != "my-shop" {
		t.Fatalf("project without issuer = %q, want my-shop", got)
	}
}
