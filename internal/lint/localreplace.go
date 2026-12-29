package lint

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const localReplaceRule = "no-local-replace"

// checkLocalReplace rejects go.mod replace directives that point to a local
// filesystem path (relative or absolute, or without a module version). It is
// a project rule (lint.no_local_replace in idl/devkit.yaml), not a built-in
// one: a project whose lib is published as a module wants every go.mod to
// require a version, so that a service builds from its own repository; a
// project whose lib lives next to its services (one repository, or no server
// yet, with a module path like shop/lib that nothing can fetch) builds through
// exactly such a replace, and the Makefile's GOWORK=off leaves it no other way.
func checkLocalReplace(root string) []Finding {
	var out []Finding
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (name == ".git" || name == "vendor" || name == "node_modules" || name == "bin" || name == "dist" || name == ".idl") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "go.mod" {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		out = append(out, checkGoModLocalReplace(rel, string(data))...)
		return nil
	})
	return out
}

func checkGoModLocalReplace(rel, content string) []Finding {
	lines := strings.Split(content, "\n")
	var out []Finding
	inReplaceBlock := false
	for i, raw := range lines {
		lineNum := i + 1
		code := strings.TrimSpace(stripLineComment(raw))
		if code == "" {
			continue
		}
		if inReplaceBlock && strings.HasPrefix(code, ")") {
			inReplaceBlock = false
			continue
		}
		if strings.HasPrefix(code, "replace") && (len(code) == len("replace") || code[len("replace")] == ' ' || code[len("replace")] == '\t' || code[len("replace")] == '(') {
			rest := strings.TrimSpace(strings.TrimPrefix(code, "replace"))
			if strings.HasPrefix(rest, "(") {
				inReplaceBlock = true
				rest = strings.TrimSpace(strings.TrimPrefix(rest, "("))
				if rest == "" {
					continue
				}
			}
			code = rest
		} else if !inReplaceBlock {
			continue
		}
		lhs, rhs, ok := strings.Cut(code, "=>")
		if !ok {
			continue
		}
		lhsFields := strings.Fields(lhs)
		rhsFields := strings.Fields(rhs)
		if len(lhsFields) == 0 || len(rhsFields) == 0 {
			continue
		}
		oldMod := strings.Trim(lhsFields[0], `"`)
		target := strings.Trim(rhsFields[0], `"`)
		hasVersion := len(rhsFields) >= 2
		if isLocalReplaceTarget(target, hasVersion) {
			if ignoredLines(lines, max(1, lineNum-1), lineNum, localReplaceRule) {
				continue
			}
			out = append(out, Finding{
				File: rel,
				Line: lineNum,
				Rule: localReplaceRule,
				Message: "local replace " + oldMod + " => " + target +
					" is not allowed in go.mod (lint.no_local_replace in idl/devkit.yaml): publish the module with a version tag and require that version; the project's go.work keeps the editor on the local checkout",
			})
		}
	}
	return out
}

func isLocalReplaceTarget(target string, hasVersion bool) bool {
	if !hasVersion {
		return true
	}
	return strings.HasPrefix(target, "./") ||
		strings.HasPrefix(target, "../") ||
		strings.HasPrefix(target, "/") ||
		strings.HasPrefix(target, `.\`) ||
		strings.HasPrefix(target, `..\`)
}
