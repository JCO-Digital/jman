package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

const majorIncidentActionColumns = `id, incident_id, text, assignee, assignee_slack_user_id,
	done, done_by, done_at, created_by, created_at, updated_at`

func scanMajorIncidentAction(row rowScanner) (*models.MajorIncidentAction, error) {
	var a models.MajorIncidentAction
	var doneAt sql.NullTime
	if err := row.Scan(&a.ID, &a.IncidentID, &a.Text, &a.Assignee, &a.AssigneeSlackUserID,
		&a.Done, &a.DoneBy, &doneAt, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return nil, err
	}
	if doneAt.Valid {
		t := doneAt.Time.UTC()
		a.DoneAt = &t
	}
	return &a, nil
}

// GetMajorIncidentActions returns an incident's action items, oldest first.
func GetMajorIncidentActions(incidentID int64) ([]models.MajorIncidentAction, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	rows, err := db.Query(`SELECT `+majorIncidentActionColumns+` FROM major_incident_actions
		WHERE incident_id = ? ORDER BY id`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.MajorIncidentAction{}
	for rows.Next() {
		a, err := scanMajorIncidentAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// GetMajorIncidentAction returns one of an incident's action items, or
// ErrMajorIncidentNotFound.
func GetMajorIncidentAction(incidentID, id int64) (*models.MajorIncidentAction, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, errors.New("database not initialized")
	}
	a, err := scanMajorIncidentAction(db.QueryRow(`SELECT `+majorIncidentActionColumns+`
		FROM major_incident_actions WHERE incident_id = ? AND id = ?`, incidentID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMajorIncidentNotFound
	}
	return a, err
}

// AddMajorIncidentAction stores a new action item with its timeline entry
// (event, whose data gets the item's ID). a gets its ID and times.
func AddMajorIncidentAction(a *models.MajorIncidentAction, event *models.MajorIncidentEvent) error {
	now := time.Now().UTC()
	a.CreatedAt, a.UpdatedAt = now, now
	return withAPITx(func(tx apiTx) error {
		res, err := tx.Exec(`INSERT INTO major_incident_actions
			(incident_id, text, assignee, assignee_slack_user_id, done, done_by, done_at, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.IncidentID, a.Text, a.Assignee, a.AssigneeSlackUserID, a.Done, a.DoneBy, a.DoneAt, a.CreatedBy, now, now)
		if err != nil {
			return err
		}
		if a.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return recordActionChange(tx, a.IncidentID, a.ID, event, now)
	})
}

// UpdateMajorIncidentAction stores a changed action item with its timeline
// entry, if any.
func UpdateMajorIncidentAction(a *models.MajorIncidentAction, event *models.MajorIncidentEvent) error {
	now := time.Now().UTC()
	a.UpdatedAt = now
	return withAPITx(func(tx apiTx) error {
		res, err := tx.Exec(`UPDATE major_incident_actions SET text = ?, assignee = ?, assignee_slack_user_id = ?,
			done = ?, done_by = ?, done_at = ?, updated_at = ? WHERE incident_id = ? AND id = ?`,
			a.Text, a.Assignee, a.AssigneeSlackUserID, a.Done, a.DoneBy, a.DoneAt, now, a.IncidentID, a.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrMajorIncidentNotFound
		}
		return recordActionChange(tx, a.IncidentID, a.ID, event, now)
	})
}

// DeleteMajorIncidentAction removes an action item with its timeline entry.
func DeleteMajorIncidentAction(incidentID, id int64, event *models.MajorIncidentEvent) error {
	now := time.Now().UTC()
	return withAPITx(func(tx apiTx) error {
		res, err := tx.Exec(`DELETE FROM major_incident_actions WHERE incident_id = ? AND id = ?`, incidentID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrMajorIncidentNotFound
		}
		return recordActionChange(tx, incidentID, id, event, now)
	})
}

// recordActionChange adds the timeline entry of a change to action item
// id, with the item's ID in its data, and touches the incident.
func recordActionChange(tx apiTx, incidentID, id int64, e *models.MajorIncidentEvent, now time.Time) error {
	if _, err := tx.Exec(`UPDATE major_incidents SET updated_at = ? WHERE id = ?`, now, incidentID); err != nil {
		return err
	}
	if e == nil {
		return nil
	}
	e.IncidentID, e.Kind = incidentID, models.MajorIncidentEventAction
	e.OccurredAt, e.RecordedAt = now, now
	data := map[string]any{}
	if len(e.Data) > 0 {
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
	}
	data["action_id"] = id
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	e.Data = raw
	return insertMajorIncidentEvent(tx, e)
}
