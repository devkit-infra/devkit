package thrift

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var deprecatedTag = regexp.MustCompile(`^@deprecated($|[^A-Za-z0-9_-])`)

// isDeprecatedComment reports whether a comment line starts with @deprecated
// (after stripping //, #, /*, */ and leading * / whitespace), so prose merely
// mentioning "@deprecated" in the middle of a sentence is not treated as
// marking this declaration deprecated.
func isDeprecatedComment(text string) bool {
	s := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(s, "//"):
		s = strings.TrimSpace(strings.TrimPrefix(s, "//"))
		return deprecatedTag.MatchString(s)
	case strings.HasPrefix(s, "#"):
		s = strings.TrimSpace(strings.TrimPrefix(s, "#"))
		return deprecatedTag.MatchString(s)
	case strings.HasPrefix(s, "/*"):
		s = strings.TrimPrefix(s, "/*")
		s = strings.TrimSuffix(s, "*/")
		for _, line := range strings.Split(s, "\n") {
			line = strings.TrimSpace(line)
			line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
			if deprecatedTag.MatchString(line) {
				return true
			}
		}
		return false
	default:
		return deprecatedTag.MatchString(s)
	}
}

// deprecated reports whether the declaration carries an @deprecated comment
// directly above it or, for a field, on the same line.
func (f *File) deprecated(first token, end int, field bool) bool {
	idx := sort.Search(len(f.comments), func(i int) bool { return f.comments[i].start >= first.start })
	pos := first.start
	for i := idx - 1; i >= 0; i-- {
		c := f.comments[i]
		between := f.src[c.end:pos]
		if strings.TrimSpace(between) != "" || strings.Count(between, "\n") > 1 {
			break
		}
		lineStart := strings.LastIndex(f.src[:c.start], "\n") + 1
		ownLine := strings.TrimSpace(f.src[lineStart:c.start]) == ""
		sameLine := !strings.Contains(between, "\n")
		if !ownLine && !sameLine {
			break // trailing comment of the previous declaration
		}
		if isDeprecatedComment(c.text) {
			return true
		}
		pos = c.start
	}
	if !field {
		return false
	}
	for i := idx; i < len(f.comments); i++ {
		c := f.comments[i]
		if c.start < end {
			if isDeprecatedComment(c.text) {
				return true
			}
			continue
		}
		between := f.src[end:c.start]
		if strings.TrimSpace(between) != "" || strings.Contains(between, "\n") {
			return false
		}
		rest := f.src[c.end:]
		if n := strings.IndexByte(rest, '\n'); n >= 0 {
			rest = rest[:n]
		}
		// A block comment followed by another field on the same line belongs
		// to that field.
		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(c.text, "/*") && rest != "" && rest != "}" && !strings.HasPrefix(rest, "//") && !strings.HasPrefix(rest, "#") {
			return false
		}
		return isDeprecatedComment(c.text)
	}
	return false
}

func hasDeprecatedAnnotation(toks []token) bool {
	depth := 0
	for i, t := range toks {
		if !t.quoted {
			switch t.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			}
		}
		if depth != 0 || !(t.is("deprecated") || t.is("api.deprecated")) {
			continue
		}
		if i > 0 && !toks[i-1].is(",") {
			continue
		}
		if i+1 < len(toks) && toks[i+1].is("=") {
			if i+2 < len(toks) {
				if v, err := strconv.ParseBool(strings.TrimSpace(toks[i+2].text)); err == nil && v {
					return true
				}
			}
			continue
		}
		return true
	}
	return false
}

// wireAnnotations keeps the annotations that define the HTTP contract.
func (f *File) wireAnnotations(toks []token) map[string]string {
	var out map[string]string
	for i := 0; i+2 < len(toks); i++ {
		t := toks[i]
		if t.quoted || !toks[i+1].is("=") {
			continue
		}
		switch t.text {
		case "api.body", "api.query", "api.path", "api.header", "api.cookie", "api.form", "api.raw_body", "api.none", "api.js_conv", "go.tag":
			if out == nil {
				out = map[string]string{}
			}
			value := toks[i+2]
			out[t.text] = value.text
			if t.text == "go.tag" && value.quoted && value.end > value.start && value.end <= len(f.src) {
				out[t.text] = decodeThriftLiteral(f.src[value.start:value.end])
			}
		}
	}
	return out
}

// decodeThriftLiteral removes the escapes Thrift recognizes inside a quoted
// literal, leaving the escapes that belong to the Go struct tag itself.
func decodeThriftLiteral(literal string) string {
	if len(literal) < 2 {
		return literal
	}
	quote := literal[0]
	var b strings.Builder
	for i := 1; i < len(literal)-1; i++ {
		c := literal[i]
		if c == '\\' && i+1 < len(literal)-1 {
			switch literal[i+1] {
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			case quote:
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func enumValues(toks []token) []EnumValue {
	var out []EnumValue
	next := int64(0)
	p := parser{toks: toks}
	for !p.end() {
		t := p.next()
		if t.is(",") || t.is(";") {
			continue
		}
		v := strconv.FormatInt(next, 10)
		if p.is("=") {
			p.at++
			v = p.next().text
		}
		if p.is("(") {
			p.group()
		}
		if n, err := ParseIntLiteral(v); err == nil {
			next = n + 1
			v = strconv.FormatInt(n, 10)
		}
		out = append(out, EnumValue{Name: t.text, Value: v, Line: t.line})
	}
	return out
}

// ParseIntLiteral parses a Thrift integer literal matching thriftgo 0.4.5:
// decimal, hexadecimal (0x/0X), and leading-zero octal (e.g. 010 == 8).
func ParseIntLiteral(v string) (int64, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, strconv.ErrSyntax
	}
	sign := ""
	digits := v
	if strings.HasPrefix(v, "-") || strings.HasPrefix(v, "+") {
		sign, digits = v[:1], v[1:]
	}
	if digits == "" || digits[0] == '+' || digits[0] == '-' {
		return 0, strconv.ErrSyntax
	}
	if len(digits) >= 2 && digits[0] == '0' && (digits[1] == 'x' || digits[1] == 'X') {
		hex := digits[2:]
		if hex == "" || hex[0] == '+' || hex[0] == '-' {
			return 0, strconv.ErrSyntax
		}
		return strconv.ParseInt(sign+hex, 16, 64)
	}
	if len(digits) >= 2 && digits[0] == '0' {
		return strconv.ParseInt(sign+digits[1:], 8, 64)
	}
	return strconv.ParseInt(sign+digits, 10, 64)
}

// CheckSyntax reports unbalanced delimiters, which the lenient parser would
// otherwise skip, hiding declarations from a compatibility check.
func (f *File) CheckSyntax() error {
	toks, _, _ := scanAll(f.src)
	var stack []token
	pairs := map[string]string{")": "(", "]": "[", "}": "{"}
	for _, t := range toks {
		if t.quoted {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			stack = append(stack, t)
		case ")", "]", "}":
			if len(stack) == 0 || stack[len(stack)-1].text != pairs[t.text] {
				return fmt.Errorf("line %d: unexpected %q", t.line, t.text)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		t := stack[len(stack)-1]
		return fmt.Errorf("line %d: unclosed %q", t.line, t.text)
	}
	return nil
}
