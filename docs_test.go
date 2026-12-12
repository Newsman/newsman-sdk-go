package newsman_test

// Keeps the documentation honest: README.md, AGENTS.md, llms.txt, CHANGELOG.md and the pages
// under docs/.
//
// - Every ```go block of README.md, AGENTS.md and docs/guide is compiled and vetted against the
//   SDK. A block is a whole file (it starts with "package"), a list of declarations, or a list
//   of statements, which is put inside a function that returns an error. A block may use ctx,
//   client, listID, segmentID and token without defining them. The imports of a block that is
//   not a whole file are worked out from the packages it names.
// - Every ```go block is formatted as gofmt formats it.
// - Every ```json block is valid JSON, and every link to a file of the repository leads
//   somewhere.
//
// A block that must not be checked says so after the language: "```go no-check". Nothing is
// run and nothing leaves the machine; the blocks are vetted by one "go vet" call.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// docBlock is one fenced block of a page.
type docBlock struct {
	page string
	line int // the line of the first line of code
	lang string
	tags []string
	code string
}

func (b docBlock) String() string { return fmt.Sprintf("%s:%d", b.page, b.line) }

// codePages are the pages whose Go examples are compiled.
func codePages(t *testing.T) []string {
	t.Helper()
	guide, err := filepath.Glob("docs/guide/*.md")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(guide)
	return append([]string{"README.md", "AGENTS.md"}, guide...)
}

// textPages are the pages whose JSON and links are checked.
func textPages(t *testing.T) []string {
	t.Helper()
	reference, err := filepath.Glob("docs/reference/*.md")
	if err != nil {
		t.Fatal(err)
	}
	return append(append(codePages(t), "docs/README.md", "llms.txt", "CHANGELOG.md"), reference...)
}

func blocksOf(t *testing.T, page string) []docBlock {
	t.Helper()
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []docBlock
	var open *docBlock
	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	for scanner.Scan() {
		n++
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if open == nil {
			if info, ok := strings.CutPrefix(trimmed, "```"); ok && info != "" {
				words := strings.Fields(info)
				open = &docBlock{page: page, line: n + 1, lang: words[0], tags: words[1:]}
				lines = nil
			}
			continue
		}
		if trimmed == "```" {
			// A block indented under a list item: take the indent of the fence off every line.
			indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
			for i, l := range lines {
				lines[i] = strings.TrimPrefix(l, indent)
			}
			open.code = strings.Join(lines, "\n") + "\n"
			blocks = append(blocks, *open)
			open = nil
			continue
		}
		lines = append(lines, line)
	}
	if open != nil {
		t.Errorf("%s: a block is not closed", open)
	}
	return blocks
}

// importPaths are the packages a block that is not a whole file may name.
var importPaths = map[string]string{
	"newsman":     "github.com/Newsman/newsman-sdk-go",
	"agent":       "github.com/Newsman/newsman-sdk-go/agent",
	"mcp":         "github.com/Newsman/newsman-sdk-go/mcp",
	"newsmantest": "github.com/Newsman/newsman-sdk-go/newsmantest",
	"oauth":       "github.com/Newsman/newsman-sdk-go/oauth",
	"reference":   "github.com/Newsman/newsman-sdk-go/reference",
	"tracking":    "github.com/Newsman/newsman-sdk-go/tracking",
	"webhook":     "github.com/Newsman/newsman-sdk-go/webhook",
	"bufio":       "bufio",
	"bytes":       "bytes",
	"context":     "context",
	"csv":         "encoding/csv",
	"errors":      "errors",
	"filepath":    "path/filepath",
	"fmt":         "fmt",
	"http":        "net/http",
	"httptest":    "net/http/httptest",
	"io":          "io",
	"iter":        "iter",
	"json":        "encoding/json",
	"log":         "log",
	"maps":        "maps",
	"os":          "os",
	"signal":      "os/signal",
	"slices":      "slices",
	"slog":        "log/slog",
	"sort":        "sort",
	"sql":         "database/sql",
	"strconv":     "strconv",
	"strings":     "strings",
	"sync":        "sync",
	"template":    "html/template",
	"testing":     "testing",
	"time":        "time",
	"tls":         "crypto/tls",
	"x509":        "crypto/x509",
	"url":         "net/url",
}

// given are the names a block may use without defining them.
var given = map[string]string{
	"ctx":       "var ctx = context.Background()",
	"client":    "var client *newsman.Client",
	"listID":    "var listID = 12345",
	"segmentID": "var segmentID = 7",
	"token":     `var token = "12345-0123456789abcdef"`,
}

