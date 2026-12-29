package lint

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/devkit-infra/devkit/internal/thrift"
	"gopkg.in/yaml.v3"
)

// RetiredFieldsFile records deleted field IDs at the root of the IDL repository.
const RetiredFieldsFile = "retired-fields.json"

const idlCompatRule = "idl-compat"

// RetiredField identifies a field ID that must never be used again.
type RetiredField struct {
	File    string `json:"file"`
	Struct  string `json:"struct,omitempty"`
	Service string `json:"service,omitempty"`
	Method  string `json:"method,omitempty"`
	ID      int    `json:"id"`
	Name    string `json:"name"`
}

type retiredRecord struct {
	Version int            `json:"version"`
	Fields  []RetiredField `json:"fields"`
}

func (r RetiredField) owner() string {
	if r.Service != "" {
		return r.File + "\x00service\x00" + r.Service + "\x00" + r.Method
	}
	return r.File + "\x00struct\x00" + r.Struct
}

func (r RetiredField) key() string { return r.owner() + "\x00" + strconv.Itoa(r.ID) }

func (r RetiredField) label() string {
	if r.Service != "" {
		return r.Service + "." + r.Method + "(" + r.Name + ")"
	}
	return r.Struct + "." + r.Name
}

type idlSnapshot struct {
	files     map[string]*thrift.File
	rawLines  map[string][]string
	retired   retiredRecord
	errorsDir string
	disabled  map[string]bool
}

// IDLCompatOptions selects the baseline and whether to record newly retired fields.
type IDLCompatOptions struct {
	Dir          string
	Base         string
	WriteRetired bool
}

func compatGit(ctx context.Context, dir string, input []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func compatRelevant(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".git" || part == "node_modules" {
			return false
		}
	}
	return strings.HasSuffix(name, ".thrift") || name == RetiredFieldsFile || name == "devkit.yaml"
}

func readBaseIDL(ctx context.Context, dir, base string) (map[string][]byte, error) {
	if strings.TrimSpace(base) == "" || strings.HasPrefix(base, "-") {
		return nil, fmt.Errorf("invalid IDL baseline %q", base)
	}
	commit, err := compatGit(ctx, dir, nil, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("cannot resolve IDL baseline %q (fetch the baseline history first): %w", base, err)
	}
	prefixOut, err := compatGit(ctx, dir, nil, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimSuffix(string(prefixOut), "\n")
	list, err := compatGit(ctx, dir, nil, "ls-tree", "-r", "-z", "--full-tree", strings.TrimSpace(string(commit)))
	if err != nil {
		return nil, err
	}
	type object struct{ name, id string }
	var objects []object
	for _, entry := range strings.Split(string(list), "\x00") {
		if entry == "" {
			continue
		}
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasPrefix(name, prefix) {
			continue
		}
		name = strings.TrimPrefix(name, prefix)
		if !compatRelevant(name) {
			continue
		}
		parts := strings.Fields(meta)
		if len(parts) != 3 || parts[1] != "blob" || parts[0] == "120000" {
			return nil, fmt.Errorf("baseline %s: %s is not a regular file", base, name)
		}
		objects = append(objects, object{name, parts[2]})
	}
	out := map[string][]byte{}
	if len(objects) == 0 {
		return out, nil
	}
	var input strings.Builder
	for _, o := range objects {
		input.WriteString(o.id + "\n")
	}
	data, err := compatGit(ctx, dir, []byte(input.String()), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(bytes.NewReader(data))
	for _, o := range objects {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("read baseline %s: %w", o.name, err)
		}
		parts := strings.Fields(header)
		if len(parts) != 3 || parts[1] != "blob" {
			return nil, fmt.Errorf("read baseline %s: unexpected git response %q", o.name, strings.TrimSpace(header))
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("read baseline %s: invalid size", o.name)
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		if _, err := r.ReadByte(); err != nil {
			return nil, err
		}
		out[o.name] = b
	}
	return out, nil
}

func readCurrentIDL(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !compatRelevant(rel) {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = b
		return nil
	})
	return out, err
}

func parseIDLSnapshot(data map[string][]byte, lenient bool) (*idlSnapshot, error) {
	s := &idlSnapshot{
		files:     map[string]*thrift.File{},
		rawLines:  map[string][]string{},
		retired:   retiredRecord{Version: 1, Fields: []RetiredField{}},
		errorsDir: "errors",
		disabled:  map[string]bool{},
	}
	for _, name := range sortedKeys(data) {
		if !strings.HasSuffix(name, ".thrift") {
			continue
		}
		src := string(data[name])
		f := thrift.Parse(src)
		if err := f.CheckSyntax(); err != nil {
			if lenient {
				fmt.Fprintf(os.Stderr, "warning: skipping baseline %s due to syntax error: %v\n", name, err)
				continue
			}
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		s.files[name] = f
		s.rawLines[name] = strings.Split(src, "\n")
	}
	if b, ok := data["devkit.yaml"]; ok {
		var cfg struct {
			Lint struct {
				ErrorsDir string   `yaml:"errors_dir"`
				Disable   []string `yaml:"disable"`
			} `yaml:"lint"`
		}
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			if !lenient {
				return nil, fmt.Errorf("devkit.yaml: %w", err)
			}
		} else {
			if cfg.Lint.ErrorsDir != "" {
				s.errorsDir = path.Clean(filepath.ToSlash(cfg.Lint.ErrorsDir))
			}
			for _, r := range cfg.Lint.Disable {
				s.disabled[r] = true
			}
		}
	}
	if b, ok := data[RetiredFieldsFile]; ok {
		var rec retiredRecord
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rec); err != nil {
			return nil, fmt.Errorf("%s: %w", RetiredFieldsFile, err)
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			return nil, fmt.Errorf("%s: unexpected data after the JSON object", RetiredFieldsFile)
		}
		if rec.Version != 1 {
			return nil, fmt.Errorf("%s: unsupported version %d (expected 1)", RetiredFieldsFile, rec.Version)
		}
		seen := map[string]bool{}
		for _, r := range rec.Fields {
			isStruct := r.Struct != "" && r.Service == "" && r.Method == ""
			isMethod := r.Struct == "" && r.Service != "" && r.Method != ""
			if r.File == "" || r.Name == "" || (!isStruct && !isMethod) ||
				path.IsAbs(r.File) || path.Clean(r.File) != r.File || r.File == ".." || strings.HasPrefix(r.File, "../") ||
				r.ID < -32768 || r.ID > 32767 {
				return nil, fmt.Errorf("%s: invalid entry %+v", RetiredFieldsFile, r)
			}
			if seen[r.key()] {
				return nil, fmt.Errorf("%s: duplicate entry for %s id %d", RetiredFieldsFile, r.label(), r.ID)
			}
			seen[r.key()] = true
		}
		if rec.Fields == nil {
			rec.Fields = []RetiredField{}
		}
		s.retired = rec
	}
	return s, nil
}

