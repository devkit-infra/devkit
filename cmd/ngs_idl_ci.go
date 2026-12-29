package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/devkit-infra/devkit/internal/installer"
	"github.com/devkit-infra/devkit/internal/registry"
	"github.com/devkit-infra/devkit/internal/render"
)

// emptyIDLRepo reports whether dir contains no project files and no commits.
// An empty remote repository that was just cloned counts as new.
func emptyIDLRepo(ctx context.Context, dir string) bool {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	hasGit := false
	for _, e := range entries {
		if e.Name() == ".git" {
			hasGit = true
			continue
		}
		return false
	}
	if hasGit {
		cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", "HEAD")
		cmd.Dir = dir
		if cmd.Run() == nil {
			return false
		}
		// Other branches may exist even if HEAD is unborn.
		cmd = exec.CommandContext(ctx, "git", "for-each-ref", "--count=1", "--format=%(refname)")
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "" {
			return false
		}
	}
	return true
}

// needsIDLCI reports whether dir is an unborn IDL repository (no commits or
// refs yet) that still lacks retired-fields.json—for instance after an earlier
// ngs/nas run allocated ports.yaml and then failed before writing IDL CI.
func needsIDLCI(ctx context.Context, dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, "retired-fields.json")); err == nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Dir = dir
	if cmd.Run() == nil {
		return false
	}
	cmd = exec.CommandContext(ctx, "git", "for-each-ref", "--count=1", "--format=%(refname)")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		return false
	}
	return true
}

func idlCompatDevkitVersion(template string) string {
	return strings.TrimSpace(template)
}

// writeIDLCI seeds compatibility pipelines only for a newly created IDL
// repository. Existing files, including dangling symlinks, are never replaced.
func writeIDLCI(ctx context.Context, src registry.Source, component, version, idlDir string, vars map[string]string, svcDir string, logf func(string, ...any)) error {
	compDir, err := src.Fetch(ctx, component, version)
	if err != nil {
		return err
	}
	ciDir := filepath.Join(compDir, "idl-ci")
	if _, err := os.Stat(ciDir); errors.Is(err, os.ErrNotExist) {
		return nil // older registry component
	} else if err != nil {
		return err
	}
	comp, err := registry.LoadComponent(compDir)
	if err != nil {
		return err
	}
	full, err := installer.ResolveVars(svcDir, comp, vars)
	if err != nil {
		return err
	}
	full["IDLCompatDevkitVersion"] = idlCompatDevkitVersion(full["DevkitVersion"])
	plan, err := render.BuildFrom(ciDir, full)
	if err != nil {
		return err
	}
	for _, f := range plan.Files {
		parts := strings.Split(filepath.ToSlash(f.Rel), "/")
		parent := idlDir
		for _, part := range parts[:len(parts)-1] {
			parent = filepath.Join(parent, part)
			st, err := os.Lstat(parent)
			if errors.Is(err, os.ErrNotExist) {
				if err := os.Mkdir(parent, 0o755); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%s is not a directory; refusing to write IDL CI through it", parent)
			}
		}
		dst := filepath.Join(idlDir, filepath.FromSlash(f.Rel))
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			logf("  = idl/%s (exists, left unchanged)", f.Rel)
			continue
		}
		if err != nil {
			return err
		}
		_, werr := out.Write(f.Content)
		cerr := out.Close()
		if werr != nil {
			return werr
		}
		if cerr != nil {
			return cerr
		}
		logf("  + idl/%s", f.Rel)
	}
	return nil
}
