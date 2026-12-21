package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JCO-Digital/jman/internal/caller"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/paging"
	"github.com/JCO-Digital/jman/internal/verb"
)

// On-call and paging (docs/paging.md). Everyone sees who is on call and
// sets their own phone number; edit users add overrides; admins set the
// rotation and policy and simulate alerts.

// SinchCallbackPath is where the Sinch application's callback URL points.
const SinchCallbackPath = "/api/paging/sinch/callback"

// scheduleWeeks is how far ahead GET /api/oncall shows the shifts.
const scheduleWeeks = 6

type onCallUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	HasPhone    bool   `json:"has_phone"`
}

// onCallUsers is every jman user, with whether they have a phone number.
func onCallUsers(usersCfg *config.UsersConfig) []onCallUser {
	usersCfg.LockRead()
	out := make([]onCallUser, 0, len(usersCfg.Users))
	for _, u := range usersCfg.Users {
		out = append(out, onCallUser{Username: u.Username, DisplayName: u.DisplayName})
	}
	usersCfg.UnlockRead()
	for i := range out {
		out[i].HasPhone = paging.Phone(out[i].Username) != ""
	}
	return out
}

func knownUser(usersCfg *config.UsersConfig) func(string) bool {
	return func(name string) bool {
		usersCfg.LockRead()
		defer usersCfg.UnlockRead()
		for _, u := range usersCfg.Users {
			if u.Username == name {
				return true
			}
		}
		return false
	}
}

// GetOnCallHandler handles GET /api/oncall: who is on call now and in the
// coming weeks, the rotation, overrides and policy, and the caller's own
// phone number.
func GetOnCallHandler(usersCfg *config.UsersConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims := GetAuthClaims(r.Context())
		now := time.Now().UTC()
		sched, err := paging.LoadSchedule(now)
		if err != nil {
			verb.LogPrintf(verb.Normal, "GetOnCallHandler: %v", err)
			WriteError(w, http.StatusInternalServerError, "Internal server error")
			return
		}
		policy, err := paging.LoadPolicy()
		if err != nil {
			verb.LogPrintf(verb.Normal, "GetOnCallHandler: %v", err)
		}
		oncall, override := sched.OnCallAt(now)
		shifts := sched.Shifts(now, now.AddDate(0, 0, 7*scheduleWeeks))
		if shifts == nil {
			shifts = []paging.Shift{}
		}
		myPhone := ""
		if claims != nil {
			myPhone = paging.Phone(claims.Username)
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"mode":          "simulation",
			"provider":      paging.ActiveCaller().Name(),
			"callback_path": SinchCallbackPath,
			"rotation":      sched.Rotation,
			"policy":        policy,
			"overrides":     sched.Overrides,
			"shifts":        shifts,
			"now": map[string]any{
				"oncall":   oncall,
				"override": override,
				"backup":   sched.BackupAt(now),
			},
			"users":    onCallUsers(usersCfg),
			"my_phone": myPhone,
		})
	}
}

// SetOnCallRotationHandler handles PUT /api/oncall/rotation.
func SetOnCallRotationHandler(usersCfg *config.UsersConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var rot paging.Rotation
		if err := json.NewDecoder(r.Body).Decode(&rot); err != nil {
			WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
			return
		}
		if rot.Users == nil {
			rot.Users = []string{}
		}
		if err := rot.Validate(knownUser(usersCfg)); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := paging.SaveRotation(rot); err != nil {
			verb.LogPrintf(verb.Normal, "SetOnCallRotationHandler: %v", err)
			WriteError(w, http.StatusInternalServerError, "Internal server error")
			return
		}
		WriteJSON(w, http.StatusOK, rot)
	}
}

