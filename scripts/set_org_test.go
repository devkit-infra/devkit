package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fixture struct {
	t    *testing.T
	root string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, root: filepath.Join(t.TempDir(), "fork checkouts")}
	b, err := os.ReadFile("set-org.sh")
	if err != nil {
		t.Fatal(err)
	}
	f.write("devkit/scripts/set-org.sh", string(b), 0o755)
	f.write("devkit/go.mod", "module github.com/devkit-infra/devkit\n", 0o644)
	f.write("devkit-common/go.mod", "module github.com/devkit-infra/devkit-common\n", 0o644)
	f.write("devkit-registry/registry.json", "{\"owner\": \"devkit-infra\"}\n", 0o644)
	f.write("devkit-registry/components/readme", "github.com/devkit-infra/devkit-registry\n", 0o644)
	for _, r := range []string{"devkit", "devkit-common", "devkit-registry"} {
		f.write(r+"/dir with spaces/a file *.txt", "devkit-infra/devkit one\ngithub.com/devkit-infra/two", 0o755)
		f.write(r+"/.git/config", "github.com/devkit-infra/devkit\n", 0o644)
		f.write(r+"/bin/tool", "github.com/devkit-infra/devkit\n", 0o644)
		f.write(r+"/dist/tool", "github.com/devkit-infra/devkit\n", 0o644)
		f.write(r+"/unrelated.txt", "nothing here\n", 0o644)
	}
	return f
}

func (f *fixture) write(name, content string, mode os.FileMode) {
	f.t.Helper()
	p := filepath.Join(f.root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(name string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.root, name))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func (f *fixture) run(args ...string) (string, error) {
	f.t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(f.root, "devkit/scripts/set-org.sh")}, args...)...)
	cmd.Dir = f.t.TempDir() // the script locates its repository itself
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f *fixture) snapshot() map[string]string {
	f.t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(f.root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[p] = string(b)
		}
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) assertUnchanged(before map[string]string) {
	f.t.Helper()
	after := f.snapshot()
	if len(before) != len(after) {
		f.t.Errorf("file count changed: %d -> %d", len(before), len(after))
	}
	for p, b := range before {
		if after[p] != b {
			f.t.Errorf("%s changed", p)
		}
	}
}

func TestSetOrgSingleRepository(t *testing.T) {
	f := newFixture(t)
	if err := os.RemoveAll(filepath.Join(f.root, "devkit-registry")); err != nil {
		t.Fatal(err)
	}
	out, err := f.run("acme-inc")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := f.read("devkit/go.mod"); got != "module github.com/acme-inc/devkit\n" {
		t.Errorf("devkit go.mod = %q", got)
	}
	if got := f.read("devkit/dir with spaces/a file *.txt"); got != "acme-inc/devkit one\ngithub.com/acme-inc/two" {
		t.Errorf("file with spaces = %q", got)
	}
	if got := f.read("devkit-common/go.mod"); !strings.Contains(got, "devkit-infra") {
		t.Errorf("single-repository run changed a sibling: %q", got)
	}
	st, err := os.Stat(filepath.Join(f.root, "devkit/dir with spaces/a file *.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", st.Mode().Perm())
	}
}

