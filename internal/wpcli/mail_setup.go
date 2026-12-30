package wpcli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/JCO-Digital/jman/internal/models"
)

//go:embed mail_setup.php
var mailSetupPHP string

// mailSetupMarker starts the line with mail_setup.php's result.
const mailSetupMarker = "JMAN-MAIL:"

// MailSetupCode returns the `wp eval` code that reads how a site sends mail.
// It leaves out the comment lines, so the code still works should an SSH
// gateway turn its line breaks into spaces.
func MailSetupCode() string {
	var code strings.Builder
	for line := range strings.Lines(strings.TrimPrefix(mailSetupPHP, "<?php\n")) {
		if !strings.HasPrefix(strings.TrimSpace(line), "//") {
			code.WriteString(line)
		}
	}
	return code.String()
}

// ReadMailSetup reads how a site sends mail: its mail plugins, sender
// addresses and active plugins. It changes nothing, and provider keys never
// leave the site.
func ReadMailSetup(site models.CliSite) (models.SiteMail, error) {
	// Skipped: it reads stored settings and the code's files, and must work
	// on broken sites too.
	res, err := RunWP(CliOptions{SiteID: site.ID, SSH: site.SSH, Path: site.Path, SkipSiteCode: true}, "eval", MailSetupCode())
	if err != nil {
		return models.SiteMail{}, err
	}
	return ParseMailSetup(res.Output)
}

// ParseMailSetup parses the output of MailSetupCode.
func ParseMailSetup(output string) (models.SiteMail, error) {
	_, rest, ok := strings.Cut(output, "\n"+mailSetupMarker)
	if !ok {
		return models.SiteMail{}, errors.New("the site's answer has no mail setup")
	}
	line, _, _ := strings.Cut(rest, "\n")
	var mail models.SiteMail
	if err := json.Unmarshal([]byte(line), &mail); err != nil {
		return models.SiteMail{}, fmt.Errorf("failed to parse the mail setup: %w", err)
	}
	if len(mail.Blogs) == 0 {
		return models.SiteMail{}, errors.New("the site's answer lists no sites")
	}
	return mail, nil
}