// SetPagingPolicyHandler handles PUT /api/oncall/policy.
func SetPagingPolicyHandler(w http.ResponseWriter, r *http.Request) {
	var p paging.Policy
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	if err := p.Validate(); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := paging.SavePolicy(p); err != nil {
		verb.LogPrintf(verb.Normal, "SetPagingPolicyHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

// CreateOnCallOverrideHandler handles POST /api/oncall/overrides.
func CreateOnCallOverrideHandler(usersCfg *config.UsersConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var o models.OnCallOverride
		if err := json.NewDecoder(r.Body).Decode(&o); err != nil {
			WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
			return
		}
		if !knownUser(usersCfg)(o.Username) {
			WriteError(w, http.StatusBadRequest, "Unknown user")
			return
		}
		if o.StartsAt.IsZero() || !o.EndsAt.After(o.StartsAt) {
			WriteError(w, http.StatusBadRequest, "An override ends after it starts")
			return
		}
		if !o.EndsAt.After(time.Now()) {
			WriteError(w, http.StatusBadRequest, "An override must end in the future")
			return
		}
		if o.EndsAt.Sub(o.StartsAt) > 90*24*time.Hour {
			WriteError(w, http.StatusBadRequest, "An override is at most 90 days")
			return
		}
		o.Note = strings.TrimSpace(o.Note)
		if len(o.Note) > 500 {
			WriteError(w, http.StatusBadRequest, "The note is at most 500 characters")
			return
		}
		o.ID = 0
		if claims := GetAuthClaims(r.Context()); claims != nil {
			o.CreatedBy = claims.Username
		}
		if err := db.CreateOnCallOverride(&o); err != nil {
			verb.LogPrintf(verb.Normal, "CreateOnCallOverrideHandler: %v", err)
			WriteError(w, http.StatusInternalServerError, "Internal server error")
			return
		}
		WriteJSON(w, http.StatusCreated, o)
	}
}

// DeleteOnCallOverrideHandler handles DELETE /api/oncall/overrides/{id}.
func DeleteOnCallOverrideHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid override ID")
		return
	}
	if err := db.DeleteOnCallOverride(id); err != nil {
		if errors.Is(err, db.ErrPageNotFound) {
			WriteError(w, http.StatusNotFound, "Override not found")
			return
		}
		verb.LogPrintf(verb.Normal, "DeleteOnCallOverrideHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetMyPhoneHandler handles PUT /api/oncall/phone: the caller's own phone
// number for paging calls, "" to remove it.
func SetMyPhoneHandler(w http.ResponseWriter, r *http.Request) {
	claims := GetAuthClaims(r.Context())
	if claims == nil {
		WriteError(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	var body struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	phone := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(body.Phone))
	if phone != "" && !caller.ValidNumber(phone) {
		WriteError(w, http.StatusBadRequest, "Give the number in international form, e.g. +358401234567")
		return
	}
	if err := paging.SetPhone(claims.Username, phone); err != nil {
		verb.LogPrintf(verb.Normal, "SetMyPhoneHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]string{"phone": phone})
}

// testCalls keeps each user to one test call a minute.
var testCalls = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

// TestCallHandler handles POST /api/oncall/test-call: a call to the
// caller's own phone number that says it works.
func TestCallHandler(w http.ResponseWriter, r *http.Request) {
	claims := GetAuthClaims(r.Context())
	if claims == nil {
		WriteError(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	phone := paging.Phone(claims.Username)
	if phone == "" {
		WriteError(w, http.StatusBadRequest, "Set your phone number first")
		return
	}
	testCalls.Lock()
	if time.Since(testCalls.last[claims.Username]) < time.Minute {
		testCalls.Unlock()
		WriteError(w, http.StatusTooManyRequests, "One test call a minute")
		return
	}
	testCalls.last[claims.Username] = time.Now()
	testCalls.Unlock()

	c := paging.ActiveCaller()
	id, err := c.Call(r.Context(), caller.Call{To: phone,
		Text: "This is a test call from jman. Your phone number works for on-call paging. Goodbye."})
	if err != nil {
		verb.LogPrintf(verb.Normal, "TestCallHandler: call to %s failed: %v", claims.Username, err)
		WriteError(w, http.StatusBadGateway, "The call failed: "+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]string{"provider": c.Name(), "call_id": id})
}

// ListPagesHandler handles GET /api/paging/pages: the newest simulated
// pages.
func ListPagesHandler(w http.ResponseWriter, r *http.Request) {
	pages, err := db.ListPages(true, 50)
	if err != nil {
		verb.LogPrintf(verb.Normal, "ListPagesHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusOK, pages)
}

// pageFromPath is the page {id} names, or an error response.
func pageFromPath(w http.ResponseWriter, r *http.Request) *models.Page {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid page ID")
		return nil
	}
	p, err := db.GetPage(id)
	if errors.Is(err, db.ErrPageNotFound) {
		WriteError(w, http.StatusNotFound, "Page not found")
		return nil
	}
	if err != nil {
		verb.LogPrintf(verb.Normal, "pageFromPath: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return nil
	}
	return p
}

// GetPageHandler handles GET /api/paging/pages/{id}: a page with its calls.
func GetPageHandler(w http.ResponseWriter, r *http.Request) {
	if p := pageFromPath(w, r); p != nil {
		WriteJSON(w, http.StatusOK, p)
	}
}

// Simulated alert kinds, as the real alerts are.
var simulateKinds = map[string]string{
	models.IncidentTypeUptime:   "Site %s is down",
	models.IncidentTypeSecurity: "Critical security incident on %s",
	models.IncidentTypeAlert:    "Critical alert on %s",
}

// SimulateAlertHandler handles POST /api/paging/simulate: a simulated
// alert, paged through the real rotation and policy.
func SimulateAlertHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
		Summary string `json:"summary"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	format, ok := simulateKinds[body.Kind]
	if !ok {
		WriteError(w, http.StatusBadRequest, "Kind is uptime, security or alert")
		return
	}
	body.Subject = strings.TrimSpace(body.Subject)
	body.Summary = strings.TrimSpace(body.Summary)
	if body.Subject == "" || len(body.Subject) > 200 || len(body.Summary) > 300 {
		WriteError(w, http.StatusBadRequest, "Give a subject (at most 200 characters) and a summary of at most 300")
		return
	}
	if body.Summary == "" {
		body.Summary = strings.Replace(format, "%s", body.Subject, 1)
	}
	by := ""
	if claims := GetAuthClaims(r.Context()); claims != nil {
		by = claims.Username
	}
	p, err := paging.Trigger(r.Context(), paging.Alert{Simulated: true, Kind: body.Kind,
		Subject: body.Subject, Summary: body.Summary, CreatedBy: by})
	if err != nil {
		verb.LogPrintf(verb.Normal, "SimulateAlertHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusCreated, p)
}

// AckPageHandler handles POST /api/paging/pages/{id}/ack, as acknowledging
// the alert in jman would.
func AckPageHandler(w http.ResponseWriter, r *http.Request) {
	p := pageFromPath(w, r)
	if p == nil {
		return
	}
	if !p.Simulated {
		WriteError(w, http.StatusConflict, "Only simulated pages are acknowledged here")
		return
	}
	by := ""
	if claims := GetAuthClaims(r.Context()); claims != nil {
		by = claims.Username
	}
	if ok, err := paging.Ack(p.ID, by, paging.ViaJman); err != nil {
		verb.LogPrintf(verb.Normal, "AckPageHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	} else if !ok {
		WriteError(w, http.StatusConflict, "The page isn't triggered")
		return
	}
	GetPageHandler(w, r)
}

// ResolvePageHandler handles POST /api/paging/pages/{id}/resolve, as the
// alert resolving would.
func ResolvePageHandler(w http.ResponseWriter, r *http.Request) {
	p := pageFromPath(w, r)
	if p == nil {
		return
	}
	if !p.Simulated {
		WriteError(w, http.StatusConflict, "Only simulated pages are resolved here")
		return
	}
	by := ""
	if claims := GetAuthClaims(r.Context()); claims != nil {
		by = claims.Username
	}
	if ok, err := paging.Resolve(p.ID, by); err != nil {
		verb.LogPrintf(verb.Normal, "ResolvePageHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	} else if !ok {
		WriteError(w, http.StatusConflict, "The page is already resolved")
		return
	}
	GetPageHandler(w, r)
}

// FakeKeypressHandler handles POST /api/paging/notifications/{id}/keypress:
// with the fake caller, what pressing 1 (or nothing) on a call would do.
func FakeKeypressHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid call ID")
		return
	}
	var body struct {
		Digit string `json:"digit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	n, err := db.GetPageNotification(id)
	if errors.Is(err, db.ErrPageNotFound) {
		WriteError(w, http.StatusNotFound, "Call not found")
		return
	}
	if err != nil {
		verb.LogPrintf(verb.Normal, "FakeKeypressHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if n.Provider != "fake" || n.ProviderID == "" {
		WriteError(w, http.StatusConflict, "Only fake calls take a keypress here")
		return
	}
	value := ""
	if body.Digit == "1" {
		value = caller.MenuAck
	}
	said := paging.Keypress(n.Provider, n.ProviderID, value)
	paging.CallEnded(n.Provider, n.ProviderID, "ANSWERED", "")
	WriteJSON(w, http.StatusOK, map[string]string{"said": said})
}

// SinchCallbackHandler handles POST /api/paging/sinch/callback, the Sinch
// application's callback URL: a call's menu result (PIE), answered with
// what to say before hanging up, and its end (DiCE). Requests must carry
// Sinch's signature.
func SinchCallbackHandler(w http.ResponseWriter, r *http.Request) {
	s, ok := paging.ActiveCaller().(*caller.Sinch)
	if !ok {
		WriteError(w, http.StatusNotFound, "Sinch is not configured")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid body")
		return
	}
	if err := s.VerifyCallback(r, body, time.Now()); err != nil {
		verb.LogPrintf(verb.Normal, "Sinch callback refused: %v", err)
		WriteError(w, http.StatusUnauthorized, "Invalid signature")
		return
	}
	var cb caller.SinchCallback
	if err := json.Unmarshal(body, &cb); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	verb.LogPrintf(verb.Verbose, "Sinch callback %s for call %s", cb.Event, cb.ID())

	switch cb.Event {
	case "pie":
		value := ""
		if cb.MenuResult != nil && cb.MenuResult.Type == "return" {
			value = cb.MenuResult.Value
		}
		said := paging.Keypress(s.Name(), cb.ID(), value)
		_, _ = w.Write(s.SayAndHangup(said))
	case "dice":
		paging.CallEnded(s.Name(), cb.ID(), cb.Result, cb.Reason)
		_, _ = w.Write(s.SayAndHangup(""))
	case "ace":
		// The callout carries its own ACE; carry on with it.
		_, _ = w.Write([]byte(`{"action":{"name":"continue"}}`))
	default:
		_, _ = w.Write(s.SayAndHangup(""))
	}
}