func TestSetOrgAllAndDryRun(t *testing.T) {
	f := newFixture(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("devkit-infra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.root, "devkit/link")); err != nil {
		t.Fatal(err)
	}

	before := f.snapshot()
	out, err := f.run("--all", "--dry-run", "acme-inc")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f.assertUnchanged(before)
	for _, r := range []string{"devkit", "devkit-common", "devkit-registry"} {
		if !strings.Contains(out, r+"/dir with spaces/a file *.txt") {
			t.Errorf("dry run did not list %s:\n%s", r, out)
		}
	}

	out, err = f.run("acme-inc", "--all")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, r := range []string{"devkit", "devkit-common", "devkit-registry"} {
		if got := f.read(r + "/dir with spaces/a file *.txt"); got != "acme-inc/devkit one\ngithub.com/acme-inc/two" {
			t.Errorf("%s: %q", r, got)
		}
		for _, skipped := range []string{".git/config", "bin/tool", "dist/tool"} {
			if got := f.read(r + "/" + skipped); got != "github.com/devkit-infra/devkit\n" {
				t.Errorf("%s/%s changed: %q", r, skipped, got)
			}
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "devkit-infra\n" {
		t.Errorf("symbolic link target changed: %q", b)
	}
}

func TestSetOrgPreflight(t *testing.T) {
	cases := []struct {
		name   string
		change func(f *fixture)
		args   []string
	}{
		{"missing sibling", func(f *fixture) {
			if err := os.RemoveAll(filepath.Join(f.root, "devkit-registry")); err != nil {
				f.t.Fatal(err)
			}
		}, []string{"--all", "acme-inc"}},
		{"wrong sibling", func(f *fixture) {
			f.write("devkit-common/go.mod", "module example.com/other\n", 0o644)
		}, []string{"--all", "acme-inc"}},
		{"read-only file in last repository", func(f *fixture) {
			if os.Geteuid() == 0 {
				f.t.Skip("root can write read-only files")
			}
			if err := os.Chmod(filepath.Join(f.root, "devkit-registry/registry.json"), 0o444); err != nil {
				f.t.Fatal(err)
			}
		}, []string{"--all", "acme-inc"}},
		{"invalid owner", func(f *fixture) {}, []string{"--all", "acme#inc"}},
		{"empty owner", func(f *fixture) {}, []string{""}},
		{"no owner", func(f *fixture) {}, []string{"--dry-run"}},
		{"extra owner", func(f *fixture) {}, []string{"one", "two"}},
		{"unknown flag", func(f *fixture) {}, []string{"--unknown", "acme-inc"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.change(f)
			before := f.snapshot()
			out, err := f.run(tc.args...)
			if err == nil {
				t.Fatalf("succeeded unexpectedly:\n%s", out)
			}
			f.assertUnchanged(before)
		})
	}
}

func TestSetOrgAllIDLCI(t *testing.T) {
	f := newFixture(t)
	var files []string
	for _, component := range []string{"kitex-service", "hertz-service"} {
		base := "devkit-registry/components/" + component + "/idl-ci/"
		for _, name := range []string{".github/workflows/idl-compat.yml.tmpl", ".gitlab-ci.yml.tmpl", "idl.mk.tmpl"} {
			p := base + name
			f.write(p, "go run github.com/devkit-infra/devkit@${DEVKIT_VERSION} lint --idl .\n", 0o644)
			files = append(files, p)
		}
	}
	before := f.snapshot()
	out, err := f.run("--all", "--dry-run", "acme-inc")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f.assertUnchanged(before)
	for _, p := range files {
		if !strings.Contains(out, p) {
			t.Errorf("dry run did not list %s:\n%s", p, out)
		}
	}
	out, err = f.run("--all", "acme-inc")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, p := range files {
		want := "go run github.com/acme-inc/devkit@${DEVKIT_VERSION} lint --idl .\n"
		if got := f.read(p); got != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
	}
}

func TestSetOrgBinaryAndNonUTF8Files(t *testing.T) {
	for _, all := range []bool{false, true} {
		name := "single"
		args := []string{"acme-inc"}
		repos := []string{"devkit"}
		if all {
			name = "all"
			args = append([]string{"--all"}, args...)
			repos = append(repos, "devkit-common", "devkit-registry")
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			binary := "devkit-infra\x00binary\xff"
			for _, r := range repos {
				f.write(r+"/image.bin", binary, 0o444)
				f.write(r+"/latin.txt", "devkit-infra/devkit \xff\n", 0o644)
				f.write(r+"/utf8.txt", "devkit-infra/devkit 中文\n", 0o644)
			}
			cmd := exec.Command("sh", append([]string{filepath.Join(f.root, "devkit/scripts/set-org.sh")}, args...)...)
			cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			for _, r := range repos {
				if got := f.read(r + "/image.bin"); got != binary {
					t.Errorf("%s binary changed: %q", r, got)
				}
				if strings.Contains(string(out), "image.bin") {
					t.Errorf("binary file listed:\n%s", out)
				}
				if got := f.read(r + "/latin.txt"); got != "acme-inc/devkit \xff\n" {
					t.Errorf("%s non-UTF-8 text = %q", r, got)
				}
				if got := f.read(r + "/utf8.txt"); got != "acme-inc/devkit 中文\n" {
					t.Errorf("%s UTF-8 text = %q", r, got)
				}
			}
		})
	}
}

func TestSetOrgSameOwner(t *testing.T) {
	for _, args := range [][]string{{"devkit-infra"}, {"--dry-run", "devkit-infra"}, {"--all", "devkit-infra"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFixture(t)
			p := filepath.Join(f.root, "devkit/go.mod")
			beforeInfo, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			before := f.snapshot()
			out, err := f.run(args...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			f.assertUnchanged(before)
			afterInfo, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(beforeInfo, afterInfo) {
				t.Error("unchanged file was replaced")
			}
		})
	}

	t.Run("repeat after migration", func(t *testing.T) {
		f := newFixture(t)
		if out, err := f.run("--all", "devkit-infra-fork"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		before := f.snapshot()
		if out, err := f.run("--all", "devkit-infra-fork"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		f.assertUnchanged(before)
	})

	t.Run("single repository without go.mod", func(t *testing.T) {
		f := newFixture(t)
		if err := os.Remove(filepath.Join(f.root, "devkit/go.mod")); err != nil {
			t.Fatal(err)
		}
		before := f.snapshot()
		if out, err := f.run("devkit-infra"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		f.assertUnchanged(before)
		if out, err := f.run("acme-inc"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := f.read("devkit/dir with spaces/a file *.txt"); got != "acme-inc/devkit one\ngithub.com/acme-inc/two" {
			t.Errorf("single repository = %q", got)
		}
	})
}

func TestSetOrgAllDifferentSiblingOwners(t *testing.T) {
	for _, sibling := range []string{"devkit-common", "devkit-registry"} {
		t.Run(sibling, func(t *testing.T) {
			f := newFixture(t)
			if out, err := f.run("--all", "acme-inc"); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			for p, content := range f.snapshot() {
				rel, err := filepath.Rel(f.root, p)
				if err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(filepath.ToSlash(rel), sibling+"/") {
					f.write(rel, strings.ReplaceAll(content, "acme-inc", "other-org"), 0o644)
				}
			}
			out, err := f.run("--all", "acme-inc")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got := f.read(sibling + "/dir with spaces/a file *.txt"); got != "acme-inc/devkit one\ngithub.com/acme-inc/two" {
				t.Errorf("sibling was not updated: %q\n%s", got, out)
			}
			if got := f.read("devkit/go.mod"); got != "module github.com/acme-inc/devkit\n" {
				t.Errorf("devkit go.mod = %q", got)
			}
		})
	}

	t.Run("short owner does not corrupt go.mod or golang.org", func(t *testing.T) {
		f := newFixture(t)
		f.write("devkit/go.mod", "module github.com/devkit-infra/devkit\n\ngo 1.26.0\n\nrequire golang.org/x/crypto v0.1.0\n", 0o644)
		if out, err := f.run("go"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if out, err := f.run("acme"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		got := f.read("devkit/go.mod")
		want := "module github.com/acme/devkit\n\ngo 1.26.0\n\nrequire golang.org/x/crypto v0.1.0\n"
		if got != want {
			t.Fatalf("go.mod corrupted:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("all aligns third-party owner when target differs from source_org", func(t *testing.T) {
		f := newFixture(t)
		f.write("devkit-common/go.mod", "module github.com/third-org/devkit-common\n", 0o644)
		if out, err := f.run("--all", "new-org"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := f.read("devkit-common/go.mod"); got != "module github.com/new-org/devkit-common\n" {
			t.Fatalf("third-party owner not aligned: %q", got)
		}
	})
}

func TestSetOrgDryRunReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	f := newFixture(t)
	file := filepath.Join(f.root, "devkit/go.mod")
	dir := filepath.Join(f.root, "devkit-registry/components")
	if err := os.Chmod(file, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
	})
	before := f.snapshot()
	for _, args := range [][]string{{"--dry-run", "acme-inc"}, {"--all", "--dry-run", "acme-inc"}} {
		out, err := f.run(args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if !strings.Contains(out, "go.mod") {
			t.Errorf("dry run did not list go.mod:\n%s", out)
		}
		if len(args) == 3 && !strings.Contains(out, "devkit-registry/components/readme") {
			t.Errorf("dry run did not list read-only directory:\n%s", out)
		}
	}
	f.assertUnchanged(before)
	if out, err := f.run("--all", "acme-inc"); err == nil {
		t.Fatalf("write unexpectedly succeeded:\n%s", out)
	}
	f.assertUnchanged(before)
}

func TestSetOrgInterruptedCleanup(t *testing.T) {
	for _, signal := range []string{"HUP", "INT", "TERM"} {
		t.Run(signal, func(t *testing.T) {
			f := newFixture(t)
			tools := t.TempDir()
			realMV, err := exec.LookPath("mv")
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(tools, "interrupted")
			wrapper := `#!/bin/sh
if [ ! -e "$SETORG_TEST_MARKER" ]; then
  : > "$SETORG_TEST_MARKER"
  kill -` + signal + ` "$PPID"
  exit 1
fi
exec "$SETORG_TEST_MV" "$@"
`
			if err := os.WriteFile(filepath.Join(tools, "mv"), []byte(wrapper), 0o755); err != nil {
				t.Fatal(err)
			}
			temp := t.TempDir()
			before := f.snapshot()
			cmd := exec.Command("sh", filepath.Join(f.root, "devkit/scripts/set-org.sh"), "--all", "acme-inc")
			cmd.Env = append(os.Environ(),
				"PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"),
				"TMPDIR="+temp,
				"SETORG_TEST_MARKER="+marker,
				"SETORG_TEST_MV="+realMV,
			)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("interrupted run succeeded:\n%s", out)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("interruption was not triggered: %v\n%s", err, out)
			}
			f.assertUnchanged(before)
			entries, err := os.ReadDir(temp)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("temporary staging files remain: %v", entries)
			}
		})
	}
}

func TestSetOrgAllRejectsMixedRegistryOwners(t *testing.T) {
	for _, args := range [][]string{
		{"--all", "devkit-infra"},
		{"--all", "--dry-run", "devkit-infra"},
		{"--all", "acme-inc"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFixture(t)
			for name, owner := range map[string]string{"kitex-service": "devkit-infra", "hertz-service": "other-org"} {
				f.write("devkit-registry/components/"+name+"/component.json",
					"{\"vars\": [\n{\"name\": \"CommonModule\",\n\"default\": \"github.com/"+owner+"/devkit-common\"}\n]}\n", 0o644)
			}
			before := f.snapshot()
			out, err := f.run(args...)
			if err == nil || !strings.Contains(out, "different GitHub owners") {
				t.Fatalf("err=%v output:\n%s", err, out)
			}
			f.assertUnchanged(before)
		})
	}
}
