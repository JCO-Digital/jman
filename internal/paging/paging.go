package paging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/JCO-Digital/jman/internal/caller"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/verb"
)

// Settings keys: the rotation and policy are system settings, a user's
// phone number one of theirs.
const (
	RotationSetting = "oncall_rotation"
	PolicySetting   = "paging_policy"
	PhoneSetting    = "oncall_phone"
)

// Ways a page is acknowledged.
const (
	ViaPhone = "phone"
	ViaJman  = "jman"
)

// tickInterval is how often due pages move on.
const tickInterval = 10 * time.Second

var (
	// mu serializes everything that changes pages, so a step isn't run
	// while the page is being acknowledged.
	mu sync.Mutex
	// active makes the calls; set by Start (tests set it directly).
	active caller.Caller = &caller.Fake{}
	// now is the clock; tests replace it.
	now = time.Now
)

// Live reports whether real alerts page through jman (pagingMode = live)
// rather than PagerDuty.
func Live() bool {
	return config.Cfg.PagingMode == "live"
}

// NewCaller is the caller the configuration asks for: Sinch with its
// application key, else the fake that only logs.
func NewCaller() caller.Caller {
	if config.Cfg.SinchApplicationKey == "" {
		return &caller.Fake{}
	}
	return &caller.Sinch{
		Key:     config.Cfg.SinchApplicationKey,
		Secret:  config.Cfg.SinchApplicationSecret,
		CLI:     config.Cfg.SinchCallerID,
		BaseURL: config.Cfg.SinchVoiceURL,
	}
}

// ActiveCaller is the caller pages use.
func ActiveCaller() caller.Caller {
	mu.Lock()
	defer mu.Unlock()
	return active
}

// UseCaller makes pages call through c; Start sets the configured one.
func UseCaller(c caller.Caller) {
	mu.Lock()
	defer mu.Unlock()
	active = c
}