type compatChecker struct {
	base, cur *idlSnapshot
	out       []Finding
	retired   map[string]RetiredField
	missing   []RetiredField
}

func (c *compatChecker) add(file string, line int, format string, args ...any) {
	c.out = append(c.out, Finding{File: "idl/" + file, Line: line, Rule: idlCompatRule, Message: fmt.Sprintf(format, args...)})
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// CheckIDLCompat compares the working tree with a git revision. It never
// writes unless WriteRetired is set.
func CheckIDLCompat(ctx context.Context, o IDLCompatOptions) ([]Finding, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	st, err := os.Stat(o.Dir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("IDL directory %s not found", o.Dir)
	}
	baseData, err := readBaseIDL(ctx, o.Dir, o.Base)
	if err != nil {
		return nil, err
	}
	curData, err := readCurrentIDL(o.Dir)
	if err != nil {
		return nil, err
	}
	base, err := parseIDLSnapshot(baseData, true)
	if err != nil {
		return nil, fmt.Errorf("baseline %s: %w", o.Base, err)
	}
	cur, err := parseIDLSnapshot(curData, false)
	if err != nil {
		return nil, err
	}
	// What switches the rule off is the baseline's devkit.yaml, not the
	// working tree's: a change must not be able to switch off the check that
	// judges it (the one line `disable: [idl-compat]` next to a deleted field
	// passed the gate, and this mode does not run registry-signed). Switched
	// off in one change, it is off from the next one on.
	if base.disabled[idlCompatRule] {
		return nil, nil
	}
	if cur.disabled[idlCompatRule] {
		fmt.Fprintf(os.Stderr, "note: devkit.yaml disables %s, the baseline %s does not: this change is still checked, later ones are not\n", idlCompatRule, o.Base)
	}
	c := &compatChecker{base: base, cur: cur, retired: map[string]RetiredField{}}
	for _, r := range cur.retired.Fields {
		c.retired[r.key()] = r
	}
	for _, r := range base.retired.Fields {
		now, ok := c.retired[r.key()]
		if !ok || now != r {
			c.add(RetiredFieldsFile, 0, "retired entry %s (id %d) was removed or changed: restore it; retired fields are permanent", r.label(), r.ID)
			// Keep enforcing the baseline entry even when the current record lost it.
			c.retired[r.key()] = r
		}
	}
	for _, name := range sortedKeys(base.files) {
		c.compareFile(name, base.files[name], cur.files[name])
	}
	for _, name := range sortedKeys(cur.files) {
		c.checkCurrentFile(name, cur.files[name])
	}
	c.checkErrors()

	if o.WriteRetired && len(c.missing) > 0 {
		rec := cur.retired
		// Do not rewrite a record that dropped or changed historical entries.
		for _, r := range base.retired.Fields {
			found := false
			for _, now := range rec.Fields {
				if now == r {
					found = true
					break
				}
			}
			if !found {
				return c.out, fmt.Errorf("cannot update %s: restore the baseline's retired entries first", RetiredFieldsFile)
			}
		}
		rec.Fields = append(rec.Fields, c.missing...)
		sort.Slice(rec.Fields, func(i, j int) bool {
			a, b := rec.Fields[i], rec.Fields[j]
			if a.owner() != b.owner() {
				return a.owner() < b.owner()
			}
			return a.ID < b.ID
		})
		b, err := json.MarshalIndent(rec, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(o.Dir, RetiredFieldsFile), append(b, '\n'), 0o644); err != nil {
			return nil, err
		}
		o.WriteRetired = false
		return CheckIDLCompat(ctx, o)
	}
	// Honor line-level `// devkit:lint-ignore idl-compat` in current IDL files.
	kept := c.out[:0]
	for _, f := range c.out {
		rel := strings.TrimPrefix(f.File, "idl/")
		if f.Line > 0 {
			if lines, ok := cur.rawLines[rel]; ok && ignoredLines(lines, max(1, f.Line-1), f.Line, idlCompatRule) {
				continue
			}
		}
		kept = append(kept, f)
	}
	return kept, nil
}

func normalizeID(id string) string {
	if n, err := strconv.Atoi(id); err == nil {
		return strconv.Itoa(n)
	}
	return id
}

func normalizeType(t string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(t, ",", ", ")), " ")
}

