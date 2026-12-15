package scan

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// CoreChecksums are the MD5 checksums of a WordPress release's files,
// keyed by path relative to the site directory, as api.wordpress.org
// publishes them.
type CoreChecksums struct {
	Version string            `json:"version"`
	Locale  string            `json:"locale"`
	MD5     map[string]string `json:"md5"`
}

// Options are what a walk needs beyond the site directory.
type Options struct {
	// Core, when set, are the checksums of the WordPress version and
	// locale the site last had. The walk checks core files against them
	// if the site still has that version.
	Core *CoreChecksums `json:"core,omitempty"`
	// Plugins, by slug, are the checksums of the plugin versions the site
	// last had; each plugin that still has that version is checked.
	Plugins map[string]*PluginChecksums `json:"plugins,omitempty"`
	// Content makes the walk search every PHP file in wp-content and the
	// site directory for the content rules, not only the ones it reads
	// anyway and Watch.
	Content bool `json:"content,omitempty"`
	// Watch are files the content rules flagged before, which the walk
	// reads and searches again.
	Watch []string `json:"watch,omitempty"`
	// Home, when set, is the site user's home directory: the walk also
	// records its shell startup files and programs (see WalkHome).
	Home string `json:"home,omitempty"`
	// Hashes are the file hashes the last walk kept (Result.Hashes): a
	// core or plugin file that hasn't changed since isn't read again.
	Hashes map[string]FileHash `json:"hashes,omitempty"`
	// RemoveTruncatedCore makes the walk remove the leftovers of a core
	// unpacked under cut-short names once core is whole again (see
	// removeTruncatedCore).
	RemoveTruncatedCore bool `json:"remove_truncated_core,omitempty"`
}

// maxCoreModified is how many core files may differ from their checksums
// before the walk takes it for an update in progress (or checksums for
// the wrong version) and leaves the core rules out.
const maxCoreModified = 50

// maxVersionBytes is how much of wp-includes/version.php is read.
const maxVersionBytes = 64 << 10

var (
	wpVersionRe      = regexp.MustCompile(`(?m)^\s*\$wp_version\s*=\s*['"]([^'"]+)['"]\s*;`)
	wpLocalPackageRe = regexp.MustCompile(`(?m)^\s*\$wp_local_package\s*=\s*['"]([^'"]+)['"]\s*;`)
)

// readCoreVersion returns the WordPress version and package locale set in
// a site's wp-includes/version.php, or "" if there is none. The locale is
// en_US unless the package is localized.
// ReadCoreVersion returns the WordPress version and package locale in a
// site's wp-includes/version.php, as `wp core version` reads them, or ""
// if they can't be read.
func ReadCoreVersion(root string) (string, string) {
	return readCoreVersion(root)
}

func readCoreVersion(root string) (string, string) {
	b, ok := readSmallFile(root+"/wp-includes/version.php", maxVersionBytes)
	if !ok {
		return "", ""
	}
	m := wpVersionRe.FindSubmatch(b)
	if m == nil {
		return "", ""
	}
	locale := "en_US"
	if l := wpLocalPackageRe.FindSubmatch(b); l != nil {
		locale = string(l[1])
	}
	return string(m[1]), locale
}

// readSmallFile reads up to max bytes of a regular file without following
// a symlink.
func readSmallFile(full string, max int64) ([]byte, bool) {
	fd, err := syscall.Open(full, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), full)
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, max))
	return b, err == nil
}

// isCoreArea reports whether WordPress core owns p: everything in
// wp-admin and wp-includes, and the files in the site directory itself.
// wp-content is the site's own, bundled themes and plugins included.
func isCoreArea(p string) bool {
	return strings.HasPrefix(p, "wp-admin/") || strings.HasPrefix(p, "wp-includes/") || !strings.Contains(p, "/")
}

