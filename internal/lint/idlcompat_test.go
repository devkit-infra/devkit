package lint

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func compatTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func compatWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const compatBase = `namespace go order

struct Order {
    1: string id
    2: optional string note
    // @deprecated use id
    3: optional string legacy
    4: optional string tail // @deprecated
}

service OrderService {
    // Get an order.
    Order Get(1: Order req, 2: optional string trace) throws (1: Order err) (api.post="/v1/order/get")
}
`

const compatErrors = `// Order missing
const i32 OrderMissing = 3001
// Order invalid
const i32 OrderInvalid = 3002
`

func compatRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	compatTestGit(t, dir, "init", "-q", "-b", "main")
	compatWrite(t, dir, "order/order.thrift", compatBase)
	compatWrite(t, dir, "errors/order.thrift", compatErrors)
	compatTestGit(t, dir, "add", "-A")
	compatTestGit(t, dir, "commit", "-qm", "base")
	return dir
}

func compatRun(t *testing.T, dir, base string, write bool) string {
	t.Helper()
	fs, err := CheckIDLCompat(context.Background(), IDLCompatOptions{Dir: dir, Base: base, WriteRetired: write})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, f := range fs {
		lines = append(lines, f.String())
	}
	return strings.Join(lines, "\n")
}

func TestIDLCompatChanges(t *testing.T) {
	cases := []struct {
		name, old, new, want string
	}{
		{"unchanged", "", "", ""},
		{"add optional field", "    4: optional string tail // @deprecated", "    4: optional string tail // @deprecated\n    5: optional i64 extra", ""},
		{"add method", "\n}\n\nservice", "\n}\n\nservice", ""},
		{"field id", "1: string id", "9: string id", "changed field id"},
		{"field type", "1: string id", "1: i64 id", "changed type"},
		{"delete field", "    1: string id\n", "", "Order.id (id 1) was deleted"},
		{"optional to required", "2: optional string note", "2: required string note", "changed to required"},
		{"new required field", "    1: string id", "    1: string id\n    5: required string extra", "new required field"},
		{"rename field", "1: string id", "1: string identifier", "renamed"},
		{"method return", "    Order Get(", "    string Get(", "changed return type"},
		{"method argument", "2: optional string trace", "2: optional i64 trace", "changed type"},
		{"method argument id", "2: optional string trace", "3: optional string trace", "changed field id"},
		{"method deleted", "Order Get(", "Order Fetch(", "RPC method OrderService.Get was deleted"},
		{"method route", "/v1/order/get", "/v1/order/fetch", "changed its HTTP routes"},
		{"method throws", "throws (1: Order err)", "", "changed its thrown exceptions"},
		{"delete deprecated without record", "    // @deprecated use id\n    3: optional string legacy\n", "", "must be recorded in retired-fields.json"},
		{"replace deprecated", "    // @deprecated use id\n    3: optional string legacy\n", "    3: optional string replacement\n", "reuses id 3"},
		{"trailing deprecation does not leak", "    4: optional string tail // @deprecated", "    4: optional string tail // @deprecated\n    5: string next", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := compatRepo(t)
			src := compatBase
			if tc.old != "" {
				if !strings.Contains(src, tc.old) {
					t.Fatalf("fixture lacks %q", tc.old)
				}
				src = strings.Replace(src, tc.old, tc.new, 1)
			}
			compatWrite(t, dir, "order/order.thrift", src)
			got := compatRun(t, dir, "HEAD", false)
			if tc.want == "" {
				if got != "" {
					t.Fatalf("unexpected findings:\n%s", got)
				}
			} else if !strings.Contains(got, tc.want) {
				t.Fatalf("want %q, got:\n%s", tc.want, got)
			}
		})
	}
}

