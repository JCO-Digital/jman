package updatejobs

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"time"

	"github.com/JCO-Digital/jman/internal/textdiff"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// WP-CLI can run on a newer PHP than the website does, so jcore-viesti can
// install and send its test mail while every page of the site fails. A move
// therefore checks the site's own PHP version first, and that the site still
// loads afterwards.

// loadRetries and loadRetryWait keep a short hiccup from undoing a move.
const loadRetries = 3

var loadRetryWait = 5 * time.Second // changed in tests

// checkPHP refuses a site whose PHP is too old for jcore-viesti, and returns
// a note if jman doesn't know the version.
func (m *mailMove) checkPHP() (string, error) {
	const from = wpcli.ViestiMinPHP
	if v := sitePHPVersion(m.site.ID); v != "" {
		if phpOlder(v, from) {
			return "", notReady("the site runs PHP %s and %s needs %s; upgrade it first, or correct the version in jman if it's out of date", v, wpcli.ViestiPlugin, from)
		}
		return "", nil
	}
	cli, err := cliPHPVersion(m.site)
	if err != nil {
		return "", fmt.Errorf("can't read the PHP version: %w", err)
	}
	if phpOlder(cli, from) {
		return "", notReady("WP-CLI runs on PHP %s there and %s needs %s", cli, wpcli.ViestiPlugin, from)
	}
	return "jman doesn't know the site's PHP version (WP-CLI has " + cli + ")", nil
}

var phpMajorMinor = regexp.MustCompile(`^(\d+)\.(\d+)`)

// phpOlder reports whether version is older than the given major.minor. A
// version it can't read counts as older.
func phpOlder(version, than string) bool {
	v, t := phpMajorMinor.FindStringSubmatch(version), phpMajorMinor.FindStringSubmatch(than)
	if v == nil || t == nil {
		return true
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	if number(v[1]) != number(t[1]) {
		return number(v[1]) < number(t[1])
	}
	return number(v[2]) < number(t[2])
}

func (m *mailMove) fetchFront() textdiff.Page {
	return fetchPage(m.url, textDiffHeaders(m.site.ID, m.site.Name))
}

// pageBroken reports whether a page shows a site that is down. A 4xx says
// nothing about the site: a login wall or bot check answers like that.
func pageBroken(p textdiff.Page) bool {
	return p.Error != "" && (p.Status < 400 || p.Status >= 500)
}

// checkLoads looks at the front page before a move. It refuses a site that is
// already broken, and returns a note if the page can't tell.
func (m *mailMove) checkLoads() (string, error) {
	m.before = m.fetchFront()
	switch {
	case m.before.Error == "":
		return "", nil
	case m.before.Status != 0 && pageBroken(m.before):
		return "", notReady("the site doesn't load as it is (%s); fix that first", m.before.Error)
	}
	return "jman can't check that the site loads after the move (" + m.before.Error + ")", nil
}

// stillLoads checks the front page after a change to the site.
func (m *mailMove) stillLoads() error {
	var p textdiff.Page
	for i := range loadRetries {
		if i > 0 {
			time.Sleep(loadRetryWait)
		}
		p = m.fetchFront()
		// jman couldn't reach it before either.
		if !pageBroken(p) || p.Status == 0 && m.before.Status == 0 {
			return nil
		}
	}
	return errors.New("the site stopped loading (" + p.Error + ")")
}

// takeOut deactivates jcore-viesti after it broke the site, and says how the
// site is then.
func (m *mailMove) takeOut(cause error) error {
	log.Printf("Mail provision on %s: %v; deactivating %s", m.site.Name, cause, wpcli.ViestiPlugin)
	if err := deactivateViesti(m.site, &m.calls); err != nil {
		return fmt.Errorf("%w, and %s can't be deactivated, so check the site now: %v", cause, wpcli.ViestiPlugin, err)
	}
	if err := m.stillLoads(); err != nil {
		return fmt.Errorf("%w. Deactivating %s didn't help, so check the site now", cause, wpcli.ViestiPlugin)
	}
	return fmt.Errorf("%w, so %s was deactivated and it loads again", cause, wpcli.ViestiPlugin)
}
