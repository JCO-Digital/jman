package db

import (
	"database/sql"
	"errors"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

// ErrPageNotFound is returned for a page, call or override that doesn't
// exist.
var ErrPageNotFound = errors.New("not found")

const pageColumns = `id, incident_id, simulated, kind, subject, summary, status, step, next_step_at,
	triggered_at, acked_by, acked_via, acked_at, resolved_by, resolved_at, created_by`

func scanPage(row rowScanner) (*models.Page, error) {
	var p models.Page
	var nextStepAt, ackedAt, resolvedAt sql.NullTime
	if err := row.Scan(&p.ID, &p.IncidentID, &p.Simulated, &p.Kind, &p.Subject, &p.Summary, &p.Status,
		&p.Step, &nextStepAt, &p.TriggeredAt, &p.AckedBy, &p.AckedVia, &ackedAt,
		&p.ResolvedBy, &resolvedAt, &p.CreatedBy); err != nil {
		return nil, err
	}
	p.TriggeredAt = p.TriggeredAt.UTC()
	p.NextStepAt = nullTimePtr(nextStepAt)
	p.AckedAt = nullTimePtr(ackedAt)
	p.ResolvedAt = nullTimePtr(resolvedAt)
	return &p, nil
}

func nullTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

// CreatePage stores a new page; p gets its ID.
func CreatePage(p *models.Page) error {
	db := GetAPIDB()
	if db == nil {
		return errors.New("database not initialized")
	}
	res, err := db.Exec(`INSERT INTO pages (incident_id, simulated, kind, subject, summary, status, step,
		next_step_at, triggered_at, created_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.IncidentID, p.Simulated, p.Kind, p.Subject, p.Summary, p.Status, p.Step,
		p.NextStepAt, p.TriggeredAt.UTC(), p.CreatedBy)
	if err != nil {
		return err
	}
	p.ID, err = res.LastInsertId()
	return err
}

// GetPage returns a page with its calls, or ErrPageNotFound.
func GetPage(id int64) (*models.Page, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	p, err := scanPage(db.QueryRow(`SELECT `+pageColumns+` FROM pages WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPageNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.Notifications, err = GetPageNotifications(id); err != nil {
		return nil, err
	}
	return p, nil
}

// ListPages returns the newest pages first, simulated ones or real ones.
func ListPages(simulated bool, limit int) ([]models.Page, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := db.Query(`SELECT `+pageColumns+` FROM pages WHERE simulated = ? ORDER BY id DESC LIMIT ?`,
		simulated, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Page{}
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// DuePages returns the triggered pages whose next step is due at now.
func DuePages(now time.Time) ([]models.Page, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := db.Query(`SELECT `+pageColumns+` FROM pages
		WHERE status = ? AND next_step_at IS NOT NULL AND next_step_at <= ? ORDER BY id`,
		models.PageStatusTriggered, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Page{}
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// AdvancePage moves a triggered page to its next step. It reports false
// when the page is no longer triggered.
func AdvancePage(id int64, step int, nextStepAt *time.Time) (bool, error) {
	db := GetAPIDB()
	if db == nil {
		return false, errors.New("database not initialized")
	}
	res, err := db.Exec(`UPDATE pages SET step = ?, next_step_at = ? WHERE id = ? AND status = ?`,
		step, utcPtr(nextStepAt), id, models.PageStatusTriggered)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// AckPage acknowledges a triggered page. It reports false when the page
// wasn't triggered (already acknowledged or resolved).
func AckPage(id int64, by, via string, at time.Time) (bool, error) {
	db := GetAPIDB()
	if db == nil {
		return false, errors.New("database not initialized")
	}
	res, err := db.Exec(`UPDATE pages SET status = ?, acked_by = ?, acked_via = ?, acked_at = ?, next_step_at = NULL
		WHERE id = ? AND status = ?`,
		models.PageStatusAcked, by, via, at.UTC(), id, models.PageStatusTriggered)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ResolvePage resolves a page that isn't resolved yet. It reports false
// when it already was.
func ResolvePage(id int64, by string, at time.Time) (bool, error) {
	db := GetAPIDB()
	if db == nil {
		return false, errors.New("database not initialized")
	}
	res, err := db.Exec(`UPDATE pages SET status = ?, resolved_by = ?, resolved_at = ?, next_step_at = NULL
		WHERE id = ? AND status != ?`,
		models.PageStatusResolved, by, at.UTC(), id, models.PageStatusResolved)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func utcPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

const pageNotificationColumns = `id, page_id, step, username, phone, provider, provider_id, status, detail,
	created_at, updated_at`

func scanPageNotification(row rowScanner) (*models.PageNotification, error) {
	var n models.PageNotification
	if err := row.Scan(&n.ID, &n.PageID, &n.Step, &n.Username, &n.Phone, &n.Provider, &n.ProviderID,
		&n.Status, &n.Detail, &n.CreatedAt, &n.UpdatedAt); err != nil {
		return nil, err
	}
	n.CreatedAt, n.UpdatedAt = n.CreatedAt.UTC(), n.UpdatedAt.UTC()
	return &n, nil
}

// AddPageNotification stores a call; n gets its ID and times.
func AddPageNotification(n *models.PageNotification) error {
	db := GetAPIDB()
	if db == nil {
		return errors.New("database not initialized")
	}
	now := time.Now().UTC()
	n.CreatedAt, n.UpdatedAt = now, now
	res, err := db.Exec(`INSERT INTO page_notifications (page_id, step, username, phone, provider, provider_id,
		status, detail, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.PageID, n.Step, n.Username, n.Phone, n.Provider, n.ProviderID, n.Status, n.Detail, now, now)
	if err != nil {
		return err
	}
	n.ID, err = res.LastInsertId()
	return err
}

// GetPageNotifications returns a page's calls, oldest first.
func GetPageNotifications(pageID int64) ([]models.PageNotification, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := db.Query(`SELECT `+pageNotificationColumns+` FROM page_notifications
		WHERE page_id = ? ORDER BY id`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.PageNotification{}
	for rows.Next() {
		n, err := scanPageNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// GetPageNotification returns a call by ID, or ErrPageNotFound.
func GetPageNotification(id int64) (*models.PageNotification, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	n, err := scanPageNotification(db.QueryRow(`SELECT `+pageNotificationColumns+`
		FROM page_notifications WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPageNotFound
	}
	return n, err
}

// GetPageNotificationByProviderID returns the call a provider's callback
// names, or ErrPageNotFound.
func GetPageNotificationByProviderID(provider, providerID string) (*models.PageNotification, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	n, err := scanPageNotification(db.QueryRow(`SELECT `+pageNotificationColumns+`
		FROM page_notifications WHERE provider = ? AND provider_id = ? ORDER BY id DESC LIMIT 1`,
		provider, providerID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPageNotFound
	}
	return n, err
}

// UpdatePageNotification sets a call's status and detail. A call that was
// acknowledged keeps that status: the call's end comes after the keypress.
func UpdatePageNotification(id int64, status, detail string) error {
	db := GetAPIDB()
	if db == nil {
		return errors.New("database not initialized")
	}
	_, err := db.Exec(`UPDATE page_notifications SET status = ?, detail = ?, updated_at = ?
		WHERE id = ? AND status != ?`,
		status, detail, time.Now().UTC(), id, models.PageNotificationAcked)
	return err
}

const onCallOverrideColumns = `id, username, starts_at, ends_at, note, created_by, created_at`

func scanOnCallOverride(row rowScanner) (*models.OnCallOverride, error) {
	var o models.OnCallOverride
	if err := row.Scan(&o.ID, &o.Username, &o.StartsAt, &o.EndsAt, &o.Note, &o.CreatedBy, &o.CreatedAt); err != nil {
		return nil, err
	}
	o.StartsAt, o.EndsAt, o.CreatedAt = o.StartsAt.UTC(), o.EndsAt.UTC(), o.CreatedAt.UTC()
	return &o, nil
}

// ListOnCallOverrides returns the overrides that end after since, by
// start.
func ListOnCallOverrides(since time.Time) ([]models.OnCallOverride, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := db.Query(`SELECT `+onCallOverrideColumns+` FROM oncall_overrides
		WHERE ends_at > ? ORDER BY starts_at, id`, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.OnCallOverride{}
	for rows.Next() {
		o, err := scanOnCallOverride(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// CreateOnCallOverride stores an override; o gets its ID.
func CreateOnCallOverride(o *models.OnCallOverride) error {
	db := GetAPIDB()
	if db == nil {
		return errors.New("database not initialized")
	}
	o.CreatedAt = time.Now().UTC()
	res, err := db.Exec(`INSERT INTO oncall_overrides (username, starts_at, ends_at, note, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, o.Username, o.StartsAt.UTC(), o.EndsAt.UTC(), o.Note, o.CreatedBy, o.CreatedAt)
	if err != nil {
		return err
	}
	o.ID, err = res.LastInsertId()
	return err
}

// DeleteOnCallOverride removes an override, or returns ErrPageNotFound.
func DeleteOnCallOverride(id int64) error {
	db := GetAPIDB()
	if db == nil {
		return errors.New("database not initialized")
	}
	res, err := db.Exec(`DELETE FROM oncall_overrides WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPageNotFound
	}
	return nil
}