// coreRule returns the core rule a file in the core area breaks, if any:
// RuleCoreModified for a core file that differs from its checksum,
// RuleCoreUnknown for a file core doesn't have in wp-admin or wp-includes,
// or a PHP file it doesn't have in the site directory, and
// RuleCoreTruncated for a core file unpacked under a cut-short name. wp-config.php is
// the site's own. readMD5 hashes the file; it's only called for core
// files.
func coreRule(p string, sums map[string]string, readMD5 func() (string, bool)) string {
	want, known := sums[p]
	if known {
		if got, ok := readMD5(); !ok || got != want {
			return RuleCoreModified
		}
		return ""
	}
	if strings.Contains(p, "/") || (isPHP(path.Base(p)) && p != "wp-config.php") {
		if truncatedCoreFile(p, sums, readMD5) {
			return RuleCoreTruncated
		}
		return RuleCoreUnknown
	}
	return ""
}

// truncatedNameLen is how long a path relative to the site directory is
// when it was cut to the 100 bytes of a tar header's name field, which
// starts with "wordpress/".
const truncatedNameLen = 100 - len("wordpress/")

// truncatedCoreFile reports whether p is a core file whose name was cut
// short when WordPress was unpacked. wordpress.org's tarballs keep names
// over 100 bytes in pax headers (since 6.7.2), which PHP's PharData, and
// so `wp core download` up to wp-cli 2.12, ignore: each such file lands
// under its first 100 bytes, and the last one of those that share them
// wins. So p is that long, starts a longer core path, and holds exactly
// that core file.
func truncatedCoreFile(p string, sums map[string]string, readMD5 func() (string, bool)) bool {
	if len(p) != truncatedNameLen {
		return false
	}
	var got string
	for full, want := range sums {
		if len(full) <= len(p) || !strings.HasPrefix(full, p) {
			continue
		}
		if got == "" {
			var ok bool
			if got, ok = readMD5(); !ok {
				return false
			}
		}
		if got == want {
			return true
		}
	}
	return false
}

// fileMD5 returns a regular file's MD5, without following a symlink.
func fileMD5(full string) (string, bool) {
	fd, err := syscall.Open(full, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	f := os.NewFile(uintptr(fd), full)
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > maxHashBytes {
		return "", false
	}
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// removeTruncatedCore removes the core-truncated files that are only
// leftovers: core was reinstalled or updated since it was unpacked under
// cut-short names, so every core file whose name starts with the cut-short
// one is there under its full name and matches its checksum. A site still
// missing one of them keeps its finding, since only reinstalling core
// fixes it. Only the site owner's regular files are removed, and each is
// checked again just before.
func (res *Result) removeTruncatedCore(root string, ownerUID uint32, sums map[string]string, verified map[string]bool) {
	kept := res.Entries[:0]
	for _, e := range res.Entries {
		if e.Checksum != RuleCoreTruncated || e.Dir || e.Symlink != "" || e.UID != ownerUID || !coreWhole(e.Path, sums, verified) {
			kept = append(kept, e)
			continue
		}
		if err := removeCoreCopy(filepath.Join(root, filepath.FromSlash(e.Path)), e.Path, sums); err != nil {
			res.RemoveErrors = append(res.RemoveErrors, e.Path+": "+err.Error())
			kept = append(kept, e)
			continue
		}
		res.Removed = append(res.Removed, e.Path)
	}
	res.Entries = kept
}

// coreWhole reports whether every core file whose path starts with the
// cut-short path p is there under its full name and matches its checksum.
func coreWhole(p string, sums map[string]string, verified map[string]bool) bool {
	found := false
	for full := range sums {
		if len(full) <= len(p) || !strings.HasPrefix(full, p) {
			continue
		}
		if !verified[full] {
			return false
		}
		found = true
	}
	return found
}

// removeCoreCopy removes the file at full, the cut-short copy p of a core
// file, if it still holds one of the core files its name cuts short.
func removeCoreCopy(full, p string, sums map[string]string) error {
	got, ok := fileMD5(full)
	if !ok {
		return errors.New("can't read it")
	}
	for f, want := range sums {
		if len(f) > len(p) && strings.HasPrefix(f, p) && got == want {
			return os.Remove(full)
		}
	}
	return errors.New("it no longer holds a core file")
}
