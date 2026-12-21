package paging

import (
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

func helsinki(t *testing.T, s string) time.Time {
	t.Helper()
	loc, _ := time.LoadLocation("Europe/Helsinki")
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func testRotation() Rotation {
	return Rotation{Users: []string{"anna", "ben", "cia"}, Start: "2026-12-07", HandoffTime: "09:00",
		Timezone: "Europe/Helsinki", ShiftDays: 7}
}

func TestRotationOnCall(t *testing.T) {
	s := Schedule{Rotation: testRotation()}
	cases := map[string]string{
		"2026-12-07 09:00": "anna",
		"2026-12-14 08:59": "anna",
		"2026-12-14 09:00": "ben",
		"2026-12-21 12:00": "cia",
		"2026-12-28 09:00": "anna",
		"2026-12-07 08:59": "cia", // before the start, the rotation runs backwards
		"2026-11-30 09:00": "cia",
		"2026-11-23 09:00": "ben",
		// Across the spring daylight saving change the handoff stays at 09:00.
		"2027-03-29 08:59": "anna",
		"2027-03-29 09:00": "ben",
	}
	for at, want := range cases {
		if got, _ := s.OnCallAt(helsinki(t, at)); got != want {
			t.Errorf("%s: on call %q, want %q", at, got, want)
		}
	}
}

func TestOverridesAndBackup(t *testing.T) {
	s := Schedule{Rotation: testRotation(), Overrides: []models.OnCallOverride{
		{ID: 1, Username: "ben", StartsAt: helsinki(t, "2026-12-08 18:00"), EndsAt: helsinki(t, "2026-12-09 09:00")},
		// A newer override wins where they overlap.
		{ID: 2, Username: "dan", StartsAt: helsinki(t, "2026-12-09 00:00"), EndsAt: helsinki(t, "2026-12-09 06:00")},
	}}
	at := func(s2 string) time.Time { return helsinki(t, s2) }

	if u, ov := s.OnCallAt(at("2026-12-08 20:00")); u != "ben" || !ov {
		t.Fatalf("override: %s %v", u, ov)
	}
	if u, _ := s.OnCallAt(at("2026-12-09 01:00")); u != "dan" {
		t.Fatalf("newer override: %s", u)
	}
	if u, ov := s.OnCallAt(at("2026-12-09 09:00")); u != "anna" || ov {
		t.Fatalf("after override: %s %v", u, ov)
	}
	// Backup is the next in the rotation after whoever is on call.
	if b := s.BackupAt(at("2026-12-08 12:00")); b != "ben" {
		t.Fatalf("backup of anna: %s", b)
	}
	if b := s.BackupAt(at("2026-12-08 20:00")); b != "cia" {
		t.Fatalf("backup of ben: %s", b)
	}
	// dan isn't in the rotation: the rotation's own user backs him up.
	if b := s.BackupAt(at("2026-12-09 01:00")); b != "anna" {
		t.Fatalf("backup of dan: %s", b)
	}
	if e := s.EveryoneAt(at("2026-12-09 01:00")); len(e) != 4 || e[0] != "dan" {
		t.Fatalf("everyone: %v", e)
	}

	shifts := s.Shifts(at("2026-12-08 00:00"), at("2026-12-15 00:00"))
	want := []struct {
		user string
		ov   bool
	}{{"anna", false}, {"ben", true}, {"dan", true}, {"ben", true}, {"anna", false}, {"ben", false}}
	if len(shifts) != len(want) {
		t.Fatalf("shifts: %+v", shifts)
	}
	for i, w := range want {
		if shifts[i].Username != w.user || shifts[i].Override != w.ov {
			t.Errorf("shift %d: %+v, want %s %v", i, shifts[i], w.user, w.ov)
		}
	}
}

func TestTargets(t *testing.T) {
	solo := Schedule{Rotation: Rotation{Users: []string{"anna"}, Start: "2026-12-07", HandoffTime: "09:00",
		Timezone: "Europe/Helsinki", ShiftDays: 7}}
	now := helsinki(t, "2026-12-10 03:00")
	// Nobody to back anna up: she is called again.
	if got := solo.Targets(Step{Target: TargetBackup}, now); len(got) != 1 || got[0] != "anna" {
		t.Fatalf("backup of a single user: %v", got)
	}
	empty := Schedule{Rotation: DefaultRotation()}
	if got := empty.Targets(Step{Target: TargetOnCall}, now); len(got) != 0 {
		t.Fatalf("empty rotation: %v", got)
	}
}

func TestPolicyValidate(t *testing.T) {
	if err := DefaultPolicy().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Policy{
		{},
		{Steps: []Step{{AfterMinutes: 5, Target: TargetOnCall}}},
		{Steps: []Step{{AfterMinutes: 0, Target: "boss"}}},
		{Steps: []Step{{AfterMinutes: 0, Target: TargetOnCall}, {AfterMinutes: 0, Target: TargetBackup}}},
		{Steps: []Step{{AfterMinutes: 0, Target: TargetOnCall}}, RepeatMinutes: 1},
	}
	for i, p := range bad {
		if p.Validate() == nil {
			t.Errorf("policy %d accepted", i)
		}
	}
}

func TestRotationValidate(t *testing.T) {
	known := func(u string) bool { return u == "anna" || u == "ben" }
	r := testRotation()
	r.Users = []string{"anna", "ben"}
	if err := r.Validate(known); err != nil {
		t.Fatal(err)
	}
	for _, mod := range []func(*Rotation){
		func(r *Rotation) { r.Users = []string{"anna", "anna"} },
		func(r *Rotation) { r.Users = []string{"zed"} },
		func(r *Rotation) { r.Timezone = "Mars/Base" },
		func(r *Rotation) { r.HandoffTime = "25:00" },
		func(r *Rotation) { r.ShiftDays = 0 },
	} {
		bad := r
		bad.Users = append([]string{}, r.Users...)
		mod(&bad)
		if bad.Validate(known) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
