package logs

import (
	"os"
	"path/filepath"
)

// SiteLogsDir returns the directory holding a site's nginx access logs
// (access.log and its rotated access.log-YYYYMMDD.gz files) under
// siteRoot (/sites/<domain>).
//
// SpinupWP used to write them straight into <siteRoot>/logs. It now writes
// them to /var/log/spinupwp/<domain> and links that in as
// <siteRoot>/logs/nginx, leaving only WordPress's debug.log in logs/. The
// nginx directory is used when it exists; otherwise the old layout is
// assumed, for servers that haven't been moved yet.
func SiteLogsDir(siteRoot string) string {
	logsDir := filepath.Join(siteRoot, "logs")
	nginxDir := filepath.Join(logsDir, "nginx")
	if info, err := os.Stat(nginxDir); err == nil && info.IsDir() {
		return nginxDir
	}
	return logsDir
}
