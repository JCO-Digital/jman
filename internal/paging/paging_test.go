package paging

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/caller"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// recorder is a caller that remembers its calls.
type recorder struct {
	mu    sync.Mutex
	calls []caller.Call
	fail  string // a number whose calls fail
}

func (r *recorder) Name() string { return "test" }

func (r *recorder) Call(_ context.Context, c caller.Call) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.To == r.fail {
		return "", fmt.Errorf("provider down")
	}
	r.calls = append(r.calls, c)
	return fmt.Sprintf("call-%d", len(r.calls)), nil
}

func (r *recorder) to() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		out = append(out, c.To)
	}
	return out
}

func setup(t *testing.T) (*recorder, *time.Time) {
	t.Helper()
	old := config.RunData.DataDir
	config.RunData.DataDir = t.TempDir()
	if err := db.InitInventory(); err != nil {
		t.Fatal(err)
	}
	if err := db.InitAPI(); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	clock := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	oldCaller, oldNow := active, now
	active, now = rec, func() time.Time { return clock }
	t.Cleanup(func() {
		db.Close()
		config.RunData.DataDir = old
		active, now = oldCaller, oldNow
	})

	r := testRotation()
	if err := SaveRotation(r); err != nil {
		t.Fatal(err)
	}
	for u, phone := range map[string]string{"anna": "+358401000001", "ben": "+358401000002"} {
		if err := SetPhone(u, phone); err != nil {
			t.Fatal(err)
		}
	}
	// cia has no phone number.
	return rec, &clock
}

