package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

// Major incidents: incidents opened by people and worked in jman. See
// docs/incidents.md.

// ErrMajorIncidentNotFound is returned for an incident, event or alert
// that doesn't exist (or, for an event or alert, isn't the incident's).
var ErrMajorIncidentNotFound = errors.New("not found")

// MajorIncidentConflict is a change refused because of the incident's
// state, such as a marker moved out of order. Its text is for the user.
type MajorIncidentConflict string

func (e MajorIncidentConflict) Error() string { return string(e) }

const majorIncidentColumns = `id, title, description, impact, severity, status, lead, slack_channel_id,
	report_summary, report_impact, report_timeline, report_root_cause, report_resolution, report_follow_ups,
	created_by, created_at, updated_at`

const majorIncidentEventColumns = `id, incident_id, kind, occurred_at, recorded_at, author, text, slack_ts, data`

func scanMajorIncident(row rowScanner) (*models.MajorIncident, error) {
	var m models.MajorIncident
	err := row.Scan(&m.ID, &m.Title, &m.Description, &m.Impact, &m.Severity, &m.Status, &m.Lead, &m.SlackChannelID,
		&m.Report.Summary, &m.Report.Impact, &m.Report.Timeline, &m.Report.RootCause, &m.Report.Resolution, &m.Report.FollowUps,
		&m.CreatedBy, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return nil, err
	}
	m.Members = []models.MajorIncidentMember{}
	m.Periods = []models.MajorIncidentPeriod{}
	return &m, nil
}

func scanMajorIncidentEvent(row rowScanner) (*models.MajorIncidentEvent, error) {
	var e models.MajorIncidentEvent
	var data string
	if err := row.Scan(&e.ID, &e.IncidentID, &e.Kind, &e.OccurredAt, &e.RecordedAt, &e.Author, &e.Text, &e.SlackTS, &data); err != nil {
		return nil, err
	}
	if data != "" && data != "{}" {
		e.Data = json.RawMessage(data)
	}
	return &e, nil
}