type fieldOwner struct {
	file, structName, service, method string
}

func (o fieldOwner) label() string {
	if o.service != "" {
		return o.service + "." + o.method
	}
	return o.structName
}

func (o fieldOwner) retired(fd thrift.Field) (RetiredField, bool) {
	id, err := strconv.Atoi(fd.ID)
	if err != nil {
		return RetiredField{}, false
	}
	return RetiredField{File: o.file, Struct: o.structName, Service: o.service, Method: o.method, ID: id, Name: fd.Name}, true
}

func (c *compatChecker) compareFields(o fieldOwner, old, now []thrift.Field, line int, deletedContainer bool, containerDeprecated bool) {
	byName := map[string]thrift.Field{}
	byID := map[string]thrift.Field{}
	oldNames := map[string]bool{}
	oldIDs := map[string]bool{}
	for _, f := range now {
		byName[f.Name] = f
		if f.ID != "" {
			byID[normalizeID(f.ID)] = f
		}
	}
	for _, f := range old {
		oldNames[f.Name] = true
		if f.ID != "" {
			oldIDs[normalizeID(f.ID)] = true
		}
	}
	for _, f := range old {
		label := o.label() + "." + f.Name
		if n, ok := byName[f.Name]; ok {
			if normalizeID(f.ID) != normalizeID(n.ID) {
				c.add(o.file, n.Line, "%s changed field id from %q to %q: restore the original id", label, f.ID, n.ID)
			}
			if normalizeType(f.Type) != normalizeType(n.Type) {
				c.add(o.file, n.Line, "%s changed type from %s to %s: restore the type or add a new optional field", label, f.Type, n.Type)
			}
			if !f.Required && n.Required {
				c.add(o.file, n.Line, "%s changed to required: restore its previous requiredness", label)
			} else if f.Required && !n.Required {
				c.add(o.file, n.Line, "%s changed from required to optional: restore its previous requiredness", label)
			}
			if !reflect.DeepEqual(binding(f), binding(n)) {
				c.add(o.file, n.Line, "%s changed its HTTP binding: restore the previous api.* or go.tag annotations", label)
			}
			continue
		}
		replacement, reused := byID[normalizeID(f.ID)]
		reused = reused && f.ID != ""
		deprecated := f.Deprecated || containerDeprecated
		if !deprecated {
			if reused && !oldNames[replacement.Name] {
				c.add(o.file, replacement.Line, "%s was renamed to %s or its id %s was reused: restore the field; deprecate it before deleting it", label, replacement.Name, f.ID)
			} else {
				c.add(o.file, line, "%s (id %s) was deleted: restore it, or mark it @deprecated in the baseline before deleting it", label, f.ID)
			}
			continue
		}
		if reused {
			c.add(o.file, replacement.Line, "%s reuses id %s of deleted deprecated field %s: use a new id", o.label()+"."+replacement.Name, f.ID, label)
		}
		if f.ID == "" {
			// A deprecated field without an explicit numeric id cannot be assigned
			// an id without itself changing the wire id; allow deleting it cleanly.
			continue
		}
		r, ok := o.retired(f)
		if !ok {
			c.add(o.file, line, "%s has an invalid field id %q and cannot be retired", label, f.ID)
			continue
		}
		if existing, ok := c.retired[r.key()]; !ok {
			b, _ := json.Marshal(r)
			c.missing = append(c.missing, r)
			c.add(o.file, line, "deleted deprecated field %s must be recorded in %s: add %s, or run with --write-retired-fields", label, RetiredFieldsFile, string(b))
		} else if existing.Name != r.Name {
			c.add(RetiredFieldsFile, 0, "%s (id %d) is recorded under another name %s", label, r.ID, existing.Name)
		}
	}
	if deletedContainer {
		return
	}
	for _, n := range now {
		if oldNames[n.Name] {
			continue
		}
		if n.ID != "" && oldIDs[normalizeID(n.ID)] {
			continue
		}
		if n.Required {
			c.add(o.file, n.Line, "%s.%s is a new required field: add it as optional", o.label(), n.Name)
		}
	}
}