// declaredNames are the names a piece of code declares anywhere: variables, constants,
// functions, types, parameters.
func declaredNames(node ast.Node) map[string]bool {
	names := map[string]bool{}
	add := func(ids ...*ast.Ident) {
		for _, id := range ids {
			if id != nil {
				names[id.Name] = true
			}
		}
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, e := range n.Lhs {
					if id, ok := e.(*ast.Ident); ok {
						add(id)
					}
				}
			}
		case *ast.ValueSpec:
			add(n.Names...)
		case *ast.TypeSpec:
			add(n.Name)
		case *ast.FuncDecl:
			add(n.Name)
		case *ast.Field:
			add(n.Names...)
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				for _, e := range []ast.Expr{n.Key, n.Value} {
					if id, ok := e.(*ast.Ident); ok {
						add(id)
					}
				}
			}
		}
		return true
	})
	return names
}

// imports are the import lines for the packages a piece of code names.
func imports(node ast.Node, declared map[string]bool) []string {
	used := map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && !declared[id.Name] {
				if _, known := importPaths[id.Name]; known {
					used[id.Name] = true
				}
			}
		}
		return true
	})
	var lines []string
	for name := range used {
		path := importPaths[name]
		if name == "newsman" {
			lines = append(lines, "newsman "+strconv.Quote(path))
		} else {
			lines = append(lines, strconv.Quote(path))
		}
	}
	sort.Strings(lines)
	return lines
}

// usedIdents are the plain identifiers a piece of code uses.
func usedIdents(node ast.Node) map[string]bool {
	used := map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			used[id.Name] = true
		}
		return true
	})
	return used
}

// goSource turns a block into the files of a package: name => content.
func goSource(b docBlock) (map[string]string, error) {
	if strings.HasPrefix(strings.TrimSpace(b.code), "package ") {
		return map[string]string{"example.go": b.code}, nil
	}
	fset := token.NewFileSet()
	var body ast.Node
	var source string
	var topLevel map[string]bool

	if file, err := parser.ParseFile(fset, "", "package p\n"+b.code, 0); err == nil && len(file.Decls) > 0 {
		// Declarations.
		body, source = file, b.code
		topLevel = map[string]bool{}
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					topLevel[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.ValueSpec:
						for _, id := range s.Names {
							topLevel[id.Name] = true
						}
					case *ast.TypeSpec:
						topLevel[s.Name.Name] = true
					}
				}
			}
		}
	} else {
		// Statements, inside a function that returns an error.
		const head = "package p\nfunc _() error {\n"
		wrapped := head + b.code + "}\n"
		file, err := parser.ParseFile(fset, "", wrapped, 0)
		if err != nil {
			return nil, err
		}
		fn := file.Decls[0].(*ast.FuncDecl)
		stmts := fn.Body.List
		// Each name a top-level statement declares is used once after it, so that a block
		// may leave a result unused.
		type insertion struct {
			at   int
			text string
		}
		var inserts []insertion
		for _, s := range stmts {
			var names []string
			switch s := s.(type) {
			case *ast.AssignStmt:
				if s.Tok == token.DEFINE {
					for _, e := range s.Lhs {
						if id, ok := e.(*ast.Ident); ok && id.Name != "_" {
							names = append(names, id.Name)
						}
					}
				}
			case *ast.DeclStmt:
				if gd, ok := s.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
					for _, spec := range gd.Specs {
						for _, id := range spec.(*ast.ValueSpec).Names {
							if id.Name != "_" {
								names = append(names, id.Name)
							}
						}
					}
				}
			}
			if len(names) > 0 {
				at := fset.Position(s.End()).Offset
				text := ""
				for _, n := range names {
					text += "; _ = " + n
				}
				inserts = append(inserts, insertion{at, text})
			}
		}
		code := wrapped
		for i := len(inserts) - 1; i >= 0; i-- {
			code = code[:inserts[i].at] + inserts[i].text + code[inserts[i].at:]
		}
		ends := len(stmts) > 0
		if ends {
			_, ends = stmts[len(stmts)-1].(*ast.ReturnStmt)
		}
		if !ends {
			code = strings.TrimSuffix(code, "}\n") + "return nil\n}\n"
		}
		body, source = file, strings.TrimPrefix(code, "package p\n")
		topLevel = map[string]bool{}
	}

	declared := declaredNames(body)
	lines := imports(body, declared)
	var b2 strings.Builder
	b2.WriteString("package p\n\n")
	if len(lines) > 0 {
		b2.WriteString("import (\n\t" + strings.Join(lines, "\n\t") + "\n)\n\n")
	}
	b2.WriteString(source)
	files := map[string]string{"example.go": b2.String()}

	used := usedIdents(body)
	var givenLines []string
	for name, line := range given {
		if used[name] && !topLevel[name] {
			givenLines = append(givenLines, line)
		}
	}
	if len(givenLines) > 0 {
		sort.Strings(givenLines)
		files["given.go"] = "package p\n\nimport (\n\t\"context\"\n\n\tnewsman \"github.com/Newsman/newsman-sdk-go\"\n)\n\n" +
			"var _ = context.Background\nvar _ *newsman.Client\n\n" + strings.Join(givenLines, "\n") + "\n"
	}
	return files, nil
}

