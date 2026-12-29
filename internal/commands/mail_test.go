package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/models"
)

func TestMailReadQueuesJobs(t *testing.T) {
	srv := newFakeJmanAPI(t)
	calls := runJman(t, srv, "mail", "read", "a.example.com")
	if want := `POST /mail-inventory {"sites":["site-a"]}`; strings.Join(calls, "\n") != want {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), want)
	}
}

func TestPrintMailEntries(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mailgun.json")
	if err := os.WriteFile(file, []byte(`[{"name":"a.fi","verified":true},{"name":"b.fi","verified":false}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	verified, err := readProviderDomains(map[string]string{"mailgun": file})
	if err != nil {
		t.Fatal(err)
	}
	entries := []models.SiteMailEntry{
		{SiteMailRecord: models.SiteMailRecord{SiteID: "1", Mail: &models.SiteMail{}}, Domain: "a.fi", CanWPCLI: true, MailPlugins: []string{"mailgun"}, SenderDomains: []string{"a.fi", "b.fi"}},
		{SiteMailRecord: models.SiteMailRecord{SiteID: "2"}, Domain: "manual.fi", ServerName: "web1"},
		{SiteMailRecord: models.SiteMailRecord{SiteID: "3", Error: "timed out"}, Domain: "slow.fi", CanWPCLI: true},
	}
	var out strings.Builder
	if err := printMailEntries(&out, entries, verified); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a.fi (mailgun), b.fi (not verified)", "no WP-CLI, needs manual setup", "read failed: timed out", "3 site(s), 1 read, 1 without WP-CLI."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if got := filterMailEntries(entries, "web1"); len(got) != 1 || got[0].Domain != "manual.fi" {
		t.Errorf("filtered = %+v", got)
	}
}
