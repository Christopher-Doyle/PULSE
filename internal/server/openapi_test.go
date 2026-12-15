package server

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// notYetImplemented lists documented operations whose handlers have not
// landed yet. It must be empty at release.
var notYetImplemented = map[string]bool{
	"GET /api/v1/service-targets":             true,
	"PUT /api/v1/service-targets/{id}":        true,
	"DELETE /api/v1/service-targets/{id}":     true,
	"GET /api/v1/service-targets/{id}/checks": true,
}

var httpMethods = map[string]bool{"get": true, "put": true, "post": true, "patch": true, "delete": true}

// documentedOperations reads "METHOD /path" pairs from the paths section of
// docs/api/openapi.yaml by indentation: paths at two spaces, methods at four.
func documentedOperations(t *testing.T) []string {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var ops []string
	inPaths, path := false, ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			inPaths = false
		case inPaths && strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":"):
			path = strings.TrimSuffix(strings.TrimSpace(line), ":")
		case inPaths && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     "):
			m := strings.TrimSuffix(strings.TrimSpace(line), ":")
			if httpMethods[m] && path != "" {
				ops = append(ops, strings.ToUpper(m)+" "+path)
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return ops
}

var handleRE = regexp.MustCompile(`m\.Handle\("([A-Z]+ /[^"]*)"`)

// registeredOperations reads the routes registered in server.go.
func registeredOperations(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, m := range handleRE.FindAllStringSubmatch(string(src), -1) {
		ops = append(ops, m[1])
	}
	return ops
}

// TestOpenAPIMatchesRoutes keeps docs/api/openapi.yaml and the router in
// step: every route is documented and every documented operation exists.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	doc := documentedOperations(t)
	routes := registeredOperations(t)
	if len(doc) < 20 || len(routes) < 20 {
		t.Fatalf("parsed too little: %d documented, %d routes", len(doc), len(routes))
	}
	for _, r := range routes {
		if !slices.Contains(doc, r) {
			t.Errorf("route %q is not documented in openapi.yaml", r)
		}
	}
	for op := range notYetImplemented {
		if !slices.Contains(doc, op) {
			t.Errorf("notYetImplemented lists %q, which is not documented", op)
		}
	}
	for _, d := range doc {
		if !slices.Contains(routes, d) && !notYetImplemented[d] {
			t.Errorf("openapi.yaml documents %q but no route serves it", d)
		}
		if slices.Contains(routes, d) && notYetImplemented[d] {
			t.Errorf("%q is implemented now; remove it from notYetImplemented", d)
		}
	}
}
