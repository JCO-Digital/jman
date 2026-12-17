package db

import (
	"database/sql"

	"github.com/JCO-Digital/jman/internal/slackemoji"
	"github.com/JCO-Digital/jman/internal/verb"
)

// slackEmojiMigrationName is the api.db schema_migrations key recording
// that stored Slack messages got their emoji codes replaced.
const slackEmojiMigrationName = "incident_slack_emoji"

// ReplaceSlackEmojiCodes replaces the emoji codes (":+1:") in the incident
// Slack messages stored before jman did so on arrival.
func ReplaceSlackEmojiCodes(dbConn *sql.DB) error {
	return runOnce(dbConn, slackEmojiMigrationName, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, text FROM major_incident_events WHERE kind = 'slack_message' AND text LIKE '%:%:%'`)
		if err != nil {
			return err
		}
		changed := map[int64]string{}
		for rows.Next() {
			var id int64
			var text string
			if err := rows.Scan(&id, &text); err != nil {
				rows.Close()
				return err
			}
			if t := slackemoji.Replace(text); t != text {
				changed[id] = t
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for id, text := range changed {
			if _, err := tx.Exec(`UPDATE major_incident_events SET text = ? WHERE id = ?`, text, id); err != nil {
				return err
			}
		}
		verb.LogPrintf(verb.Normal, "Replaced emoji codes in %d incident Slack message(s)", len(changed))
		return nil
	})
}