func TestEscalation(t *testing.T) {
	rec, clock := setup(t)
	ctx := context.Background()

	if _, err := Trigger(ctx, Alert{Kind: "uptime", Subject: "example.fi", Summary: "Site example.fi is down"}); err != ErrNotLive {
		t.Fatalf("real alert in simulation: %v", err)
	}

	p, err := Trigger(ctx, Alert{Simulated: true, Kind: "uptime", Subject: "example.fi",
		Summary: "Site example.fi is down", CreatedBy: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-10 is anna's week: she is called at once.
	if got := rec.to(); len(got) != 1 || got[0] != "+358401000001" {
		t.Fatalf("first step calls %v", got)
	}
	if !strings.HasPrefix(rec.calls[0].Text, "This is a test. jman alert. Site example.fi is down. Triggered at 03:00.") || !rec.calls[0].Menu {
		t.Fatalf("call text %q", rec.calls[0].Text)
	}

	// Nothing more until the next step is due.
	Tick(ctx)
	if len(rec.to()) != 1 {
		t.Fatalf("called again too early: %v", rec.to())
	}
	*clock = clock.Add(5 * time.Minute)
	Tick(ctx) // step 2: anna again
	*clock = clock.Add(5 * time.Minute)
	Tick(ctx) // step 3: backup ben
	if got := rec.to(); len(got) != 3 || got[1] != "+358401000001" || got[2] != "+358401000002" {
		t.Fatalf("steps 2 and 3 call %v", got)
	}

	*clock = clock.Add(10 * time.Minute)
	Tick(ctx) // step 4: everyone; cia has no number
	page, _ := db.GetPage(p.ID)
	var skipped int
	for _, n := range page.Notifications {
		if n.Status == models.PageNotificationSkipped && n.Username == "cia" {
			skipped++
		}
	}
	if len(rec.to()) != 5 || skipped != 1 {
		t.Fatalf("everyone: calls %v, skipped %d", rec.to(), skipped)
	}

	// Ben presses 1 on his call.
	if msg := Keypress("test", "call-5", caller.MenuAck); msg != "Acknowledged. Thank you." {
		t.Fatalf("keypress: %q", msg)
	}
	page, _ = db.GetPage(p.ID)
	if page.Status != models.PageStatusAcked || page.AckedBy != "ben" || page.AckedVia != ViaPhone {
		t.Fatalf("after ack: %+v", page)
	}
	// Anna presses 1 on hers too late.
	if msg := Keypress("test", "call-4", caller.MenuAck); !strings.Contains(msg, "Already acknowledged by ben") {
		t.Fatalf("late keypress: %q", msg)
	}
	// The call's end doesn't undo the acknowledgement.
	CallEnded("test", "call-5", "ANSWERED", "CALLEEHANGUP")
	CallEnded("test", "call-1", "NOANSWER", "TIMEOUT")
	page, _ = db.GetPage(p.ID)
	statuses := map[string]string{}
	for _, n := range page.Notifications {
		statuses[n.ProviderID] = n.Status
	}
	if statuses["call-5"] != models.PageNotificationAcked || statuses["call-1"] != models.PageNotificationNoAnswer {
		t.Fatalf("statuses %v", statuses)
	}

	// Acknowledged: no more calls, even after the repeat interval.
	*clock = clock.Add(time.Hour)
	Tick(ctx)
	if len(rec.to()) != 5 {
		t.Fatalf("called after ack: %v", rec.to())
	}
	if ok, _ := Resolve(p.ID, "admin"); !ok {
		t.Fatal("resolve failed")
	}
}

func TestRepeatAndOverride(t *testing.T) {
	rec, clock := setup(t)
	ctx := context.Background()
	if err := SavePolicy(Policy{Steps: []Step{{AfterMinutes: 0, Target: TargetOnCall}}, RepeatMinutes: 3}); err != nil {
		t.Fatal(err)
	}
	// ben covers anna tonight.
	if err := db.CreateOnCallOverride(&models.OnCallOverride{Username: "ben",
		StartsAt: clock.Add(-time.Hour), EndsAt: clock.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	p, err := Trigger(ctx, Alert{Simulated: true, Kind: "alert", Subject: "srv1", Summary: "Disk full"})
	if err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(3 * time.Minute)
	Tick(ctx)
	if got := rec.to(); len(got) != 2 || got[0] != "+358401000002" || got[1] != "+358401000002" {
		t.Fatalf("override and repeat call %v", got)
	}
	// Resolving stops the calls without an acknowledgement.
	if ok, _ := Resolve(p.ID, "monitor"); !ok {
		t.Fatal("resolve failed")
	}
	*clock = clock.Add(3 * time.Minute)
	Tick(ctx)
	if len(rec.to()) != 2 {
		t.Fatalf("called after resolve: %v", rec.to())
	}
	if ok, _ := Ack(p.ID, "anna", ViaJman); ok {
		t.Fatal("acknowledged a resolved page")
	}
}

func TestFailedCallAndEmptyRotation(t *testing.T) {
	rec, _ := setup(t)
	ctx := context.Background()
	rec.fail = "+358401000001"
	p, err := Trigger(ctx, Alert{Simulated: true, Kind: "uptime", Subject: "x", Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if n := p.Notifications; len(n) != 1 || n[0].Status != models.PageNotificationFailed || !strings.Contains(n[0].Detail, "provider down") {
		t.Fatalf("failed call: %+v", n)
	}

	if err := SaveRotation(DefaultRotation()); err != nil {
		t.Fatal(err)
	}
	p, _ = Trigger(ctx, Alert{Simulated: true, Kind: "uptime", Subject: "x", Summary: "x"})
	if n := p.Notifications; len(n) != 1 || n[0].Status != models.PageNotificationSkipped || n[0].Detail != "nobody is on call" {
		t.Fatalf("empty rotation: %+v", n)
	}
}

func TestSetPhone(t *testing.T) {
	setup(t)
	if err := SetPhone("anna", "0401234567"); err == nil {
		t.Fatal("number without country code accepted")
	}
	if err := SetPhone("anna", ""); err != nil || Phone("anna") != "" {
		t.Fatalf("remove: %v %q", err, Phone("anna"))
	}
}