func TestIDLCompatErrorsAndDeletedFiles(t *testing.T) {
	for _, tc := range []struct{ name, errors, want string }{
		{"duplicate", compatErrors + "// Another\nconst i32 Another = 3001\n", "already OrderMissing"},
		{"changed", strings.Replace(compatErrors, "3001", "3003", 1), "changed from 3001 to 3003"},
		{"deleted", "// Order missing\nconst i32 OrderMissing = 3001\n", "OrderInvalid (3002) was deleted"},
		{"message", strings.Replace(compatErrors, "Order missing", "Different meaning", 1), ""},
		{"hex_code", compatErrors + "// Hex error\nconst i32 HexErr = 0x1000\n", ""},
		{"added", compatErrors + "// Another\nconst i32 Another = 3003\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := compatRepo(t)
			compatWrite(t, dir, "errors/order.thrift", tc.errors)
			got := compatRun(t, dir, "main", false)
			if (tc.want == "" && got != "") || (tc.want != "" && !strings.Contains(got, tc.want)) {
				t.Fatalf("want %q, got:\n%s", tc.want, got)
			}
		})
	}
	dir := compatRepo(t)
	if err := os.Remove(filepath.Join(dir, "order", "order.thrift")); err != nil {
		t.Fatal(err)
	}
	if got := compatRun(t, dir, "HEAD", false); !strings.Contains(got, "struct Order was deleted") || !strings.Contains(got, "service OrderService was deleted") {
		t.Fatalf("deleted file: %s", got)
	}
	if _, err := CheckIDLCompat(context.Background(), IDLCompatOptions{Dir: dir, Base: "missing-ref"}); err == nil {
		t.Fatal("missing baseline must fail")
	}
	if _, err := CheckIDLCompat(context.Background(), IDLCompatOptions{Dir: dir, Base: "--help"}); err == nil {
		t.Fatal("option-like baseline must fail")
	}
	compatWrite(t, dir, "order/order.thrift", "struct Order {")
	if _, err := CheckIDLCompat(context.Background(), IDLCompatOptions{Dir: dir, Base: "HEAD"}); err == nil {
		t.Fatal("malformed IDL must fail")
	}
}

func TestIDLCompatRetiredFieldsPersist(t *testing.T) {
	dir := compatRepo(t)
	deleted := strings.Replace(compatBase, "    // @deprecated use id\n    3: optional string legacy\n", "", 1)
	deleted = strings.Replace(deleted, "    4: optional string tail // @deprecated\n", "", 1)
	compatWrite(t, dir, "order/order.thrift", deleted)
	if got := compatRun(t, dir, "HEAD", true); got != "" {
		t.Fatalf("recording retired fields: %s", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, RetiredFieldsFile))
	if err != nil {
		t.Fatal(err)
	}
	var rec retiredRecord
	if err := json.Unmarshal(data, &rec); err != nil || len(rec.Fields) != 2 {
		t.Fatalf("record: %s, %v", data, err)
	}
	compatTestGit(t, dir, "add", "-A")
	compatTestGit(t, dir, "commit", "-qm", "retire")

	reused := strings.Replace(deleted, "    1: string id", "    1: string id\n    3: optional string another", 1)
	compatWrite(t, dir, "order/order.thrift", reused)
	if got := compatRun(t, dir, "HEAD", false); !strings.Contains(got, "uses retired field id 3") {
		t.Fatalf("reuse after later commit: %s", got)
	}
	compatWrite(t, dir, "order/order.thrift", deleted)
	if err := os.Remove(filepath.Join(dir, RetiredFieldsFile)); err != nil {
		t.Fatal(err)
	}
	if got := compatRun(t, dir, "HEAD", false); !strings.Contains(got, "was removed or changed") {
		t.Fatalf("removed record: %s", got)
	}
	compatWrite(t, dir, "order/order.thrift", reused)
	if got := compatRun(t, dir, "HEAD", false); !strings.Contains(got, "uses retired field id 3") {
		t.Fatalf("reuse with removed record: %s", got)
	}
}

func TestIDLCompatNestedDirectory(t *testing.T) {
	root := t.TempDir()
	compatTestGit(t, root, "init", "-q", "-b", "main")
	compatWrite(t, root, "idl/a.thrift", "struct A { 1: string x }\n")
	compatWrite(t, root, "outside.thrift", "struct B { 1: string x }\n")
	compatTestGit(t, root, "add", "-A")
	compatTestGit(t, root, "commit", "-qm", "base")
	dir := filepath.Join(root, "idl")
	if got := compatRun(t, dir, "HEAD", false); got != "" {
		t.Fatal(got)
	}
	compatWrite(t, dir, "a.thrift", "struct A { 1: i32 x }\n")
	if got := compatRun(t, dir, "HEAD", false); !strings.Contains(got, "changed type") {
		t.Fatal(got)
	}
}
