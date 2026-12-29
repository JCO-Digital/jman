<?php
// Prints how a site sends mail as one JSON object (models.SiteMail). Run by
// `wp eval` with plugins skipped, so it reads the plugins' settings straight
// from the database and constants.
//
// It only reads. Provider keys and passwords must never be printed: for those
// it only says whether one is set.
//
// Must run on any PHP version a site may have, so no recent syntax.

global $wpdb;
$constant = function ($name) {
	return defined($name) ? constant($name) : null;
};
$network = is_multisite() ? array_keys((array) get_site_option('active_sitewide_plugins', array())) : array();
$folder = function ($file) {
	$parts = explode('/', (string) $file);
	return basename($parts[0], '.php');
};

$read_blog = function () use ($wpdb, $constant, $network, $folder) {
	$active = array_values(array_unique(array_map($folder, array_merge((array) get_option('active_plugins', array()), $network))));
	$blog = array('url' => get_option('home'), 'plugins' => $active, 'mailers' => array(), 'senders' => array(), 'errors' => array());
	$sender = function ($source, $address, $name = '') use (&$blog) {
		$address = trim(str_replace(array('{admin_email}', '[_site_admin_email]'), get_option('admin_email'), (string) $address));
		if ($address !== '') {
			$blog['senders'][$source . ' ' . $address] = array('source' => $source, 'address' => $address, 'name' => trim((string) $name));
		}
	};

	$host = (string) parse_url(network_home_url(), PHP_URL_HOST);
	$sender('wordpress', 'wordpress@' . preg_replace('/^www\./', '', $host));

	if (in_array('smtp2go', $active, true)) {
		$constants = (bool) $constant('SMTP2GO_USE_CONSTANTS');
		$key = $constants && defined('SMTP2GO_API_KEY') ? $constant('SMTP2GO_API_KEY') : get_option('smtp2go_api_key');
		$region = $constants && defined('SMTP2GO_API_REGION') ? $constant('SMTP2GO_API_REGION') : get_option('smtp2go_api_region');
		$blog['mailers'][] = array(
			'plugin' => 'smtp2go',
			'enabled' => (bool) get_option('smtp2go_enabled'),
			'has_key' => !empty($key),
			'method' => 'api',
			'region' => (string) $region,
			'force_from' => (bool) get_option('smtp2go_force_from_address'),
		);
		$sender('smtp2go', get_option('smtp2go_from_address'), get_option('smtp2go_from_name'));
	}

	if (in_array('mailgun', $active, true)) {
		$options = (array) get_option('mailgun', array());
		$setting = function ($name, $option) use ($constant, $options) {
			$value = $constant($name);
			return $value ? $value : (isset($options[$option]) ? $options[$option] : '');
		};
		$api = (bool) $setting('MAILGUN_USEAPI', 'useAPI');
		$secret = $api ? $setting('MAILGUN_APIKEY', 'apiKey') : $setting('MAILGUN_PASSWORD', 'password');
		$blog['mailers'][] = array(
			'plugin' => 'mailgun',
			'enabled' => true,
			'has_key' => !empty($secret),
			'method' => $api ? 'api' : 'smtp',
			'region' => (string) $setting('MAILGUN_REGION', 'region'),
			'domain' => (string) $setting('MAILGUN_DOMAIN', 'domain'),
			'force_from' => !empty($options['override-from']) && !empty($options['from-address']),
		);
		// The plugin prefers the constant, unless the setting is forced.
		$from = isset($options['from-address']) ? $options['from-address'] : '';
		if (empty($options['override-from']) && $constant('MAILGUN_FROM_ADDRESS')) {
			$from = $constant('MAILGUN_FROM_ADDRESS');
		}
		$name = $constant('MAILGUN_FROM_NAME');
		$sender('mailgun', $from, $name ? $name : (isset($options['from-name']) ? $options['from-name'] : ''));
	}

	if (in_array('jcore-viesti', $active, true)) {
		$options = (array) get_site_option('jcore_viesti_settings', array());
		$blog['viesti'] = array(
			'enabled' => !empty($options['enabled']),
			'has_key' => (bool) $constant('JCORE_VIESTI_KEY') || !empty($options['key']),
		);
	}

	foreach (array('wp-mail-smtp', 'wp-mail-smtp-pro') as $slug) {
		if (in_array($slug, $active, true)) {
			$options = (array) get_option('wp_mail_smtp', array());
			$mail = isset($options['mail']) ? (array) $options['mail'] : array();
			$blog['mailers'][] = array(
				'plugin' => $slug,
				'enabled' => true,
				'has_key' => true,
				'method' => isset($mail['mailer']) ? (string) $mail['mailer'] : '',
				'force_from' => !empty($mail['from_email_force']) && !empty($mail['from_email']),
			);
			$sender($slug, isset($mail['from_email']) ? $mail['from_email'] : '');
		}
	}

	if (in_array('woocommerce', $active, true)) {
		$sender('woocommerce', get_option('woocommerce_email_from_address'));
	}

	if (in_array('gravityforms', $active, true)) {
		$rows = $wpdb->get_col("SELECT m.notifications FROM {$wpdb->prefix}gf_form_meta m JOIN {$wpdb->prefix}gf_form f ON f.id = m.form_id WHERE f.is_active = 1 AND f.is_trash = 0");
		if ($wpdb->last_error) {
			$blog['errors'][] = 'gravityforms: ' . $wpdb->last_error;
		}
		foreach ((array) $rows as $row) {
			foreach ((array) json_decode((string) $row, true) as $n) {
				if (is_array($n) && (!isset($n['isActive']) || $n['isActive'])) {
					// Gravity Forms uses the admin's address when it's empty.
					$sender('gravityforms', empty($n['from']) ? '{admin_email}' : $n['from']);
				}
			}
		}
	}

	if (in_array('contact-form-7', $active, true)) {
		$rows = $wpdb->get_results("SELECT m.meta_key, m.meta_value FROM {$wpdb->postmeta} m JOIN {$wpdb->posts} p ON p.ID = m.post_id WHERE p.post_type = 'wpcf7_contact_form' AND p.post_status = 'publish' AND m.meta_key IN ('_mail', '_mail_2')", ARRAY_N);
		foreach ((array) $rows as $row) {
			$mail = is_serialized($row[1]) ? @unserialize($row[1], array('allowed_classes' => false)) : null;
			if (is_array($mail) && isset($mail['sender']) && ($row[0] === '_mail' || !empty($mail['active']))) {
				$sender('contact-form-7', $mail['sender']);
			}
		}
	}

	$blog['senders'] = array_values($blog['senders']);
	return $blog;
};