func goCommand(t *testing.T) string {
	t.Helper()
	if root := os.Getenv("GOROOT"); root != "" {
		if path := filepath.Join(root, "bin", "go"); fileExists(path) {
			return path
		}
	}
	path, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not found")
	}
	return path
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestTheGoExamplesOfTheDocsCompile(t *testing.T) {
	var blocks []docBlock
	for _, page := range codePages(t) {
		for _, b := range blocksOf(t, page) {
			if b.lang == "go" && !slices.Contains(b.tags, "no-check") {
				blocks = append(blocks, b)
			}
		}
	}
	if len(blocks) < 20 {
		t.Fatalf("found only %d Go blocks: is the extraction broken?", len(blocks))
	}

	dir, err := os.MkdirTemp(".", "_docscheck")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	var packages []string
	where := map[string]docBlock{}
	for i, b := range blocks {
		files, err := goSource(b)
		if err != nil {
			t.Errorf("%s: the block cannot be read as Go: %v", b, err)
			continue
		}
		pkg := filepath.Join(dir, fmt.Sprintf("b%03d", i))
		if err := os.Mkdir(pkg, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(pkg, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		packages = append(packages, "./"+filepath.ToSlash(pkg))
		where[filepath.ToSlash(pkg)] = b
	}

	cmd := exec.Command(goCommand(t), append([]string{"vet"}, packages...)...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return
	}
	// Name the page of each problem, and show the code that was vetted.
	location := regexp.MustCompile(`(_docscheck[^/\s]*/b\d+)/\w+\.go:\d+`)
	failed := map[string]bool{}
	text := location.ReplaceAllStringFunc(string(out), func(m string) string {
		pkg := location.FindStringSubmatch(m)[1]
		b, ok := where[pkg]
		if !ok {
			return m
		}
		failed[pkg] = true
		return fmt.Sprintf("%s (the block of %s)", m, b)
	})
	var shown strings.Builder
	for pkg := range failed {
		code, _ := os.ReadFile(filepath.Join(pkg, "example.go"))
		for i, line := range strings.Split(string(code), "\n") {
			fmt.Fprintf(&shown, "%s/example.go:%d\t%s\n", pkg, i+1, line)
		}
	}
	t.Errorf("go vet refused examples of the docs:\n%s\n%s", text, shown.String())
}

func TestTheGoExamplesOfTheDocsAreFormatted(t *testing.T) {
	for _, page := range codePages(t) {
		for _, b := range blocksOf(t, page) {
			if b.lang != "go" || slices.Contains(b.tags, "no-check") {
				continue
			}
			formatted, err := format.Source([]byte(b.code))
			if err != nil {
				t.Errorf("%s: %v", b, err)
				continue
			}
			if string(formatted) != b.code {
				t.Errorf("%s: not formatted as gofmt formats it; gofmt gives:\n%s", b, formatted)
			}
		}
	}
}

func TestTheJSONOfTheDocsIsValid(t *testing.T) {
	for _, page := range textPages(t) {
		for _, b := range blocksOf(t, page) {
			if b.lang == "json" && !slices.Contains(b.tags, "no-check") && !json.Valid([]byte(b.code)) {
				t.Errorf("%s: the JSON is not valid", b)
			}
		}
	}
}

var markdownLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)

func TestTheLinksOfTheDocsLeadSomewhere(t *testing.T) {
	for _, page := range textPages(t) {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range markdownLink.FindAllStringSubmatch(string(data), -1) {
			target := m[1]
			if strings.Contains(target, "://") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			target, _, _ = strings.Cut(target, "#")
			if !fileExists(filepath.Join(filepath.Dir(page), target)) {
				t.Errorf("%s: the link %s leads nowhere", page, m[1])
			}
		}
	}
}

func TestTheDocsLinkOnlyToThePublicRepository(t *testing.T) {
	github := regexp.MustCompile(`https://github\.com/[^\s)>"']+`)
	for _, page := range textPages(t) {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range github.FindAllString(string(data), -1) {
			if !strings.HasPrefix(link, "https://github.com/Newsman/newsman-sdk-go") {
				t.Errorf("%s: a link to another repository: %s", page, link)
			}
		}
	}
}
