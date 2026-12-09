package logs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSiteLogsDir_LegacyLayout(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := SiteLogsDir(root), filepath.Join(root, "logs"); got != want {
		t.Errorf("SiteLogsDir = %q, want %q", got, want)
	}
}

func TestSiteLogsDir_NginxSymlink(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir() // stands in for /var/log/spinupwp/<domain>
	if err := os.MkdirAll(filepath.Join(root, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "logs", "nginx")); err != nil {
		t.Fatal(err)
	}
	if got, want := SiteLogsDir(root), filepath.Join(root, "logs", "nginx"); got != want {
		t.Errorf("SiteLogsDir = %q, want %q", got, want)
	}
}

func TestSiteLogsDir_DanglingNginxSymlinkFallsBack(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "logs", "nginx")); err != nil {
		t.Fatal(err)
	}
	if got, want := SiteLogsDir(root), filepath.Join(root, "logs"); got != want {
		t.Errorf("SiteLogsDir = %q, want %q", got, want)
	}
}