$out = array('multisite' => is_multisite(), 'blogs' => array(), 'blog_count' => 1, 'code' => array(), 'code_partial' => false);
$dirs = array(WPMU_PLUGIN_DIR);
if (is_multisite()) {
	$ids = get_sites(array('fields' => 'ids', 'number' => 100, 'archived' => 0, 'deleted' => 0, 'spam' => 0));
	$out['blog_count'] = (int) get_sites(array('count' => true, 'archived' => 0, 'deleted' => 0, 'spam' => 0));
	foreach ($ids as $id) {
		switch_to_blog($id);
		$out['blogs'][] = $read_blog();
		$dirs[] = get_stylesheet_directory();
		$dirs[] = get_template_directory();
		restore_current_blog();
	}
} else {
	$out['blogs'][] = $read_blog();
	$dirs[] = get_stylesheet_directory();
	$dirs[] = get_template_directory();
}

// Our own code (must-use plugins and themes) that sets the sender or the
// mailer. Only the file names are reported.
$stop = microtime(true) + 10;
$files = 0;
foreach (array_unique($dirs) as $dir) {
	if (!is_dir($dir)) {
		continue;
	}
	$tree = new RecursiveIteratorIterator(new RecursiveCallbackFilterIterator(
		new RecursiveDirectoryIterator($dir, FilesystemIterator::SKIP_DOTS),
		function ($f) {
			return !in_array($f->getFilename(), array('vendor', 'node_modules', '.git'), true);
		}
	), RecursiveIteratorIterator::LEAVES_ONLY, RecursiveIteratorIterator::CATCH_GET_CHILD);
	foreach ($tree as $f) {
		if ($f->getExtension() !== 'php' || $f->getSize() > 524288 || !$f->isReadable()) {
			continue;
		}
		if (++$files > 5000 || microtime(true) > $stop) {
			$out['code_partial'] = true;
			break 2;
		}
		if (preg_match('/[\'"](wp_mail_from|pre_wp_mail|phpmailer_init)[\'"]|[\'"]From:/i', (string) file_get_contents($f->getPathname()))) {
			$out['code'][] = ltrim(str_replace(WP_CONTENT_DIR, '', $f->getPathname()), '/');
		}
	}
}

// After any notice printed while WordPress loaded.
echo PHP_EOL, 'JMAN-MAIL:', json_encode($out, JSON_PARTIAL_OUTPUT_ON_ERROR), PHP_EOL;
