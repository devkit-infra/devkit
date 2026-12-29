package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devkit-infra/devkit/internal/manifest"
)

func TestProjectIssuer(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "My Shop")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	want := func(issuer, note string) {
		t.Helper()
		got, gotNote := projectIssuer(ws)
		if got != issuer || !strings.Contains(gotNote, note) || (note == "") != (gotNote == "") {
			t.Fatalf("projectIssuer = %q, note %q; want %q, note containing %q", got, gotNote, issuer, note)
		}
	}
	want("my-shop", "") // a new project

	service := func(name string) func(conf string) {
		svc := filepath.Join(ws, name)
		if err := os.MkdirAll(filepath.Join(svc, "conf"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := manifest.New(svc).Save(); err != nil {
			t.Fatal(err)
		}
		return func(conf string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(svc, "conf", "prod.yaml"), []byte(conf), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	order := service("order")
	order("auth:\n  issuer: \"${AUTH_JWT_ISSUER}\"\nidentity:\n  issuer: existing-project\n")
	want("existing-project", "")
	order("auth:\n  issuer: \"${AUTH_JWT_ISSUER:-}\"\n")
	want("${AUTH_JWT_ISSUER:-}", "")
	order("auth:\n  enabled: false\n")
	want("my-shop", "") // nothing in the project authenticates

	// A sibling with authentication on and no issuer ran on kit-common's
	// former default: the directory name would be a guess, and a wrong one
	// refuses every token the project issues.
	order("auth:\n  enabled: true\n  realm: admin\n")
	want("${AUTH_JWT_ISSUER:-}", "order: authentication is on and no issuer is named")
	order("auth:\n  enabled: \"${AUTH_ENABLED:-true}\"\n")
	want("${AUTH_JWT_ISSUER:-}", "project.auth_issuer")
	// Also when another sibling does name one.
	gateway := service("gateway")
	gateway("auth:\n  enabled: true\n  issuer: shop\n")
	want("${AUTH_JWT_ISSUER:-}", "order: authentication is on and no issuer is named")
	// Siblings that disagree.
	order("auth:\n  enabled: true\n  issuer: sportsbook\n")
	want("${AUTH_JWT_ISSUER:-}", "different issuers (shop, sportsbook)")
	order("auth:\n  enabled: true\n  issuer: shop\n")
	want("shop", "")

	if err := os.MkdirAll(filepath.Join(ws, "idl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "idl", "devkit.yaml"), []byte("project:\n  auth_issuer: shared-issuer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	order("auth:\n  enabled: true\n")
	want("shared-issuer", "") // the project has decided
}
