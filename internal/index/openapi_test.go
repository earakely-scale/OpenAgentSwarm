package index

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the site's copy of the OpenAPI document from these types")

// siteCopy is the document the site's reference pages render, which must be this one.
var siteCopy = filepath.Join("..", "..", "web", "lib", "openapi.json")

func TestOpenAPISiteCopy(t *testing.T) {
	doc := OpenAPI()
	var v map[string]any
	if err := json.Unmarshal(doc, &v); err != nil || v["openapi"] != "3.1.0" {
		t.Fatalf("the document isn't OpenAPI 3.1 JSON: %v", err)
	}
	if *update {
		if err := os.WriteFile(siteCopy, doc, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	have, err := os.ReadFile(siteCopy)
	if err != nil || !bytes.Equal(have, doc) {
		t.Fatalf("%s isn't the document these types make (%v); run go test ./internal/index -run TestOpenAPISiteCopy -update", siteCopy, err)
	}
}

// TestOpenAPIDescribesOnlyWhatIsThere fails on a description left behind by a field or type that's gone.
func TestOpenAPIDescribesOnlyWhatIsThere(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `json:"properties"`
				AllOf      []struct {
					Properties map[string]any `json:"properties"`
				} `json:"allOf"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	for name := range typeDocs {
		if _, ok := doc.Components.Schemas[name]; !ok {
			t.Errorf("typeDocs describes %s, which no route's answer holds", name)
		}
	}
	for key := range fieldDocs {
		name, field, _ := strings.Cut(key, ".")
		s := doc.Components.Schemas[name]
		_, ok := s.Properties[field]
		for _, part := range s.AllOf {
			_, in := part.Properties[field]
			ok = ok || in
		}
		if !ok {
			t.Errorf("fieldDocs describes %s, which its type doesn't have", key)
		}
	}
}

// muxPatterns are the patterns Handler registers, read from its source: every call to HandleFunc or Handle with a
// literal pattern.
func muxPatterns(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	var out []string
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			lit, isLit := call.Args[0].(*ast.BasicLit)
			if ok && isLit && lit.Kind == token.STRING && (sel.Sel.Name == "HandleFunc" || sel.Sel.Name == "Handle") {
				p, _ := strconv.Unquote(lit.Value)
				out = append(out, p)
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

func specPaths(t *testing.T) map[string]map[string]any {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Paths
}

// TestOpenAPIListsEveryRoute holds the document to the routes Handler serves: each one, and no other.
func TestOpenAPIListsEveryRoute(t *testing.T) {
	served := map[string]bool{}
	for _, p := range muxPatterns(t) {
		method, path, ok := strings.Cut(p, " ")
		if !ok || method != "GET" {
			t.Errorf("Handler serves %q, which the document can't describe as a GET", p)
			continue
		}
		served[path] = true
	}
	if len(served) < 20 {
		t.Fatalf("found only %d routes in Handler's source: %v", len(served), served)
	}
	paths := specPaths(t)
	for p := range served {
		if paths[p]["get"] == nil {
			t.Errorf("Handler serves GET %s, which the document doesn't list", p)
		}
	}
	for p := range paths {
		if !served[p] {
			t.Errorf("the document lists %s, which Handler doesn't serve", p)
		}
	}
}

var pathParam = regexp.MustCompile(`\{[a-z]+\}`)

// TestOpenAPIPathsReachTheirHandlers asks an empty index for every path the document lists, its parameters filled
// in: each reaches its route, which says what it lacks, rather than the mux's own not-found.
func TestOpenAPIPathsReachTheirHandlers(t *testing.T) {
	x := quiet(New(t.TempDir(), func() ([]string, error) { return nil, nil }))
	h := x.Handler()
	for p := range specPaths(t) {
		u := pathParam.ReplaceAllString(p, "x1") + "?host=h&handle=x1&to=abc1234&path=a"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", u, nil))
		body, _ := io.ReadAll(rec.Body)
		if strings.HasPrefix(string(body), "404 page not found") {
			t.Errorf("%s: no route answered %s", p, u)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "*" && rec.Code == 200 {
			t.Errorf("%s answers without CORS", p)
		}
	}
}
