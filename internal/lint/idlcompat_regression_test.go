package lint

import (
	"strings"
	"testing"
)

func compatCompare(t *testing.T, before, after string, write bool) string {
	t.Helper()
	dir := t.TempDir()
	compatTestGit(t, dir, "init", "-q", "-b", "main")
	compatWrite(t, dir, "a.thrift", before)
	compatTestGit(t, dir, "add", "-A")
	compatTestGit(t, dir, "commit", "-qm", "base")
	compatWrite(t, dir, "a.thrift", after)
	return compatRun(t, dir, "HEAD", write)
}

func TestIDLCompatGoTags(t *testing.T) {
	field := func(annotations string) string {
		if annotations != "" {
			annotations = " (" + annotations + ")"
		}
		return "struct User {\n  1: string id" + annotations + "\n}\n"
	}
	cases := []struct {
		name, before, after string
		breaking            bool
	}{
		{"json renamed", `go.tag='json:"user_id"'`, `go.tag='json:"uid"'`, true},
		{"query renamed", `go.tag='query:"user_id"'`, `go.tag='query:"uid"'`, true},
		{"form renamed", `go.tag='form:"user_id"'`, `go.tag='form:"uid"'`, true},
		{"json added", "", `go.tag='json:"uid"'`, true},
		{"json removed", `go.tag='json:"uid"'`, "", true},
		{"query added", "", `go.tag='query:"uid"'`, true},
		{"form added", "", `go.tag='form:"uid"'`, true},
		{"json excluded", `go.tag='json:"id"'`, `go.tag='json:"-"'`, true},
		{"literal dash", `go.tag='json:"-"'`, `go.tag='json:"-,"'`, true},
		{"escaped quotes", `go.tag="json:\"user_id\""`, `go.tag='json:"uid"'`, true},
		{"equivalent quotes", `go.tag="json:\"user_id\""`, `go.tag='json:"user_id"'`, false},
		{"unrelated tags", `go.tag='json:"uid" db:"a" validate:"required"'`, `go.tag='validate:"min=1" json:"uid" db:"b"'`, false},
		{"only unrelated tags", "", `go.tag='db:"json:\"other\"" validate:"required"'`, false},
		{"default names", "", `go.tag='json:"id" query:"id" form:"id"'`, false},
		{"options", `go.tag='json:"uid" query:"q" form:"f"'`, `go.tag='json:"uid,omitempty" query:"q,required" form:"f,required"'`, false},
		{"json string added", `go.tag='json:"id"'`, `go.tag='json:"id,string"'`, true},
		{"json string removed", `go.tag='json:"id,string"'`, `go.tag='json:"id"'`, true},
		{"json string from default", "", `go.tag='json:",string"'`, true},
		{"json string with other options", `go.tag='json:"id,string"'`, `go.tag='json:"id,omitempty,string"'`, false},
		{"other json options", `go.tag='json:"id"'`, `go.tag='json:"id,omitempty,omitzero"'`, false},
		{"query string option", `go.tag='query:"id"'`, `go.tag='query:"id,string"'`, false},
		{"default body", "", `api.body="id"`, true},
		{"body and default tag", `api.body="id"`, `go.tag='json:"id"'`, true},
		{"js_conv added", "", `api.js_conv="true"`, true},
		{"matching body", `api.body="custom"`, `api.body="custom", go.tag='json:"custom"'`, false},
		{"override body", `api.body="custom"`, `api.body="custom", go.tag='json:"id"'`, true},
		{"matching query", `api.query="custom"`, `api.query="custom", go.tag='query:"custom"'`, false},
		{"matching form", `api.form="custom"`, `api.form="custom", go.tag='form:"custom"'`, false},
		{"changed body", "", `api.body="custom"`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := compatCompare(t, field(tc.before), field(tc.after), false)
			if tc.breaking {
				if !strings.Contains(got, "changed its HTTP binding") {
					t.Fatalf("want HTTP binding change, got:\n%s", got)
				}
			} else if got != "" {
				t.Fatalf("unexpected findings:\n%s", got)
			}
		})
	}

	before := `service S { void Get(1: string id (go.tag='query:"id"')) }`
	after := `service S { void Get(1: string id (go.tag='query:"uid"')) }`
	if got := compatCompare(t, before, after, false); !strings.Contains(got, "S.Get.id changed its HTTP binding") {
		t.Fatalf("method argument: %s", got)
	}
}

func TestIDLCompatEnumNumbers(t *testing.T) {
	cases := []struct {
		name, before, after string
		breaking            bool
	}{
		{"hexadecimal", "A = 0x10, B", "A = 16, B = 17", false},
		{"uppercase hexadecimal", "A = 0XAB, B", "A = 171, B = 172", false},
		{"negative", "A = -2, B, C", "A = -0x2, B = -1, C = 0", false},
		{"negative uppercase", "A = -0X10, B", "A = -16, B = -15", false},
		{"leading zeros octal to decimal", "A = 010, B", "A = 10, B = 11", true},
		{"leading zeros are octal", "A = 010", "A = 8", false},
		{"changed hexadecimal", "A = 0x10, B", "A = 0x11, B", true},
		{"changed implicit successor", "A = 0x10, B", "A = 16, B = 1", true},
		{"annotations", `A = -0x1 (doc="a"), B`, "A = -1, B = 0", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := compatCompare(t, "enum E { "+tc.before+" }", "enum E { "+tc.after+" }", false)
			if tc.breaking {
				if !strings.Contains(got, "was deleted or changed") {
					t.Fatalf("want enum change, got:\n%s", got)
				}
			} else if got != "" {
				t.Fatalf("unexpected findings:\n%s", got)
			}
		})
	}
}

