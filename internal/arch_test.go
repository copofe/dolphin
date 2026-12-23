package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "dolphin/"

// allowedInternalDeps encodes the canonical acyclic dependency DAG under internal/.
// Every internal package not listed explicitly as a vendor driver must only import
// from its declared allowed set, preventing layer inversions and cross-package coupling.
var allowedInternalDeps = map[string][]string{
	// Zero-dependency leaf packages.
	"internal/config":    {},
	"internal/httpx":     {},
	"internal/media":     {},
	"internal/secure":    {},
	"internal/store":     {},
	"internal/telemetry": {},

	// Single-dependency infrastructure packages.
	"internal/upstream": {"internal/telemetry"},
	"internal/usage":    {"internal/store"},

	// Driver contract & built-in registry.
	"internal/driver": {"catalog", "internal/media", "internal/upstream"},

	// Plugin runtime: never depends on server, runtime, store, or media.
	"internal/plugin": {"internal/config", "internal/driver", "internal/httpx", "internal/upstream"},

	// Hot-path scheduling & snapshot runtime: never depends on server or plugin.
	"internal/runtime": {
		"internal/driver",
		"internal/httpx",
		"internal/media",
		"internal/secure",
		"internal/store",
		"internal/upstream",
	},

	// HTTP/WS server & admin API: never imports individual vendor driver subpackages directly.
	"internal/server": {
		"internal/config",
		"internal/driver",
		"internal/driver/builtin",
		"internal/httpx",
		"internal/media",
		"internal/plugin",
		"internal/runtime",
		"internal/secure",
		"internal/store",
		"internal/telemetry",
		"internal/upstream",
		"internal/usage",
		"web",
	},
}

var allowedVendorDriverDeps = []string{
	"internal/driver",
	"internal/media",
	"internal/upstream",
}

func TestInternalDependencyBoundaries(t *testing.T) {
	fset := token.NewFileSet()

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}

		dir := filepath.ToSlash(filepath.Dir(path))
		if dir == "." {
			return nil
		}
		pkg := "internal/" + dir

		if pkg != "internal/driver/builtin" && !strings.HasPrefix(pkg, "internal/driver/") {
			if _, ok := allowedInternalDeps[pkg]; !ok {
				t.Errorf("unregistered internal package %s in %s — add it to allowedInternalDeps in internal/arch_test.go", pkg, path)
				return nil
			}
		}

		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}

		for _, imp := range file.Imports {
			importPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil || !strings.HasPrefix(importPath, modulePrefix) {
				continue
			}
			dep := strings.TrimPrefix(importPath, modulePrefix)

			if pkg == "internal/driver/builtin" {
				if dep == "internal/driver" || dep == "internal/upstream" || strings.HasPrefix(dep, "internal/driver/") {
					continue
				}
				t.Errorf("%s (%s) imports forbidden package %s", path, pkg, dep)
				continue
			}

			if strings.HasPrefix(pkg, "internal/driver/") {
				if !slices.Contains(allowedVendorDriverDeps, dep) {
					t.Errorf("vendor driver %s (%s) imports forbidden package %s (allowed: %v)", path, pkg, dep, allowedVendorDriverDeps)
				}
				continue
			}

			allowed, ok := allowedInternalDeps[pkg]
			if !ok {
				t.Errorf("unregistered internal package %s in %s — add it to allowedInternalDeps in internal/arch_test.go", pkg, path)
				continue
			}
			if !slices.Contains(allowed, dep) {
				t.Errorf("%s (%s) imports forbidden package %s (allowed: %v)", path, pkg, dep, allowed)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/: %v", err)
	}
}

func TestNoLegacyArch2Files(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "arch2_") {
			t.Errorf("legacy arch2_* file should not exist: internal/%s", filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/: %v", err)
	}
}

func TestServerBusinessLayerVendorAgnostic(t *testing.T) {
	entries, err := os.ReadDir("server")
	if err != nil {
		t.Fatalf("read internal/server: %v", err)
	}
	forbiddenVendors := []string{
		`"mimo"`,
		`"volcengine"`,
		`"minimax"`,
		`"aliyun"`,
		`"tencent"`,
		`"baidu"`,
		`"huawei"`,
		`"openai"`,
		`"openai_compat"`,
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "business_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("server", name))
		if err != nil {
			t.Fatalf("read server/%s: %v", name, err)
		}
		text := string(raw)
		for _, vendor := range forbiddenVendors {
			if strings.Contains(text, vendor) {
				t.Errorf("internal/server/%s hardcodes vendor ID %s; express behavior via driver/model capabilities instead", name, vendor)
			}
		}
	}
}