// binding collects wire-level HTTP and JSON encoding annotations on f.
func binding(f thrift.Field) map[string]string {
	out := map[string]string{}
	for k, v := range f.WireAnnotations {
		if k == "go.tag" {
			continue
		}
		out[k] = v
	}

	tags := reflect.StructTag(f.WireAnnotations["go.tag"])
	for _, key := range []string{"json", "query", "form"} {
		value, ok := tags.Lookup(key)
		if !ok {
			continue
		}
		name, options, _ := strings.Cut(value, ",")
		// json:"-," names a field "-", whereas json:"-" excludes it.
		if value == "-" || (key != "json" && name == "-") {
			out["go.tag."+key] = "ignored"
			continue
		}

		defaultName := f.Name
		switch key {
		case "json":
			if v, ok := f.WireAnnotations["api.body"]; ok {
				defaultName = v
			}
		case "query":
			if v, ok := f.WireAnnotations["api.query"]; ok {
				defaultName = v
			}
		case "form":
			if v, ok := f.WireAnnotations["api.form"]; ok {
				defaultName = v
			} else if v, ok := f.WireAnnotations["api.body"]; ok {
				defaultName = v
			}
		}
		if name != defaultName {
			out["go.tag."+key] = "name:" + name
		}
		if key == "json" && jsonStringOption(f.Type, options) {
			out["go.tag.json.string"] = "true"
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// jsonStringOption reports whether encoding/json encodes a scalar as a JSON
// string. The option has no effect on lists, sets and maps.
func jsonStringOption(typ, options string) bool {
	typ = strings.TrimSpace(typ)
	for _, prefix := range []string{"list<", "set<", "map<"} {
		if strings.HasPrefix(typ, prefix) {
			return false
		}
	}
	for _, option := range strings.Split(options, ",") {
		if option == "string" {
			return true
		}
	}
	return false
}

func (c *compatChecker) compareFile(name string, old, now *thrift.File) {
	if now == nil {
		now = thrift.Parse("")
	}
	structs := map[string]thrift.Struct{}
	for _, s := range now.Structs {
		structs[s.Name] = s
	}
	for _, s := range old.Structs {
		n, ok := structs[s.Name]
		o := fieldOwner{file: name, structName: s.Name}
		if !ok {
			if !s.Deprecated {
				c.add(name, 0, "%s %s was deleted: restore it, or mark it @deprecated in the baseline before deleting it", s.Kind, s.Name)
				continue
			}
			c.compareFields(o, s.Fields, nil, 0, true, s.Deprecated)
			continue
		}
		if s.Kind != n.Kind {
			c.add(name, n.Line, "%s changed from %s to %s: restore its declaration", s.Name, s.Kind, n.Kind)
		}
		c.compareFields(o, s.Fields, n.Fields, n.Line, false, false)
	}

	services := map[string]thrift.Service{}
	for _, s := range now.Services {
		services[s.Name] = s
	}
	for _, s := range old.Services {
		n, ok := services[s.Name]
		if !ok {
			c.add(name, 0, "service %s was deleted: restore it", s.Name)
			continue
		}
		if s.Extends != n.Extends {
			c.add(name, n.Line, "service %s changed inheritance from %q to %q: restore it", s.Name, s.Extends, n.Extends)
		}
		methods := map[string]thrift.Method{}
		for _, m := range n.Methods {
			methods[m.Name] = m
		}
		for _, m := range s.Methods {
			label := s.Name + "." + m.Name
			nm, ok := methods[m.Name]
			if !ok {
				c.add(name, n.Line, "RPC method %s was deleted or renamed: restore it", label)
				continue
			}
			if normalizeType(m.Returns) != normalizeType(nm.Returns) {
				c.add(name, nm.Line, "RPC method %s changed return type from %s to %s: restore it", label, m.Returns, nm.Returns)
			}
			if m.Oneway != nm.Oneway {
				c.add(name, nm.Line, "RPC method %s changed its oneway declaration: restore it", label)
			}
			if !sameRoutes(m.Routes, nm.Routes) {
				c.add(name, nm.Line, "RPC method %s changed its HTTP routes: restore the previous routes", label)
			}
			c.compareFields(fieldOwner{file: name, service: s.Name, method: m.Name}, m.Args, nm.Args, nm.Line, false, false)
			if throwsSignature(m.Throws) != throwsSignature(nm.Throws) {
				c.add(name, nm.Line, "RPC method %s changed its thrown exceptions: restore them", label)
			}
		}
	}

	typedefs := map[string]thrift.Typedef{}
	for _, t := range now.Typedefs {
		typedefs[t.Name] = t
	}
	for _, t := range old.Typedefs {
		n, ok := typedefs[t.Name]
		if !ok {
			c.add(name, 0, "typedef %s was deleted: restore it", t.Name)
		} else if normalizeType(t.Type) != normalizeType(n.Type) {
			c.add(name, n.Line, "typedef %s changed type from %s to %s: restore it", t.Name, t.Type, n.Type)
		}
	}

	enums := map[string]thrift.Enum{}
	for _, e := range now.EnumDecls {
		enums[e.Name] = e
	}
	for _, e := range old.EnumDecls {
		n, ok := enums[e.Name]
		if !ok {
			c.add(name, 0, "enum %s was deleted: restore it", e.Name)
			continue
		}
		values := map[string]string{}
		for _, v := range n.Values {
			values[v.Name] = v.Value
		}
		for _, v := range e.Values {
			if got, ok := values[v.Name]; !ok || got != v.Value {
				c.add(name, n.Line, "enum %s.%s (value %s) was deleted or changed: restore it", e.Name, v.Name, v.Value)
			}
		}
	}

	includes := map[string]string{}
	for _, inc := range now.Includes {
		includes[includeAlias(inc.Path)] = path.Clean(path.Join(path.Dir(name), inc.Path))
	}
	for _, inc := range old.Includes {
		alias := includeAlias(inc.Path)
		if got, ok := includes[alias]; ok {
			want := path.Clean(path.Join(path.Dir(name), inc.Path))
			if got != want {
				c.add(name, 0, "include %s changed from %s to %s: restore the previous include", alias, want, got)
			}
		}
	}
}

func includeAlias(p string) string {
	return strings.TrimSuffix(path.Base(p), ".thrift")
}

func sameRoutes(a, b []thrift.Route) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[thrift.Route]int{}
	for _, r := range a {
		counts[r]++
	}
	for _, r := range b {
		counts[r]--
		if counts[r] < 0 {
			return false
		}
	}
	return true
}

func throwsSignature(fields []thrift.Field) string {
	var out []string
	for _, f := range fields {
		out = append(out, normalizeID(f.ID)+":"+normalizeType(f.Type)+":"+f.Name)
	}
	sort.Strings(out)
	return strings.Join(out, ";")
}

func (c *compatChecker) checkCurrentFile(name string, f *thrift.File) {
	check := func(o fieldOwner, fields []thrift.Field) {
		ids := map[string]string{}
		names := map[string]bool{}
		for _, fd := range fields {
			if names[fd.Name] {
				c.add(name, fd.Line, "%s declares field %s more than once", o.label(), fd.Name)
			}
			names[fd.Name] = true
			if fd.ID != "" {
				id := normalizeID(fd.ID)
				if prev, ok := ids[id]; ok {
					c.add(name, fd.Line, "%s.%s and %s use the same field id %s", o.label(), fd.Name, prev, id)
				}
				ids[id] = fd.Name
			}
		}
		for _, key := range sortedKeys(c.retired) {
			r := c.retired[key]
			if r.File != name || r.Struct != o.structName || r.Service != o.service || r.Method != o.method {
				continue
			}
			for _, fd := range fields {
				if normalizeID(fd.ID) == strconv.Itoa(r.ID) {
					c.add(name, fd.Line, "%s.%s uses retired field id %d (formerly %s): use a new id", o.label(), fd.Name, r.ID, r.Name)
				} else if fd.Name == r.Name {
					c.add(name, fd.Line, "%s.%s reuses the name of retired field id %d: use a new name", o.label(), fd.Name, r.ID)
				}
			}
		}
	}
	structs := map[string]bool{}
	for _, s := range f.Structs {
		if structs[s.Name] {
			c.add(name, s.Line, "duplicate declaration %s", s.Name)
		}
		structs[s.Name] = true
		check(fieldOwner{file: name, structName: s.Name}, s.Fields)
	}
	services := map[string]bool{}
	for _, s := range f.Services {
		if services[s.Name] {
			c.add(name, s.Line, "duplicate service %s", s.Name)
		}
		services[s.Name] = true
		methods := map[string]bool{}
		for _, m := range s.Methods {
			if methods[m.Name] {
				c.add(name, m.Line, "duplicate RPC method %s.%s", s.Name, m.Name)
			}
			methods[m.Name] = true
			check(fieldOwner{file: name, service: s.Name, method: m.Name}, m.Args)
		}
	}
}

type compatError struct {
	file string
	thrift.Const
	code int
}

func (c *compatChecker) errorsOf(s *idlSnapshot, report bool) map[string]compatError {
	out := map[string]compatError{}
	codes := map[int]compatError{}
	for _, name := range sortedKeys(s.files) {
		if path.Dir(name) != s.errorsDir {
			continue
		}
		for _, k := range s.files[name].Consts {
			if k.Type != "i32" {
				continue
			}
			rawCode, err := thrift.ParseIntLiteral(k.Value)
			if err != nil {
				if report {
					c.add(name, k.Line, "error code %s has invalid value %q: use an integer literal", k.Name, k.Value)
				}
				continue
			}
			code := int(rawCode)
			e := compatError{file: name, Const: k, code: code}
			if report {
				if prev, ok := codes[code]; ok {
					c.add(name, k.Line, "error code %d is already %s in %s: one meaning per code", code, prev.Name, prev.file)
				}
				if prev, ok := out[k.Name]; ok {
					c.add(name, k.Line, "error code name %s is already declared in %s", k.Name, prev.file)
				}
			}
			codes[code] = e
			out[k.Name] = e
		}
	}
	return out
}

func errorMessage(c thrift.Const) string {
	if len(c.Comment) == 0 {
		return ""
	}
	last := c.Comment[len(c.Comment)-1]
	if !strings.HasPrefix(last, "//") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(last, "//"))
}

func (c *compatChecker) checkErrors() {
	old := c.errorsOf(c.base, false)
	now := c.errorsOf(c.cur, true)
	byCode := map[int]compatError{}
	for _, e := range now {
		byCode[e.code] = e
	}
	for _, name := range sortedKeys(old) {
		e := old[name]
		n, ok := now[name]
		if !ok {
			if other, reused := byCode[e.code]; reused {
				c.add(other.file, other.Line, "error code %d (%s) was reassigned to %s: restore the original error code", e.code, name, other.Name)
			} else {
				c.add(e.file, 0, "error code %s (%d) was deleted or renamed: restore it", name, e.code)
			}
			continue
		}
		if n.code != e.code {
			c.add(n.file, n.Line, "error code %s changed from %d to %d: restore the original code", name, e.code, n.code)
		}
	}
}
