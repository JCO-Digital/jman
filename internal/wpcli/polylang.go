package wpcli

// polylangSlugsPHP runs through wp-cli's --exec and keeps Polylang Pro
// from caching an incomplete list of translated URL slugs.
//
// Polylang Pro caches the slugs of every post type and taxonomy in the
// pll_translated_slugs transient, without an expiry, and builds the list
// in whichever request finds it missing, such as the first one after a
// core update has flushed the object cache. When that request is wp-cli
// with --skip-themes, what the theme registers is left out, and the
// site's translated URLs 404 from the next time the rewrite rules are
// built: /uutiset/ becomes /news/. So a list built here is deleted again,
// and the next page load builds a complete one.
//
// It only acts on a list this process stores: one that's already cached
// stays. It must not fail on old WP-CLI versions without add_wp_hook.
const polylangSlugsPHP = `if (method_exists('WP_CLI', 'add_wp_hook')) { WP_CLI::add_wp_hook('set_transient_pll_translated_slugs', function () { ` +
	`delete_transient('pll_translated_slugs'); }); }`

// PolylangSlugsArg is the wp-cli global argument for every call that loads
// plugins but skips themes; see polylangSlugsPHP.
func PolylangSlugsArg() string {
	return "--exec=" + polylangSlugsPHP
}
