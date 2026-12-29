package wpcli

import (
	"strings"
	"testing"
)

func TestParseMailSetup(t *testing.T) {
	out := "Notice: something {odd}\n\nJMAN-MAIL:{\"multisite\":false,\"blogs\":[{\"url\":\"https://a.fi\",\"plugins\":[\"mailgun\"],\"mailers\":[],\"senders\":[]}],\"blog_count\":1,\"code\":[]}\nDeprecated: later\n"
	m, err := ParseMailSetup(out)
	if err != nil || len(m.Blogs) != 1 || m.Blogs[0].Plugins[0] != "mailgun" {
		t.Errorf("got %+v, %v", m, err)
	}
	for _, bad := range []string{"", "Error", "\nJMAN-MAIL:", "\nJMAN-MAIL:{\"blogs\":[]}\n"} {
		if _, err := ParseMailSetup(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestMailSetupCode(t *testing.T) {
	// `wp eval` takes code without an opening tag.
	if code := MailSetupCode(); strings.Contains(code, "<?php") || !strings.Contains(code, mailSetupMarker) {
		t.Error("unexpected code")
	} else if strings.Contains(code, "// ") {
		t.Error("the code has a comment at the end of a line")
	}
}
