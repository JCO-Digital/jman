package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	multisiteRe        = regexp.MustCompile(`(?i)define\s*\(\s*['"]MULTISITE['"]\s*,\s*(true|false)\s*\)`)
	disallowFileModsRe = regexp.MustCompile(`(?i)define\s*\(\s*['"]DISALLOW_FILE_MODS['"]\s*,\s*(true|false)\s*\)`)
	autoUpdateCoreRe   = regexp.MustCompile(`(?i)define\s*\(\s*['"]WP_AUTO_UPDATE_CORE['"]\s*,\s*(true|false|['"](?:minor|true|false)['"])\s*\)`)
	updaterDisabledRe  = regexp.MustCompile(`(?i)define\s*\(\s*['"]AUTOMATIC_UPDATER_DISABLED['"]\s*,\s*(true|false)\s*\)`)
	blockCommentRe     = regexp.MustCompile(`(?s)/\*.*?\*/`)
	environmentTypeRe  = regexp.MustCompile(`(?is)\bdefine\s*\(\s*['"]WP_ENVIRONMENT_TYPE['"]\s*,\s*(.*?)\s*\)\s*;`)
	stringLiteralRe    = regexp.MustCompile(`^(?:'([^'\\]*)'|"([^"\\$]*)")$`)
)

// WpFlags are the wp-config.php constants the agent reports.
type WpFlags struct {
	IsMultisite      bool
	DisallowFileMods bool
	// AutoUpdateCore is WordPress's core auto-update setting: "disabled"
	// (AUTOMATIC_UPDATER_DISABLED), the WP_AUTO_UPDATE_CORE value ("true",
	// "false" or "minor"), or "default" if neither is set.
	AutoUpdateCore string
	// EnvironmentType is the WP_ENVIRONMENT_TYPE string set in
	// wp-config.php, "" if it isn't set there. EnvironmentComputed is set
	// when it's set to something else than one string (an expression, or
	// more than one define), so its value isn't known.
	EnvironmentType     string
	EnvironmentComputed bool
}

// CollectWpFlags reads wp-config.php in the given site path and reports the
// MULTISITE, DISALLOW_FILE_MODS, WP_AUTO_UPDATE_CORE and
// AUTOMATIC_UPDATER_DISABLED constants. This is a best-effort regex parse —
// sites that set these constants indirectly (e.g. via an included file, or
// a computed expression rather than a literal) won't be detected and will
// report the defaults. The core auto-update setting can also be changed in
// wp-admin (the auto_update_core_major option), which this doesn't see.
func CollectWpFlags(sitePath string) (WpFlags, error) {
	content, err := os.ReadFile(filepath.Join(sitePath, "wp-config.php"))
	if err != nil {
		return WpFlags{}, fmt.Errorf("failed to read wp-config.php: %w", err)
	}
	return parseWpFlags(content), nil
}

func parseWpFlags(content []byte) WpFlags {
	flags := WpFlags{AutoUpdateCore: "default"}
	if m := multisiteRe.FindSubmatch(content); m != nil {
		flags.IsMultisite = strings.EqualFold(string(m[1]), "true")
	}
	if m := disallowFileModsRe.FindSubmatch(content); m != nil {
		flags.DisallowFileMods = strings.EqualFold(string(m[1]), "true")
	}
	if m := autoUpdateCoreRe.FindSubmatch(content); m != nil {
		flags.AutoUpdateCore = strings.ToLower(strings.Trim(string(m[1]), `'"`))
	}
	if m := updaterDisabledRe.FindSubmatch(content); m != nil && strings.EqualFold(string(m[1]), "true") {
		flags.AutoUpdateCore = "disabled"
	}
	flags.EnvironmentType, flags.EnvironmentComputed = parseEnvironmentType(content)
	return flags
}

// parseEnvironmentType returns the WP_ENVIRONMENT_TYPE that wp-config.php
// defines, skipping commented-out defines. It reports computed for a value
// that isn't a plain string, or more than one define (e.g. one per branch
// of an if), since which applies isn't known without running the file.
func parseEnvironmentType(content []byte) (value string, computed bool) {
	src := blockCommentRe.ReplaceAllStringFunc(string(content), func(c string) string {
		// Keep the line breaks, so a line comment check below still sees
		// where each line starts.
		return strings.Repeat("\n", strings.Count(c, "\n"))
	})
	var values []string
	for _, m := range environmentTypeRe.FindAllStringSubmatchIndex(src, -1) {
		lineStart := strings.LastIndex(src[:m[0]], "\n") + 1
		if inLineComment(src[lineStart:m[0]]) {
			continue
		}
		values = append(values, src[m[2]:m[3]])
	}
	switch len(values) {
	case 0:
		return "", false
	case 1:
		if lit := stringLiteralRe.FindStringSubmatch(values[0]); lit != nil {
			return lit[1] + lit[2], false
		}
	}
	return "", true
}

// inLineComment reports whether the end of a line's start is inside a //
// or # comment, ignoring those characters in quoted strings (a URL).
func inLineComment(lineStart string) bool {
	var quote byte
	for i := 0; i < len(lineStart); i++ {
		c := lineStart[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '#', c == '/' && i+1 < len(lineStart) && lineStart[i+1] == '/':
			return true
		}
	}
	return false
}
