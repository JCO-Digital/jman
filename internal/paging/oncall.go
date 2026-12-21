// Package paging is jman's own on-call: a rotation with overrides, an
// escalation policy, and pages that call people until someone
// acknowledges (docs/paging.md). It replaces PagerDuty; until the switch
// (pagingMode = live) only simulated alerts page.
package paging

import (
	"fmt"
	"sort"
	"time"
	_ "time/tzdata" // the rotation's time zone, on servers without zoneinfo

	"github.com/JCO-Digital/jman/internal/models"
)

// Rotation hands the on-call shift from one user to the next.
type Rotation struct {
	// Users take turns in this order.
	Users []string `json:"users"`
	// Start is the date (YYYY-MM-DD) the first user's first shift starts.
	Start string `json:"start"`
	// HandoffTime is the time of day (HH:MM) shifts change.
	HandoffTime string `json:"handoff_time"`
	// Timezone is where Start and HandoffTime are.
	Timezone string `json:"timezone"`
	// ShiftDays is how long one shift is.
	ShiftDays int `json:"shift_days"`
}

// DefaultRotation is the rotation before anyone has set one.
func DefaultRotation() Rotation {
	return Rotation{Users: []string{}, Start: "2026-01-05", HandoffTime: "09:00", Timezone: "Europe/Helsinki", ShiftDays: 7}
}

// Validate checks a rotation; known reports whether a username is a jman
// user.
func (r Rotation) Validate(known func(string) bool) error {
	if _, err := time.LoadLocation(r.Timezone); err != nil || r.Timezone == "" {
		return fmt.Errorf("unknown time zone %q", r.Timezone)
	}
	if _, err := time.Parse("2006-01-02", r.Start); err != nil {
		return fmt.Errorf("start must be a date (YYYY-MM-DD)")
	}
	if _, err := time.Parse("15:04", r.HandoffTime); err != nil {
		return fmt.Errorf("handoff time must be HH:MM")
	}
	if r.ShiftDays < 1 || r.ShiftDays > 28 {
		return fmt.Errorf("a shift is 1 to 28 days")
	}
	seen := map[string]bool{}
	for _, u := range r.Users {
		if !known(u) {
			return fmt.Errorf("unknown user %q", u)
		}
		if seen[u] {
			return fmt.Errorf("%s is in the rotation twice", u)
		}
		seen[u] = true
	}
	return nil
}

func (r Rotation) location() *time.Location {
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// shiftStart is when shift n starts (shift 0 is the first user's first).
// Shifts are counted in calendar days, so a shift keeps its handoff time
// across daylight saving changes.
func (r Rotation) shiftStart(n int) time.Time {
	loc := r.location()
	d, _ := time.Parse("2006-01-02", r.Start)
	hm, _ := time.Parse("15:04", r.HandoffTime)
	return time.Date(d.Year(), d.Month(), d.Day()+n*r.ShiftDays, hm.Hour(), hm.Minute(), 0, 0, loc)
}

// shiftAt is the number of the shift t is in.
func (r Rotation) shiftAt(t time.Time) int {
	if r.ShiftDays < 1 {
		return 0
	}
	length := time.Duration(r.ShiftDays) * 24 * time.Hour
	n := int(t.Sub(r.shiftStart(0)) / length)
	if t.Before(r.shiftStart(0)) {
		n--
	}
	// The estimate is off by at most one near a daylight saving change.
	for t.Before(r.shiftStart(n)) {
		n--
	}
	for !t.Before(r.shiftStart(n + 1)) {
		n++
	}
	return n
}

// userOfShift is the rotation's user for shift n, "" without users.
func (r Rotation) userOfShift(n int) string {
	if len(r.Users) == 0 {
		return ""
	}
	i := n % len(r.Users)
	if i < 0 {
		i += len(r.Users)
	}
	return r.Users[i]
}

// Schedule is who is on call: the rotation with its overrides.
type Schedule struct {
	Rotation  Rotation
	Overrides []models.OnCallOverride
}

// override is the override in force at t: the newest that covers it.
func (s Schedule) override(t time.Time) *models.OnCallOverride {
	var best *models.OnCallOverride
	for i := range s.Overrides {
		o := &s.Overrides[i]
		if !t.Before(o.StartsAt) && t.Before(o.EndsAt) && (best == nil || o.ID > best.ID) {
			best = o
		}
	}
	return best
}

// OnCallAt is who is on call at t, "" when nobody is, and whether an
// override put them there.
func (s Schedule) OnCallAt(t time.Time) (string, bool) {
	if o := s.override(t); o != nil {
		return o.Username, true
	}
	return s.Rotation.userOfShift(s.Rotation.shiftAt(t)), false
}

// BackupAt is the second person to call at t: the one after the on-call
// person in the rotation, or the rotation's own user when an override put
// someone outside it on call. "" when there is nobody else.
func (s Schedule) BackupAt(t time.Time) string {
	oncall, _ := s.OnCallAt(t)
	r := s.Rotation
	if len(r.Users) == 0 {
		return ""
	}
	for i, u := range r.Users {
		if u == oncall {
			if next := r.Users[(i+1)%len(r.Users)]; next != oncall {
				return next
			}
			return ""
		}
	}
	if u := r.userOfShift(r.shiftAt(t)); u != oncall {
		return u
	}
	return ""
}

// EveryoneAt is everyone to call at t: the on-call person, then the
// rotation.
func (s Schedule) EveryoneAt(t time.Time) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	oncall, _ := s.OnCallAt(t)
	add(oncall)
	for _, u := range s.Rotation.Users {
		add(u)
	}
	return out
}