// Start sets the caller up and moves due pages on until ctx ends.
func Start(ctx context.Context) {
	UseCaller(NewCaller())
	name := ActiveCaller().Name()
	if Live() {
		// The switch from PagerDuty isn't built yet: real alerts still go
		// there whatever the setting says.
		verb.LogPrintf(verb.Normal, "pagingMode live isn't available yet; paging runs in simulation")
	}
	verb.LogPrintf(verb.Normal, "Paging: simulation mode, calls through %s", name)
	go func() {
		t := time.NewTicker(tickInterval)
		defer t.Stop()
		for {
			Tick(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// settingInto decodes a system setting into v; false when it isn't set.
func settingInto(key string, v any) (bool, error) {
	s, err := db.GetSetting(db.SystemSettingsUserID, key)
	if err != nil || s == nil {
		return false, err
	}
	raw, err := json.Marshal(s.Value)
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, v)
}

// LoadRotation is the stored rotation, or the default.
func LoadRotation() (Rotation, error) {
	r := DefaultRotation()
	if _, err := settingInto(RotationSetting, &r); err != nil {
		return DefaultRotation(), err
	}
	if r.Users == nil {
		r.Users = []string{}
	}
	return r, nil
}

// LoadPolicy is the stored policy, or the default.
func LoadPolicy() (Policy, error) {
	p := DefaultPolicy()
	if ok, err := settingInto(PolicySetting, &p); err != nil || !ok {
		return DefaultPolicy(), err
	}
	return p, nil
}

// LoadSchedule is the rotation with the overrides that haven't ended by
// since.
func LoadSchedule(since time.Time) (Schedule, error) {
	r, err := LoadRotation()
	if err != nil {
		return Schedule{}, err
	}
	o, err := db.ListOnCallOverrides(since)
	if err != nil {
		return Schedule{}, err
	}
	return Schedule{Rotation: r, Overrides: o}, nil
}

// SaveRotation stores the rotation; validate it first.
func SaveRotation(r Rotation) error {
	_, err := db.SaveSetting(db.SystemSettingsUserID, RotationSetting, r)
	return err
}

// SavePolicy stores the policy; validate it first.
func SavePolicy(p Policy) error {
	_, err := db.SaveSetting(db.SystemSettingsUserID, PolicySetting, p)
	return err
}

// Phone is a user's phone number, "" when they haven't set one.
func Phone(username string) string {
	s, err := db.GetSetting(username, PhoneSetting)
	if err != nil || s == nil {
		return ""
	}
	v, _ := s.Value.(string)
	return v
}

// SetPhone stores a user's phone number; "" removes it.
func SetPhone(username, phone string) error {
	if phone == "" {
		return db.DeleteSetting(username, PhoneSetting)
	}
	if !caller.ValidNumber(phone) {
		return fmt.Errorf("give the number in international form, e.g. +358401234567")
	}
	_, err := db.SaveSetting(username, PhoneSetting, phone)
	return err
}

// Alert is what a page is for.
type Alert struct {
	IncidentID int64
	Simulated  bool
	Kind       string
	Subject    string
	Summary    string
	CreatedBy  string
}

// ErrNotLive refuses a real alert while paging runs in simulation.
var ErrNotLive = errors.New("paging runs in simulation: only simulated alerts page")

// Trigger starts paging for an alert: its first step runs at once.
func Trigger(ctx context.Context, a Alert) (*models.Page, error) {
	if !a.Simulated {
		// Real alerts stay with PagerDuty until the switch.
		return nil, ErrNotLive
	}
	t := now().UTC()
	p := &models.Page{
		IncidentID: a.IncidentID, Simulated: a.Simulated, Kind: a.Kind, Subject: a.Subject,
		Summary: a.Summary, Status: models.PageStatusTriggered, NextStepAt: &t, TriggeredAt: t,
		CreatedBy: a.CreatedBy,
	}
	if err := db.CreatePage(p); err != nil {
		return nil, err
	}
	Tick(ctx)
	return db.GetPage(p.ID)
}

// Tick runs the steps that are due.
func Tick(ctx context.Context) {
	mu.Lock()
	defer mu.Unlock()
	t := now()
	pages, err := db.DuePages(t)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Paging: failed to read due pages: %v", err)
		return
	}
	if len(pages) == 0 {
		return
	}
	policy, err := LoadPolicy()
	if err != nil {
		verb.LogPrintf(verb.Normal, "Paging: failed to read the policy, using the default: %v", err)
	}
	sched, err := LoadSchedule(t)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Paging: failed to read the rotation: %v", err)
	}
	for i := range pages {
		runStep(ctx, &pages[i], policy, sched, t)
	}
}

// runStep calls the people of a page's due step and schedules the next.
// Called with mu held.
func runStep(ctx context.Context, p *models.Page, policy Policy, sched Schedule, t time.Time) {
	i := p.Step
	if i >= len(policy.Steps) {
		i = len(policy.Steps) - 1
	}
	step := policy.Steps[i]

	users := sched.Targets(step, t)
	if len(users) == 0 {
		record(&models.PageNotification{PageID: p.ID, Step: i, Status: models.PageNotificationSkipped,
			Detail: "nobody is on call"})
	}
	for _, u := range users {
		n := &models.PageNotification{PageID: p.ID, Step: i, Username: u, Phone: Phone(u), Provider: active.Name()}
		if n.Phone == "" {
			n.Status, n.Detail = models.PageNotificationSkipped, "no phone number"
			record(n)
			continue
		}
		id, err := active.Call(ctx, caller.Call{To: n.Phone, Text: CallText(p, sched.Rotation.location()), Menu: true})
		if err != nil {
			n.Status, n.Detail = models.PageNotificationFailed, err.Error()
			verb.LogPrintf(verb.Normal, "Paging: call to %s for page %d failed: %v", u, p.ID, err)
		} else {
			n.Status, n.ProviderID = models.PageNotificationCalling, id
		}
		record(n)
	}

	var next *time.Time
	nextStep := i
	if i+1 < len(policy.Steps) {
		nextStep = i + 1
		at := p.TriggeredAt.Add(time.Duration(policy.Steps[nextStep].AfterMinutes) * time.Minute)
		next = &at
	} else if policy.RepeatMinutes > 0 {
		at := t.Add(time.Duration(policy.RepeatMinutes) * time.Minute)
		next = &at
	}
	if _, err := db.AdvancePage(p.ID, nextStep, next); err != nil {
		verb.LogPrintf(verb.Normal, "Paging: failed to advance page %d: %v", p.ID, err)
	}
}

func record(n *models.PageNotification) {
	if err := db.AddPageNotification(n); err != nil {
		verb.LogPrintf(verb.Normal, "Paging: failed to record a call for page %d: %v", n.PageID, err)
	}
}

// CallText is what a page's call reads.
func CallText(p *models.Page, loc *time.Location) string {
	text := ""
	if p.Simulated {
		text = "This is a test. "
	}
	text += "jman alert. " + p.Summary
	if p.Summary != "" && p.Summary[len(p.Summary)-1] != '.' {
		text += "."
	}
	text += " Triggered at " + p.TriggeredAt.In(loc).Format("15:04") + "."
	return caller.Truncate(text)
}

// Ack acknowledges a page: no more calls are made for it. It reports false
// when the page wasn't triggered.
func Ack(pageID int64, by, via string) (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	return db.AckPage(pageID, by, via, now())
}

// Resolve ends a page, acknowledged or not.
func Resolve(pageID int64, by string) (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	return db.ResolvePage(pageID, by, now())
}

// Keypress handles a call's menu result: value is the menu's return
// value (caller.MenuAck when 1 was pressed), "" when nothing was. It
// returns what the call says before it hangs up.
func Keypress(provider, callID, value string) string {
	mu.Lock()
	defer mu.Unlock()
	n, err := db.GetPageNotificationByProviderID(provider, callID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Paging: keypress for unknown call %s/%s: %v", provider, callID, err)
		return "Goodbye."
	}
	if value != caller.MenuAck {
		_ = db.UpdatePageNotification(n.ID, models.PageNotificationNoAck, "answered, no keypress")
		return "No key was pressed. Goodbye."
	}
	page, err := db.GetPage(n.PageID)
	if err != nil {
		return "Goodbye."
	}
	switch page.Status {
	case models.PageStatusAcked:
		_ = db.UpdatePageNotification(n.ID, models.PageNotificationAnswered, "pressed 1; already acknowledged by "+page.AckedBy)
		return "Already acknowledged by " + page.AckedBy + ". Goodbye."
	case models.PageStatusResolved:
		_ = db.UpdatePageNotification(n.ID, models.PageNotificationAnswered, "pressed 1; already resolved")
		return "This alert is already resolved. Goodbye."
	}
	if _, err := db.AckPage(page.ID, n.Username, ViaPhone, now()); err != nil {
		verb.LogPrintf(verb.Normal, "Paging: failed to acknowledge page %d: %v", page.ID, err)
		return "Sorry, the acknowledgement failed. Please acknowledge in jman."
	}
	_ = db.UpdatePageNotification(n.ID, models.PageNotificationAcked, "pressed 1")
	return "Acknowledged. Thank you."
}

// CallEnded records how a call ended: Sinch's DiCE result (ANSWERED,
// NOANSWER, BUSY, FAILED) and reason. An acknowledged call keeps its
// status.
func CallEnded(provider, callID, result, reason string) {
	mu.Lock()
	defer mu.Unlock()
	n, err := db.GetPageNotificationByProviderID(provider, callID)
	if err != nil {
		return
	}
	status := models.PageNotificationFailed
	switch result {
	case "ANSWERED":
		status = models.PageNotificationNoAck
		if n.Status != models.PageNotificationCalling {
			// The keypress already set it.
			return
		}
	case "NOANSWER":
		status = models.PageNotificationNoAnswer
	case "BUSY":
		status = models.PageNotificationBusy
	}
	detail := result
	if reason != "" {
		detail += " (" + reason + ")"
	}
	_ = db.UpdatePageNotification(n.ID, status, detail)
}
