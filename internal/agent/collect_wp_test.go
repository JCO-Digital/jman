package agent

import "testing"

func TestParseWpFlagsAutoUpdateCore(t *testing.T) {
	cases := []struct {
		config, want string
	}{
		{`<?php define('DB_NAME', 'x');`, "default"},
		{`define( 'WP_AUTO_UPDATE_CORE', true );`, "true"},
		{`define('WP_AUTO_UPDATE_CORE', false);`, "false"},
		{`define("WP_AUTO_UPDATE_CORE", 'minor');`, "minor"},
		{`define('WP_AUTO_UPDATE_CORE', 'true');`, "true"},
		// AUTOMATIC_UPDATER_DISABLED turns every automatic update off.
		{"define('WP_AUTO_UPDATE_CORE', true);\ndefine('AUTOMATIC_UPDATER_DISABLED', true);", "disabled"},
		{`define('AUTOMATIC_UPDATER_DISABLED', false);`, "default"},
	}
	for _, c := range cases {
		if got := parseWpFlags([]byte(c.config)).AutoUpdateCore; got != c.want {
			t.Errorf("%q: AutoUpdateCore = %q, want %q", c.config, got, c.want)
		}
	}

	flags := parseWpFlags([]byte(`define('MULTISITE', true); define('DISALLOW_FILE_MODS', true);`))
	if !flags.IsMultisite || !flags.DisallowFileMods {
		t.Errorf("flags = %+v", flags)
	}
}

func TestParseWpFlagsEnvironmentType(t *testing.T) {
	cases := []struct {
		config   string
		want     string
		computed bool
	}{
		{`<?php define('DB_NAME', 'x');`, "", false},
		{`define( 'WP_ENVIRONMENT_TYPE', 'staging' );`, "staging", false},
		{`define("WP_ENVIRONMENT_TYPE", "development");`, "development", false},
		{"define(\n\t'WP_ENVIRONMENT_TYPE',\n\t'local'\n);", "local", false},
		// WordPress treats an unknown value as production; it's reported
		// as it is.
		{`define('WP_ENVIRONMENT_TYPE', 'prod');`, "prod", false},
		// Commented out.
		{"// define('WP_ENVIRONMENT_TYPE', 'staging');", "", false},
		{"# define('WP_ENVIRONMENT_TYPE', 'staging');", "", false},
		{"/*\ndefine('WP_ENVIRONMENT_TYPE', 'staging');\n*/\ndefine('WP_ENVIRONMENT_TYPE', 'production');", "production", false},
		// A URL earlier on the line isn't a comment before the define.
		{"define('WP_HOME', 'https://example.com'); define('WP_ENVIRONMENT_TYPE', 'staging');", "staging", false},
		{"define('WP_HOME', 'https://example.com'); // define('WP_ENVIRONMENT_TYPE', 'staging');", "", false},
		// Computed or conditional.
		{`define('WP_ENVIRONMENT_TYPE', getenv('WP_ENV') ?: 'production');`, "", true},
		{`define('WP_ENVIRONMENT_TYPE', "$env");`, "", true},
		{"if ($x) {\n define('WP_ENVIRONMENT_TYPE', 'staging');\n} else {\n define('WP_ENVIRONMENT_TYPE', 'production');\n}", "", true},
	}
	for _, c := range cases {
		flags := parseWpFlags([]byte(c.config))
		if flags.EnvironmentType != c.want || flags.EnvironmentComputed != c.computed {
			t.Errorf("%q: environment = %q (computed %t), want %q (computed %t)", c.config, flags.EnvironmentType, flags.EnvironmentComputed, c.want, c.computed)
		}
	}
}