// querier is what reading in or outside a transaction needs.
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func insertMajorIncidentEvent(ex execer, e *models.MajorIncidentEvent) error {
	data := "{}"
	if len(e.Data) > 0 {
		data = string(e.Data)
	}
	res, err := ex.Exec(`INSERT INTO major_incident_events
		(incident_id, kind, occurred_at, recorded_at, author, text, slack_ts, data)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.IncidentID, e.Kind, e.OccurredAt, e.RecordedAt, e.Author, e.Text, e.SlackTS, data)
	if err != nil {
		return fmt.Errorf("failed to add timeline entry: %w", err)
	}
	e.ID, err = res.LastInsertId()
	return err
}

func insertMajorIncidentMembers(ex execer, incidentID int64, members []models.MajorIncidentMember) error {
	for _, m := range members {
		if _, err := ex.Exec(`INSERT INTO major_incident_members (incident_id, username, slack_user_id, name)
			VALUES (?, ?, ?, ?)`, incidentID, m.Username, m.SlackUserID, m.Name); err != nil {
			return fmt.Errorf("failed to add team member: %w", err)
		}
	}
	return nil
}

// CreateMajorIncident stores inc with its team (inc.Members), its opened
// marker at openedAt and links the alerts alertIDs to it. inc gets its ID,
// times and periods.
func CreateMajorIncident(inc *models.MajorIncident, openedAt time.Time, alertIDs []int64) error {
	now := time.Now().UTC()
	return withAPITx(func(tx apiTx) error {
		err := tx.QueryRow(`INSERT INTO major_incidents
			(title, description, impact, severity, status, lead, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			inc.Title, inc.Description, inc.Impact, inc.Severity, models.MajorIncidentStatusOpen,
			inc.Lead, inc.CreatedBy, now, now).Scan(&inc.ID)
		if err != nil {
			return fmt.Errorf("failed to create incident: %w", err)
		}
		inc.Status = models.MajorIncidentStatusOpen
		inc.CreatedAt, inc.UpdatedAt = now, now
		if err := insertMajorIncidentMembers(tx, inc.ID, inc.Members); err != nil {
			return err
		}
		opened := models.MajorIncidentEvent{
			IncidentID: inc.ID, Kind: models.MajorIncidentEventOpened,
			OccurredAt: openedAt, RecordedAt: now, Author: inc.CreatedBy, Text: "Incident opened",
		}
		if err := insertMajorIncidentEvent(tx, &opened); err != nil {
			return err
		}
		inc.Periods = models.MajorIncidentPeriods([]models.MajorIncidentEvent{opened})
		for _, alertID := range alertIDs {
			if err := linkAlert(tx, inc.ID, alertID, inc.CreatedBy, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetMajorIncident returns the incident with its team and open periods,
// or nil when there is none.
func GetMajorIncident(id int64) (*models.MajorIncident, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	inc, err := scanMajorIncident(db.QueryRow(`SELECT `+majorIncidentColumns+` FROM major_incidents WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get incident %d: %w", id, err)
	}
	incs := []models.MajorIncident{*inc}
	if err := loadMajorIncidentDetails(db, incs); err != nil {
		return nil, err
	}
	return &incs[0], nil
}

// MajorIncidentFilter selects incidents for ListMajorIncidents.
type MajorIncidentFilter struct {
	// Active is open and monitoring, Closed the closed ones; neither is
	// all.
	Active, Closed bool
	// VisibleTo limits the list to the incidents whose team has this jman
	// user; empty is every incident (admins).
	VisibleTo string
}

// ListMajorIncidents returns the incidents the filter selects, newest
// first, with their teams and open periods.
func ListMajorIncidents(f MajorIncidentFilter) ([]models.MajorIncident, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	var where []string
	var args []any
	switch {
	case f.Active:
		where = append(where, "status != 'closed'")
	case f.Closed:
		where = append(where, "status = 'closed'")
	}
	if f.VisibleTo != "" {
		where = append(where, "id IN (SELECT incident_id FROM major_incident_members WHERE username = ?)")
		args = append(args, f.VisibleTo)
	}
	query := `SELECT ` + majorIncidentColumns + ` FROM major_incidents`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC"
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list incidents: %w", err)
	}
	incs := []models.MajorIncident{}
	for rows.Next() {
		inc, err := scanMajorIncident(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		incs = append(incs, *inc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := loadMajorIncidentDetails(db, incs); err != nil {
		return nil, err
	}
	return incs, nil
}

// loadMajorIncidentDetails fills in the incidents' teams and open periods.
func loadMajorIncidentDetails(q querier, incs []models.MajorIncident) error {
	if len(incs) == 0 {
		return nil
	}
	byID := make(map[int64]*models.MajorIncident, len(incs))
	ids := make([]any, 0, len(incs))
	for i := range incs {
		byID[incs[i].ID] = &incs[i]
		ids = append(ids, incs[i].ID)
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"

	rows, err := q.Query(`SELECT incident_id, username, slack_user_id, name FROM major_incident_members
		WHERE incident_id IN `+in+` ORDER BY id`, ids...)
	if err != nil {
		return fmt.Errorf("failed to load teams: %w", err)
	}
	for rows.Next() {
		var id int64
		var m models.MajorIncidentMember
		if err := rows.Scan(&id, &m.Username, &m.SlackUserID, &m.Name); err != nil {
			rows.Close()
			return err
		}
		byID[id].Members = append(byID[id].Members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = q.Query(`SELECT `+majorIncidentEventColumns+` FROM major_incident_events
		WHERE incident_id IN `+in+` AND kind IN ('opened', 'closed')`, ids...)
	if err != nil {
		return fmt.Errorf("failed to load open periods: %w", err)
	}
	markers := map[int64][]models.MajorIncidentEvent{}
	for rows.Next() {
		e, err := scanMajorIncidentEvent(rows)
		if err != nil {
			rows.Close()
			return err
		}
		markers[e.IncidentID] = append(markers[e.IncidentID], *e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, inc := range byID {
		inc.Periods = models.MajorIncidentPeriods(markers[id])
	}
	return nil
}

// GetMajorIncidentEvents returns the incident's timeline in time order.
func GetMajorIncidentEvents(incidentID int64) ([]models.MajorIncidentEvent, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	return majorIncidentEvents(db, incidentID)
}

func majorIncidentEvents(q querier, incidentID int64) ([]models.MajorIncidentEvent, error) {
	rows, err := q.Query(`SELECT `+majorIncidentEventColumns+` FROM major_incident_events
		WHERE incident_id = ? ORDER BY occurred_at, id`, incidentID)
	if err != nil {
		return nil, fmt.Errorf("failed to load timeline: %w", err)
	}
	defer rows.Close()
	events := []models.MajorIncidentEvent{}
	for rows.Next() {
		e, err := scanMajorIncidentEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, *e)
	}
	return events, rows.Err()
}

// AddMajorIncidentEvent adds a timeline entry; e gets its ID.
func AddMajorIncidentEvent(e *models.MajorIncidentEvent) error {
	return withAPITx(func(tx apiTx) error {
		if _, err := tx.Exec(`UPDATE major_incidents SET updated_at = ? WHERE id = ?`, e.RecordedAt, e.IncidentID); err != nil {
			return err
		}
		return insertMajorIncidentEvent(tx, e)
	})
}

// UpdateMajorIncident writes inc's title, description, impact, severity,
// status, lead and report, with events, the timeline entries for the
// change. With setMembers it replaces the team by inc.Members.
func UpdateMajorIncident(inc *models.MajorIncident, setMembers bool, events []models.MajorIncidentEvent) error {
	now := time.Now().UTC()
	return withAPITx(func(tx apiTx) error {
		res, err := tx.Exec(`UPDATE major_incidents SET title = ?, description = ?, impact = ?, severity = ?,
			status = ?, lead = ?, report_summary = ?, report_impact = ?, report_timeline = ?,
			report_root_cause = ?, report_resolution = ?, report_follow_ups = ?, updated_at = ?
			WHERE id = ?`,
			inc.Title, inc.Description, inc.Impact, inc.Severity, inc.Status, inc.Lead,
			inc.Report.Summary, inc.Report.Impact, inc.Report.Timeline, inc.Report.RootCause,
			inc.Report.Resolution, inc.Report.FollowUps, now, inc.ID)
		if err != nil {
			return fmt.Errorf("failed to update incident: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrMajorIncidentNotFound
		}
		inc.UpdatedAt = now
		if setMembers {
			if _, err := tx.Exec(`DELETE FROM major_incident_members WHERE incident_id = ?`, inc.ID); err != nil {
				return fmt.Errorf("failed to update team: %w", err)
			}
			if err := insertMajorIncidentMembers(tx, inc.ID, inc.Members); err != nil {
				return err
			}
		}
		for i := range events {
			events[i].IncidentID = inc.ID
			if err := insertMajorIncidentEvent(tx, &events[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// CloseMajorIncident closes the incident with its report and a closed
// marker at closedAt, which must come after the last opened marker.
func CloseMajorIncident(id int64, report models.MajorIncidentReport, closedAt time.Time, author string) error {
	return setMajorIncidentOpen(id, false, &report, closedAt, author)
}

// ReopenMajorIncident reopens a closed incident with an opened marker at
// openedAt, which must come after its last closed marker.
func ReopenMajorIncident(id int64, openedAt time.Time, author string) error {
	return setMajorIncidentOpen(id, true, nil, openedAt, author)
}

func setMajorIncidentOpen(id int64, open bool, report *models.MajorIncidentReport, at time.Time, author string) error {
	now := time.Now().UTC()
	return withAPITx(func(tx apiTx) error {
		var status string
		err := tx.QueryRow(`SELECT status FROM major_incidents WHERE id = ?`, id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMajorIncidentNotFound
		}
		if err != nil {
			return err
		}
		marker := models.MajorIncidentEvent{
			IncidentID: id, OccurredAt: at, RecordedAt: now, Author: author,
		}
		newStatus := models.MajorIncidentStatusClosed
		if open {
			if status != models.MajorIncidentStatusClosed {
				return MajorIncidentConflict("the incident isn't closed")
			}
			newStatus = models.MajorIncidentStatusOpen
			marker.Kind, marker.Text = models.MajorIncidentEventOpened, "Incident reopened"
		} else {
			if status == models.MajorIncidentStatusClosed {
				return MajorIncidentConflict("the incident is already closed")
			}
			marker.Kind, marker.Text = models.MajorIncidentEventClosed, "Incident closed"
		}
		events, err := majorIncidentEvents(tx, id)
		if err != nil {
			return err
		}
		if err := models.ValidateMajorIncidentMarkers(append(events, marker), newStatus); err != nil {
			return MajorIncidentConflict(err.Error())
		}
		if report != nil {
			_, err = tx.Exec(`UPDATE major_incidents SET status = ?, report_summary = ?, report_impact = ?,
				report_timeline = ?, report_root_cause = ?, report_resolution = ?, report_follow_ups = ?,
				updated_at = ? WHERE id = ?`, newStatus, report.Summary, report.Impact, report.Timeline,
				report.RootCause, report.Resolution, report.FollowUps, now, id)
		} else {
			_, err = tx.Exec(`UPDATE major_incidents SET status = ?, updated_at = ? WHERE id = ?`, newStatus, now, id)
		}
		if err != nil {
			return fmt.Errorf("failed to update incident: %w", err)
		}
		return insertMajorIncidentEvent(tx, &marker)
	})
}

// EditMajorIncidentEvent changes an entry's time (opened, closed and
// update entries) and text (update entries), whichever is given. A moved
// marker must keep the markers in order. It returns the changed entry.
func EditMajorIncidentEvent(incidentID, eventID int64, occurredAt *time.Time, text *string) (*models.MajorIncidentEvent, error) {
	var out *models.MajorIncidentEvent
	err := withAPITx(func(tx apiTx) error {
		e, err := scanMajorIncidentEvent(tx.QueryRow(`SELECT `+majorIncidentEventColumns+`
			FROM major_incident_events WHERE id = ? AND incident_id = ?`, eventID, incidentID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMajorIncidentNotFound
		}
		if err != nil {
			return err
		}
		if text != nil {
			if e.Kind != models.MajorIncidentEventUpdate {
				return MajorIncidentConflict("only an update's text can be edited")
			}
			e.Text = *text
		}
		if occurredAt != nil {
			if !e.IsMarker() && e.Kind != models.MajorIncidentEventUpdate {
				return MajorIncidentConflict("only the opened and closed markers and updates can be moved")
			}
			e.OccurredAt = occurredAt.UTC()
			if e.IsMarker() {
				var status string
				if err := tx.QueryRow(`SELECT status FROM major_incidents WHERE id = ?`, incidentID).Scan(&status); err != nil {
					return err
				}
				events, err := majorIncidentEvents(tx, incidentID)
				if err != nil {
					return err
				}
				for i := range events {
					if events[i].ID == e.ID {
						events[i].OccurredAt = e.OccurredAt
					}
				}
				if err := models.ValidateMajorIncidentMarkers(events, status); err != nil {
					return MajorIncidentConflict(err.Error())
				}
			}
		}
		if _, err := tx.Exec(`UPDATE major_incident_events SET occurred_at = ?, text = ? WHERE id = ?`,
			e.OccurredAt, e.Text, e.ID); err != nil {
			return fmt.Errorf("failed to update timeline entry: %w", err)
		}
		if _, err := tx.Exec(`UPDATE major_incidents SET updated_at = ? WHERE id = ?`, time.Now().UTC(), incidentID); err != nil {
			return err
		}
		out = e
		return nil
	})
	return out, err
}

type alertLinkData struct {
	AlertID int64 `json:"alert_id"`
}

// alertLabel names an alert in timeline entries.
func alertLabel(q querier, alertID int64) (string, error) {
	var typ, domain, alertName string
	err := q.QueryRow(`SELECT type, domain, alert_name FROM incidents WHERE id = ?`, alertID).Scan(&typ, &domain, &alertName)
	if err != nil {
		return "", err
	}
	switch {
	case alertName != "":
		return fmt.Sprintf("%s on %s", alertName, domain), nil
	case typ == models.IncidentTypeSecurity:
		return "security alert on " + domain, nil
	default:
		return domain + " down", nil
	}
}

func linkAlert(tx apiTx, incidentID, alertID int64, author string, now time.Time) error {
	label, err := alertLabel(tx, alertID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMajorIncidentNotFound
	}
	if err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE incidents SET major_incident_id = ?, updated_at = ? WHERE id = ? AND major_incident_id = 0`,
		incidentID, now, alertID)
	if err != nil {
		return fmt.Errorf("failed to link alert: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return MajorIncidentConflict(fmt.Sprintf("alert %d is already escalated to an incident", alertID))
	}
	data, _ := json.Marshal(alertLinkData{AlertID: alertID})
	return insertMajorIncidentEvent(tx, &models.MajorIncidentEvent{
		IncidentID: incidentID, Kind: models.MajorIncidentEventAlertLinked,
		OccurredAt: now, RecordedAt: now, Author: author,
		Text: "Alert linked: " + label, Data: data,
	})
}

// LinkAlertToMajorIncident links an alert that isn't escalated yet to the
// incident.
func LinkAlertToMajorIncident(incidentID, alertID int64, author string) error {
	now := time.Now().UTC()
	return withAPITx(func(tx apiTx) error {
		if _, err := tx.Exec(`UPDATE major_incidents SET updated_at = ? WHERE id = ?`, now, incidentID); err != nil {
			return err
		}
		return linkAlert(tx, incidentID, alertID, author, now)
	})
}

// UnlinkAlertFromMajorIncident takes a linked alert off the incident.
func UnlinkAlertFromMajorIncident(incidentID, alertID int64, author string) error {
	now := time.Now().UTC()
	return withAPITx(func(tx apiTx) error {
		label, err := alertLabel(tx, alertID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMajorIncidentNotFound
		}
		if err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE incidents SET major_incident_id = 0, updated_at = ? WHERE id = ? AND major_incident_id = ?`,
			now, alertID, incidentID)
		if err != nil {
			return fmt.Errorf("failed to unlink alert: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrMajorIncidentNotFound
		}
		if _, err := tx.Exec(`UPDATE major_incidents SET updated_at = ? WHERE id = ?`, now, incidentID); err != nil {
			return err
		}
		data, _ := json.Marshal(alertLinkData{AlertID: alertID})
		return insertMajorIncidentEvent(tx, &models.MajorIncidentEvent{
			IncidentID: incidentID, Kind: models.MajorIncidentEventAlertUnlink,
			OccurredAt: now, RecordedAt: now, Author: author,
			Text: "Alert unlinked: " + label, Data: data,
		})
	})
}

// GetMajorIncidentAlerts returns the alerts linked to the incident.
func GetMajorIncidentAlerts(incidentID int64) ([]models.Incident, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := db.Query(`SELECT `+incidentColumns+` FROM incidents WHERE major_incident_id = ? ORDER BY down_since`, incidentID)
	if err != nil {
		return nil, fmt.Errorf("failed to load linked alerts: %w", err)
	}
	defer rows.Close()
	alerts := []models.Incident{}
	for rows.Next() {
		inc, err := scanIncidentRows(rows)
		if err != nil {
			return nil, err
		}
		alerts = append(alerts, *inc)
	}
	return alerts, rows.Err()
}

// SetMajorIncidentSlackChannel stores the incident's Slack channel.
func SetMajorIncidentSlackChannel(incidentID int64, channelID string) error {
	db := GetAPIDB()
	if db == nil {
		return fmt.Errorf("database not initialized")
	}
	_, err := db.Exec(`UPDATE major_incidents SET slack_channel_id = ?, updated_at = ? WHERE id = ?`,
		channelID, time.Now().UTC(), incidentID)
	return err
}

// GetMajorIncidentBySlackChannel returns the incident whose channel is
// channelID, or nil.
func GetMajorIncidentBySlackChannel(channelID string) (*models.MajorIncident, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if channelID == "" {
		return nil, nil
	}
	var id int64
	err := db.QueryRow(`SELECT id FROM major_incidents WHERE slack_channel_id = ?`, channelID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return GetMajorIncident(id)
}

// ListMajorIncidentsWithSlackChannel returns the open and monitoring
// incidents that have a Slack channel.
func ListMajorIncidentsWithSlackChannel() ([]models.MajorIncident, error) {
	incs, err := ListMajorIncidents(MajorIncidentFilter{Active: true})
	if err != nil {
		return nil, err
	}
	out := incs[:0]
	for _, inc := range incs {
		if inc.SlackChannelID != "" {
			out = append(out, inc)
		}
	}
	return out, nil
}

// AddSlackMessageEvent adds a slack_message entry unless the incident
// already has one for e.SlackTS. It reports whether it added one.
func AddSlackMessageEvent(e *models.MajorIncidentEvent) (bool, error) {
	added := false
	err := withAPITx(func(tx apiTx) error {
		data := "{}"
		if len(e.Data) > 0 {
			data = string(e.Data)
		}
		res, err := tx.Exec(`INSERT OR IGNORE INTO major_incident_events
			(incident_id, kind, occurred_at, recorded_at, author, text, slack_ts, data)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			e.IncidentID, models.MajorIncidentEventSlackMessage, e.OccurredAt, e.RecordedAt,
			e.Author, e.Text, e.SlackTS, data)
		if err != nil {
			return fmt.Errorf("failed to add Slack message: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		added = true
		e.ID, _ = res.LastInsertId()
		e.Kind = models.MajorIncidentEventSlackMessage
		_, err = tx.Exec(`UPDATE major_incidents SET updated_at = ? WHERE id = ?`, e.RecordedAt, e.IncidentID)
		return err
	})
	return added, err
}

// UpdateSlackMessageEvent changes the text of the incident's entry for
// the Slack message ts, after the message was edited or deleted. It
// reports whether there was one.
func UpdateSlackMessageEvent(incidentID int64, ts, text string, deleted bool) (bool, error) {
	db := GetAPIDB()
	if db == nil {
		return false, fmt.Errorf("database not initialized")
	}
	data := `{"edited":true}`
	if deleted {
		data = `{"deleted":true}`
	}
	// Keep the Slack user the entry's data had.
	res, err := db.Exec(`UPDATE major_incident_events SET text = ?, data = json_patch(data, ?)
		WHERE incident_id = ? AND slack_ts = ? AND kind = 'slack_message'`, text, data, incidentID, ts)
	if err != nil {
		return false, fmt.Errorf("failed to update Slack message: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// NewestSlackTS is the ts of the newest Slack message stored for the
// incident, "" when there is none.
func NewestSlackTS(incidentID int64) (string, error) {
	db := GetAPIDB()
	if db == nil {
		return "", fmt.Errorf("database not initialized")
	}
	var ts sql.NullString
	// Slack timestamps are seconds with a fixed six-digit fraction, so
	// they order as text.
	err := db.QueryRow(`SELECT MAX(slack_ts) FROM major_incident_events
		WHERE incident_id = ? AND slack_ts != ''`, incidentID).Scan(&ts)
	return ts.String, err
}

// MajorIncidentActivity returns when the incident last had activity (the
// newest entry stored that isn't a nag: an update, a change, a Slack
// message, a status summary someone posted) and when its lead was last
// nagged (zero if never).
func MajorIncidentActivity(incidentID int64) (lastActivity, lastNag time.Time, err error) {
	db := GetAPIDB()
	if db == nil {
		return time.Time{}, time.Time{}, fmt.Errorf("database not initialized")
	}
	err = db.QueryRow(`SELECT recorded_at FROM major_incident_events
		WHERE incident_id = ? AND kind != 'nag'
		ORDER BY recorded_at DESC LIMIT 1`, incidentID).Scan(&lastActivity)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, time.Time{}, err
	}
	err = db.QueryRow(`SELECT recorded_at FROM major_incident_events
		WHERE incident_id = ? AND kind = 'nag'
		ORDER BY recorded_at DESC LIMIT 1`, incidentID).Scan(&lastNag)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, time.Time{}, err
	}
	return lastActivity, lastNag, nil
}
