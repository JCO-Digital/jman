package wpcli

import (
	"os/exec"
	"strings"
	"testing"
)

// phpOutput runs a PHP script, skipping the test where PHP isn't installed.
func phpOutput(t *testing.T, script string) string {
	t.Helper()
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php not installed")
	}
	cmd := exec.Command(php)
	cmd.Stdin = strings.NewReader("<?php\n" + script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("php: %v\n%s", err, out)
	}
	return string(out)
}

// A slug list built without the theme isn't left in the cache.
func TestPolylangSlugsPHP(t *testing.T) {
	out := phpOutput(t, `
class WP_CLI { public static $hooks = []; public static function add_wp_hook($tag, $fn, $prio = 10, $args = 1) { self::$hooks[$tag] = $fn; } }
$transients = ['pll_translated_slugs' => 'incomplete', 'other' => 'kept'];
function delete_transient($name) { global $transients; unset($transients[$name]); }
`+polylangSlugsPHP+`
echo implode(',', array_keys(WP_CLI::$hooks)), "\n", implode(',', array_keys($transients)), "\n";
(WP_CLI::$hooks['set_transient_pll_translated_slugs'])('incomplete', 0, 'pll_translated_slugs');
echo implode(',', array_keys($transients)), "\n";
`)
	want := "set_transient_pll_translated_slugs\npll_translated_slugs,other\nother\n"
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}

	// Old WP-CLI versions have no add_wp_hook.
	if out := phpOutput(t, "class WP_CLI {}\n"+polylangSlugsPHP+"\necho 'ok';"); out != "ok" {
		t.Errorf("without add_wp_hook: %q", out)
	}
}

// The reset clears the rewrite rules and Polylang's slugs, on every site
// of a network.
func TestResetRewriteRulesPHP(t *testing.T) {
	const stubs = `
$blog = 1; $log = [];
function delete_option($name) { global $blog, $log; $log[] = "$blog:$name"; }
function delete_transient($name) { global $blog, $log; $log[] = "$blog:transient:$name"; }
function switch_to_blog($id) { global $blog; $blog = $id; }
function restore_current_blog() { global $blog; $blog = 1; }
function get_sites($args) { return [1, 2]; }
`
	site := func(id string) string {
		return id + ":transient:pll_translated_slugs " + id + ":_transient_pll_translated_slugs " + id + ":rewrite_rules"
	}
	for multisite, want := range map[string]string{"false": site("1"), "true": site("1") + " " + site("2")} {
		out := phpOutput(t, stubs+"function is_multisite() { return "+multisite+"; }\n"+resetRewriteRulesPHP+"\necho implode(' ', $log);")
		if out != want {
			t.Errorf("multisite %s: deleted %q, want %q", multisite, out, want)
		}
	}
}
