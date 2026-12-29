package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/devkit-infra/devkit/internal/lint"
	"github.com/devkit-infra/devkit/internal/project"
	"github.com/devkit-infra/devkit/internal/workspace"
)

// compatIDLDir finds the IDL checkout, including a standalone IDL repository
// checked out by CI without any services.
func compatIDLDir() (string, error) {
	if lintFlags.idl != "" {
		return lintFlags.idl, nil
	}
	if root, err := project.FindRoot("."); err == nil {
		if p := workspace.Find(root); p != "" {
			return filepath.Join(p, workspace.IDLDir), nil
		}
		return filepath.Join(filepath.Dir(root), workspace.IDLDir), nil
	}
	if idl := workspace.FindIDL("."); idl != "" {
		return idl, nil
	}
	if p := workspace.Find("."); p != "" {
		return filepath.Join(p, workspace.IDLDir), nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(filepath.Join(cwd, workspace.IDLDir)); err == nil && st.IsDir() {
		return filepath.Join(cwd, workspace.IDLDir), nil
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = cwd
	if out, err := cmd.Output(); err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	return "", fmt.Errorf("IDL repository not found: pass --idl <dir>")
}

func runIDLCompat(ctx context.Context) (int, error) {
	dir, err := compatIDLDir()
	if err != nil {
		return 0, err
	}
	findings, err := lint.CheckIDLCompat(ctx, lint.IDLCompatOptions{
		Dir: dir, Base: lintFlags.idlBase, WriteRetired: lintFlags.writeRetired,
	})
	for _, f := range findings {
		fmt.Fprintln(os.Stdout, f.String())
	}
	return len(findings), err
}