func TestIDLCompatDeleteStructRequiresOwnDeprecation(t *testing.T) {
	fields := "{\n  1: string id // @deprecated\n}\n"
	cases := []struct {
		name, before, after string
		allowed             bool
	}{
		{"active struct", "struct Old " + fields, "", false},
		{"deprecated only now", "struct Old " + fields, "// @deprecated\nstruct Old " + fields, false},
		{"empty active struct", "struct Old {}\n", "", false},
		{"deprecated comment", "// @deprecated\nstruct Old " + fields, "", true},
		{"deprecated annotation", "struct Old { 1: string id } (deprecated)\n", "", true},
		{"deprecated union", "// @deprecated\nunion Old " + fields, "", true},
		{"union with deprecated fields", "union Old " + fields, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := compatCompare(t, tc.before, tc.after, true)
			if tc.name == "deprecated only now" {
				if got != "" {
					t.Fatalf("deprecating a struct: %s", got)
				}
				return
			}
			if tc.allowed {
				if got != "" {
					t.Fatalf("unexpected findings:\n%s", got)
				}
			} else if !strings.Contains(got, "Old was deleted") {
				t.Fatalf("want deleted struct finding, got:\n%s", got)
			}
		})
	}
}

func TestIDLCompatReviewFixes(t *testing.T) {
	t.Run("required to optional is breaking", func(t *testing.T) {
		got := compatCompare(t, "struct S {\n  1: required string a\n}\n", "struct S {\n  1: optional string a\n}\n", false)
		if !strings.Contains(got, "changed from required to optional") {
			t.Fatalf("expected required->optional finding, got: %s", got)
		}
	})

	t.Run("line-level lint-ignore suppresses idl-compat", func(t *testing.T) {
		got := compatCompare(t,
			"struct S {\n  1: required string a\n}\n",
			"struct S {\n  1: optional string a // devkit:lint-ignore idl-compat\n}\n",
			false,
		)
		if got != "" {
			t.Fatalf("expected lint-ignore to suppress finding, got: %s", got)
		}
	})

	t.Run("deprecated comment must start the comment line", func(t *testing.T) {
		got := compatCompare(t,
			"struct S {\n  // replaces the @deprecated field y\n  1: string x\n}\n",
			"struct S {\n}\n",
			false,
		)
		if !strings.Contains(got, "S.x (id 1) was deleted") {
			t.Fatalf("expected active field deletion finding, got: %s", got)
		}
	})

	t.Run("deprecated annotation false/0 is not deprecated", func(t *testing.T) {
		got := compatCompare(t,
			"struct S {\n  1: string x (deprecated=\"0\")\n}\n",
			"struct S {\n}\n",
			false,
		)
		if !strings.Contains(got, "S.x (id 1) was deleted") {
			t.Fatalf("expected active field deletion finding for deprecated=\"0\", got: %s", got)
		}
	})

	t.Run("delete deprecated field without explicit id", func(t *testing.T) {
		got := compatCompare(t,
			"struct S {\n  // @deprecated\n  string old\n  1: string keep\n}\n",
			"struct S {\n  1: string keep\n}\n",
			false,
		)
		if got != "" {
			t.Fatalf("deleting implicit-id deprecated field should succeed, got: %s", got)
		}
	})

	t.Run("baseline syntax error is skipped when fixing it", func(t *testing.T) {
		got := compatCompare(t,
			"struct Broken {\n  1: string a\n}}\n",
			"struct Broken {\n  1: string a\n}\n",
			false,
		)
		if got != "" {
			t.Fatalf("fixing baseline syntax error should pass, got: %s", got)
		}
	})
}

// A change must not switch off the check that judges it: `disable:
// [idl-compat]` in the working tree's devkit.yaml, next to a deleted field,
// used to pass the gate. The baseline's devkit.yaml decides.
func TestIDLCompatIsNotSwitchedOffByTheChangeItChecks(t *testing.T) {
	dir := compatRepo(t)
	broken := strings.Replace(compatBase, "    2: optional string note\n", "", 1)
	compatWrite(t, dir, "order/order.thrift", broken)
	compatWrite(t, dir, "devkit.yaml", "lint:\n  disable: [idl-compat]\n")
	if got := compatRun(t, dir, "HEAD", false); !strings.Contains(got, "Order.note") {
		t.Fatalf("the change that disables the rule was not checked: %q", got)
	}

	// Switched off by a change that passes, it is off from the next one on.
	compatWrite(t, dir, "order/order.thrift", compatBase)
	if got := compatRun(t, dir, "HEAD", false); got != "" {
		t.Fatalf("a compatible change that disables the rule: %q", got)
	}
	compatTestGit(t, dir, "add", "-A")
	compatTestGit(t, dir, "commit", "-qm", "disable idl-compat")
	compatWrite(t, dir, "order/order.thrift", broken)
	if got := compatRun(t, dir, "HEAD", false); got != "" {
		t.Fatalf("disabled on the baseline, still checked: %q", got)
	}

	// Switching it back on works the same way, from the next change on: it
	// is always the baseline that decides.
	compatWrite(t, dir, "devkit.yaml", "lint:\n  disable: []\n")
	if got := compatRun(t, dir, "HEAD", false); got != "" {
		t.Fatalf("the baseline disables the rule: %q", got)
	}
}
