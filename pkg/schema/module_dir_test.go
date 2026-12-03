package schema

import (
	"os"
	"path/filepath"
	"testing"
)

// Comment directives are read from source, so a package inside a Go module
// must resolve to its directory from anywhere in the module.
func TestModuleDir(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "cmd", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		from, pkg, want string
	}{
		{root, "example.com/app/models/tenant", filepath.Join(root, "models", "tenant")},
		{sub, "example.com/app/models", filepath.Join(root, "models")},
		{root, "example.com/app", root},
		{root, "example.com/application/models", ""},
		{root, "other.org/models", ""},
	} {
		got, ok := moduleDir(tc.from, tc.pkg)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("moduleDir(%s, %s) = %q, %t; want %q", tc.from, tc.pkg, got, ok, tc.want)
		}
	}
}
