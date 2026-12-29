package wpcli

import "testing"

func TestParseViestiStatus(t *testing.T) {
	s, err := ParseViestiStatus("Notice: something\n" + `{"enabled":true,"connected":true,"site":{"id":"abc"},"other_mail_plugins":["mailgun"],"wp_mail_replaced_by":"x.php","queue":{"count":0},"last_error":null}` + "\n")
	if err != nil || !s.Enabled || s.Site == nil || s.Site.ID != "abc" || len(s.OtherMailPlugins) != 1 || s.WPMailReplacedBy != "x.php" {
		t.Errorf("status = %+v, %v", s, err)
	}
	for _, out := range []string{"", "---\nversion: 0.2.0"} {
		if _, err := ParseViestiStatus(out); err == nil {
			t.Errorf("no error for %q", out)
		}
	}
}