// Shift is a stretch of time with one person on call.
type Shift struct {
	Username string    `json:"username"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Override bool      `json:"override"`
}

// Shifts is who is on call from from to to, in stretches.
func (s Schedule) Shifts(from, to time.Time) []Shift {
	if !from.Before(to) {
		return nil
	}
	cuts := []time.Time{from, to}
	if s.Rotation.ShiftDays >= 1 {
		for n := s.Rotation.shiftAt(from) + 1; ; n++ {
			t := s.Rotation.shiftStart(n)
			if !t.Before(to) {
				break
			}
			cuts = append(cuts, t)
		}
	}
	for _, o := range s.Overrides {
		for _, t := range []time.Time{o.StartsAt, o.EndsAt} {
			if t.After(from) && t.Before(to) {
				cuts = append(cuts, t)
			}
		}
	}
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].Before(cuts[j]) })

	var out []Shift
	for i := 0; i+1 < len(cuts); i++ {
		a, b := cuts[i], cuts[i+1]
		if !a.Before(b) {
			continue
		}
		u, ov := s.OnCallAt(a)
		if n := len(out); n > 0 && out[n-1].Username == u && out[n-1].Override == ov {
			out[n-1].End = b
			continue
		}
		out = append(out, Shift{Username: u, Start: a, End: b, Override: ov})
	}
	return out
}

// Policy targets: whom a step calls.
const (
	TargetOnCall   = "oncall"
	TargetBackup   = "backup"
	TargetEveryone = "everyone"
)

// Step is one escalation step: AfterMinutes after the page is triggered,
// call Target.
type Step struct {
	AfterMinutes int    `json:"after_minutes"`
	Target       string `json:"target"`
}

// Policy is the escalation policy: its steps, and how often the last one
// repeats until someone acknowledges (0: it doesn't).
type Policy struct {
	Steps         []Step `json:"steps"`
	RepeatMinutes int    `json:"repeat_minutes"`
}

// DefaultPolicy is the policy before anyone has set one.
func DefaultPolicy() Policy {
	return Policy{
		Steps: []Step{
			{AfterMinutes: 0, Target: TargetOnCall},
			{AfterMinutes: 5, Target: TargetOnCall},
			{AfterMinutes: 10, Target: TargetBackup},
			{AfterMinutes: 20, Target: TargetEveryone},
		},
		RepeatMinutes: 10,
	}
}

// Validate checks a policy.
func (p Policy) Validate() error {
	if len(p.Steps) == 0 || len(p.Steps) > 10 {
		return fmt.Errorf("a policy has 1 to 10 steps")
	}
	if p.Steps[0].AfterMinutes != 0 {
		return fmt.Errorf("the first step is at 0 minutes")
	}
	for i, st := range p.Steps {
		switch st.Target {
		case TargetOnCall, TargetBackup, TargetEveryone:
		default:
			return fmt.Errorf("step %d: unknown target %q", i+1, st.Target)
		}
		if i > 0 && st.AfterMinutes <= p.Steps[i-1].AfterMinutes {
			return fmt.Errorf("step %d must come after step %d", i+1, i)
		}
		if st.AfterMinutes > 24*60 {
			return fmt.Errorf("step %d: at most a day", i+1)
		}
	}
	if p.RepeatMinutes != 0 && (p.RepeatMinutes < 2 || p.RepeatMinutes > 24*60) {
		return fmt.Errorf("repeat is 0 (off) or 2 to 1440 minutes")
	}
	return nil
}

// Targets is whom step st calls at t.
func (s Schedule) Targets(st Step, t time.Time) []string {
	switch st.Target {
	case TargetBackup:
		if b := s.BackupAt(t); b != "" {
			return []string{b}
		}
		// Nobody else: call the on-call person again.
		fallthrough
	case TargetOnCall:
		if u, _ := s.OnCallAt(t); u != "" {
			return []string{u}
		}
		return nil
	case TargetEveryone:
		return s.EveryoneAt(t)
	}
	return nil
}
