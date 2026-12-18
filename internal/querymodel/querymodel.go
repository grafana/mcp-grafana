// Package querymodel reads the query model of a Grafana datasource plugin from
// the source map of its frontend bundle.
//
// A plugin's module.js.map carries the plugin's original TypeScript in
// sourcesContent. The query a plugin sends to /api/ds/query is the type its
// datasource class is generic over (DataSourceWithBackend<AthenaQuery, ...>),
// so the declarations reachable from that type are the query's schema.
package querymodel

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
)

// Sources are the parts of a source map that Extract reads.
type Sources struct {
	// Files maps the path of each of the plugin's own TypeScript sources to its text.
	Files map[string]string
	// PrometheusLike is set when the plugin is built on Grafana's Prometheus
	// package, so its queries are Prometheus queries.
	PrometheusLike bool
	// Declarative is set when the plugin is built on the declarative-plugin
	// framework, whose query definitions its backend serves.
	Declarative bool
}

// ownSource reports whether a source map path is the plugin's own TypeScript,
// as opposed to a dependency or bundler runtime.
func ownSource(p string) bool {
	return !strings.Contains(p, "node_modules") && !strings.Contains(p, "webpack/") &&
		(strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".tsx"))
}

// ReadSources streams a source map and keeps only the plugin's own sources.
// It relies on "sources" preceding "sourcesContent", which webpack and rollup
// both emit; mappings and dependency sources are skipped without being kept.
func ReadSources(r io.Reader) (*Sources, error) {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil {
		return nil, err
	} else if t != json.Delim('{') {
		return nil, fmt.Errorf("source map is not a JSON object")
	}
	out := &Sources{Files: map[string]string{}}
	var paths []string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch key {
		case "sources":
			if err := dec.Decode(&paths); err != nil {
				return nil, fmt.Errorf("decode sources: %w", err)
			}
			for _, p := range paths {
				out.PrometheusLike = out.PrometheusLike || strings.Contains(p, "packages/grafana-prometheus/") || strings.Contains(p, "node_modules/@grafana/prometheus/")
				out.Declarative = out.Declarative || strings.Contains(p, "declarative-plugin/src/")
			}
		case "sourcesContent":
			if paths == nil {
				return nil, fmt.Errorf("source map lists sourcesContent before sources")
			}
			if err := readContents(dec, paths, out.Files); err != nil {
				return nil, err
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func readContents(dec *json.Decoder, paths []string, files map[string]string) error {
	if t, err := dec.Token(); err != nil {
		return err
	} else if t != json.Delim('[') {
		return fmt.Errorf("sourcesContent is not an array")
	}
	for i := 0; dec.More(); i++ {
		if i >= len(paths) || !ownSource(paths[i]) {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		var s *string
		if err := dec.Decode(&s); err != nil {
			return err
		}
		if s != nil {
			files[paths[i]] = *s
		}
	}
	_, err := dec.Token() // ]
	return err
}

// Model is the query model Extract found.
type Model struct {
	// Root is the query type the model starts from.
	Root string
	// Guessed is set when the datasource class named no declared type and Root
	// was picked instead as a type built on Grafana's query base types.
	Guessed bool
	// Text is the TypeScript of Root and the declarations it references,
	// nearest first, within the size limit.
	Text string
	// Omitted names the referenced declarations that did not fit.
	Omitted []string
	// Undeclared names the types that Root extends but no own source declares,
	// other than Grafana's query base types: their fields are not in Text.
	Undeclared []string
	// Missing is set when the datasource class names a query type that no own
	// source declares: a type erased from the bundle because its file held
	// only types, or one imported from a dependency such as SQLQuery.
	Missing string
}

// declStart matches a top-level declaration: one that starts a line.
var declStart = regexp.MustCompile(`(?m)^(?:export\s+)?(?:declare\s+)?(?:default\s+)?(interface|type|enum|const enum|const)\s+(\w+)`)

// dsClass matches the datasource class and captures the query type it is
// generic over: class X extends DataSourceWithBackend<AthenaQuery, ...>.
var dsClass = regexp.MustCompile(`class\s+\w+(?:<[^{]*?>)?\s+extends\s+\w*(?:DataSource|Datasource)\w*\s*<\s*(\w+)`)

// queryBase matches the heading of a type built on Grafana's query base types,
// for plugins whose datasource class names no query type.
var queryBase = regexp.MustCompile(`\b(DataQuery|SQLQuery|SqlQueryBase)\b`)

var (
	ident    = regexp.MustCompile(`\b[A-Za-z_]\w*\b`)
	comments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
)

type decl struct {
	kind, name, text string
}

// splitDecls cuts a source into its top-level declarations. It tracks bracket
// depth only, which TypeScript declarations need, and keeps a declaration's
// leading /** */ comment, since that is often the only documentation of a field.
func splitDecls(src string) []decl {
	var out []decl
	for _, m := range declStart.FindAllStringSubmatchIndex(src, -1) {
		start := m[0]
		if j := strings.LastIndex(src[:start], "*/"); j >= 0 && strings.TrimSpace(src[j+2:start]) == "" {
			// Only when that comment is one /** */ block, not a plain /* */ one.
			if k := strings.LastIndex(src[:j], "/**"); k >= 0 && !strings.Contains(src[k:j], "*/") {
				start = k
			}
		}
		kind, name := src[m[2]:m[3]], src[m[4]:m[5]]
		block := kind == "interface" || kind == "enum" || kind == "const enum"
		end := declEnd(src, m[1], block)
		// Cloned, so that a kept Index does not hold the whole file.
		out = append(out, decl{kind, name, strings.Clone(strings.TrimSpace(src[start:end]))})
	}
	return out
}

// declEnd finds where a declaration starting at i ends: at the brace closing an
// interface or enum body, at a semicolon outside brackets, or, for a type or
// const written without one, at the next line that is not a continuation.
// Brackets inside comments and string literals do not count.
func declEnd(src string, i int, block bool) int {
	depth := 0
	for ; i < len(src); i++ {
		switch src[i] {
		case '/':
			if strings.HasPrefix(src[i:], "//") {
				if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
					i += n - 1 // so the newline is still seen
				} else {
					return len(src)
				}
			} else if strings.HasPrefix(src[i:], "/*") {
				n := strings.Index(src[i+2:], "*/")
				if n < 0 {
					return len(src)
				}
				i += n + 3
			}
		case '\'', '"', '`':
			i = stringEnd(src, i)
		case '{', '(', '[':
			depth++
		case '}', ')', ']':
			depth--
			if depth == 0 && block && src[i] == '}' {
				return i + 1
			}
		case ';':
			if depth == 0 {
				return i + 1
			}
		case '\n':
			if depth == 0 && !block && !continuation(src[i+1:]) {
				return i
			}
		}
	}
	return len(src)
}

// stringEnd is the index of the quote closing the string literal opened at i.
func stringEnd(src string, i int) int {
	q := src[i]
	for i++; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case q:
			return i
		case '\n':
			if q != '`' {
				return i - 1 // an unclosed quote, as in a regex: stop at the line
			}
		}
	}
	return len(src)
}

func continuation(rest string) bool {
	return strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t") ||
		strings.HasPrefix(rest, "|") || strings.HasPrefix(rest, "&")
}

// heading is a declaration's text before its body, without comments.
func heading(text string) string {
	s := comments.ReplaceAllString(text, "")
	// A heading can wrap, as Prettier does with a long extends clause.
	if i := strings.IndexByte(s, '{'); i >= 0 {
		return s[:i]
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// extendsClause is what an interface extends, or what a type alias intersects.
var extendsClause = regexp.MustCompile(`(?:\bextends\b|=)([^{]*)`)

// baseTypes are the query types of Grafana's packages, which every query
// extends and whose fields (refId, hide, datasource) the caller knows.
var baseTypes = map[string]bool{"DataQuery": true, "SQLQuery": true, "SqlQueryBase": true, "common": true, "Partial": true, "Omit": true, "Pick": true}

// undeclaredParents names the types d extends that the index does not hold.
func (idx *Index) undeclaredParents(d decl) []string {
	m := extendsClause.FindStringSubmatch(heading(d.text))
	if m == nil {
		return nil
	}
	var out []string
	for _, id := range ident.FindAllString(m[1], -1) {
		if _, ok := idx.byName[id]; !ok && !baseTypes[id] && id != "extends" {
			out = append(out, id)
		}
	}
	return out
}

// Index is what Extract needs of a plugin's sources: its type declarations,
// its default queries and the query type its datasource class names. It is far
// smaller than the sources, so it is what a caller keeps.
type Index struct {
	byName map[string]decl
	// defaults are the consts whose name mentions "default", in source order.
	defaults []decl
	// classRoot is the query type the datasource class is generic over, if any.
	classRoot string
	// candidates are query types built on Grafana's query base types, for a
	// plugin whose class names no declared type.
	candidates []decl
}

// NewIndex indexes the declarations of files.
func NewIndex(files map[string]string) *Index {
	idx := &Index{byName: map[string]decl{}}
	// Sorted, so that a name declared twice resolves the same way every time.
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if idx.classRoot == "" {
			if m := dsClass.FindStringSubmatch(files[p]); m != nil {
				idx.classRoot = m[1]
			}
		}
		for _, d := range splitDecls(files[p]) {
			if d.kind == "const" {
				if strings.Contains(strings.ToLower(d.name), "default") {
					idx.defaults = append(idx.defaults, d)
				}
				continue
			}
			if _, dup := idx.byName[d.name]; !dup {
				idx.byName[d.name] = d
			}
			// Variable and annotation queries are not what a panel sends.
			if (d.kind == "interface" || d.kind == "type") && strings.HasSuffix(d.name, "Query") &&
				queryBase.MatchString(heading(d.text)) &&
				!strings.Contains(d.name, "Variable") && !strings.Contains(d.name, "Annotation") {
				idx.candidates = append(idx.candidates, d)
			}
		}
	}
	return idx
}

// Extract returns the query model. With root empty it starts from the query
// type of the datasource class; otherwise from the declaration named root.
// Declarations are added breadth-first, so the ones nearest the root come first,
// and any that would take Text past maxBytes are named in Omitted instead.
// The first is always kept, so maxBytes is a soft limit: Text can exceed it
// when that declaration alone does.
func (idx *Index) Extract(root string, maxBytes int) Model {
	var model Model
	var roots []decl
	d, ok := idx.byName[root]
	if !ok {
		// A default query named in Omitted can be asked for too.
		for _, c := range idx.defaults {
			if c.name == root {
				d, ok = c, true
				break
			}
		}
	}
	switch {
	case root != "" && ok:
		roots = []decl{d}
	case root != "":
		model.Missing = root
		return model
	default:
		if d, ok := idx.byName[idx.classRoot]; ok {
			roots = []decl{d}
		} else {
			// Missing stays set on a guess, so the caller can prefer what it
			// knows of a named type (SQLQuery, say) over the guess.
			model.Missing = idx.classRoot
			roots = idx.candidates
			model.Guessed = len(roots) > 0
		}
	}
	if len(roots) == 0 {
		return model
	}
	model.Root = roots[0].name

	seen := map[string]bool{}
	var order []decl
	queue := append([]decl(nil), roots...)
	for _, r := range roots {
		seen[r.name] = true
	}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		order = append(order, d)
		for _, id := range ident.FindAllString(comments.ReplaceAllString(d.text, ""), -1) {
			if r, ok := idx.byName[id]; ok && !seen[id] {
				seen[id] = true
				queue = append(queue, r)
			}
		}
	}
	model.Undeclared = idx.undeclaredParents(roots[0])
	// Default queries show the values a new query starts with.
	rootWord := regexp.MustCompile(`\b` + regexp.QuoteMeta(model.Root) + `\b`)
	for _, d := range idx.defaults {
		if !seen[d.name] && rootWord.MatchString(heading(d.text)) {
			seen[d.name] = true
			order = append(order, d)
		}
	}

	var b strings.Builder
	for _, d := range order {
		if b.Len() > 0 && b.Len()+len(d.text)+2 > maxBytes {
			model.Omitted = append(model.Omitted, d.name)
			continue
		}
		b.WriteString(d.text)
		b.WriteString("\n\n")
	}
	model.Text = strings.TrimSpace(b.String())
	return model
}
