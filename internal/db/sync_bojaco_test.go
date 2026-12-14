package db

import (
	"testing"

	"github.com/JCO-Digital/jman/internal/fetch/bojaco"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/utils"
)

func bojacoTestList(sites ...bojaco.Site) *bojaco.List {
	return &bojaco.List{
		Version: bojaco.ListVersion,
		Servers: []bojaco.Server{{Key: "app-01", Name: "edge-app-01", IPv4: "192.0.2.10", SSHPort: 22}},
		Sites:   sites,
	}
}

func bojacoTestSite(id, domain string) bojaco.Site {
	return bojaco.Site{
		ID: id, Server: "app-01", Domain: domain, PHPVersion: "8.4", IsWordpress: true,
		SSHHost: "192.0.2.10", SSHPort: 22, SSHUser: id, Home: "/sites/" + domain, SitePath: "files",
	}
}

func TestSyncBojacoIntoInventory(t *testing.T) {
	setupTaskRepoTest(t)

	if _, err := SyncBojacoIntoInventory(bojacoTestList(bojacoTestSite("wppilot", "wp-pilot.dev.example.com"))); err != nil {
		t.Fatal(err)
	}

	srv, err := GetManagedServer(utils.BojacoServerUUID("app-01"))
	if err != nil || srv == nil {
		t.Fatalf("server: %+v, %v", srv, err)
	}
	if srv.Provider != models.ProviderBojaco || srv.Name != "edge-app-01" || srv.IPAddress != "192.0.2.10" || srv.ProviderServerID != "app-01" {
		t.Errorf("unexpected server: %+v", srv)
	}

	site, err := GetManagedSite(utils.BojacoSiteUUID("wppilot"))
	if err != nil || site == nil {
		t.Fatalf("site: %+v, %v", site, err)
	}
	if site.Provider != models.ProviderBojaco || site.ProviderSiteID != "wppilot" || site.Domain != "wp-pilot.dev.example.com" ||
		site.SSHHost != "192.0.2.10" || site.SSHUser != "wppilot" || site.SitePath != "files" ||
		site.ConnectionType != "ssh" || !site.CanWPCLI || site.HasAgent || site.Status != "active" {
		t.Errorf("unexpected site: %+v", site)
	}
	if site.ServerID == nil || *site.ServerID != srv.ID {
		t.Errorf("site server_id = %v, want %s", site.ServerID, srv.ID)
	}
	// A dev domain is classified like a new SpinupWP site.
	if env, _ := GetSiteEnvironment(site.ID); env != string(models.SiteEnvironmentDevelopment) {
		t.Errorf("environment = %q, want development", env)
	}
}

func TestSyncBojacoMarksRemovedSites(t *testing.T) {
	setupTaskRepoTest(t)
	status := func(id string) string {
		t.Helper()
		ms, err := GetManagedSite(utils.BojacoSiteUUID(id))
		if err != nil || ms == nil {
			t.Fatalf("site %s: %+v, %v", id, ms, err)
		}
		return ms.Status
	}
	manual := models.ManagedSite{ID: "manual-1", Provider: "manual", Domain: "manual.example", Status: "active"}
	if err := SaveManagedSite(manual); err != nil {
		t.Fatal(err)
	}
	a, b := bojacoTestSite("a", "a.example"), bojacoTestSite("b", "b.example")

	if _, err := SyncBojacoIntoInventory(bojacoTestList(a, b)); err != nil {
		t.Fatal(err)
	}
	result, err := SyncBojacoIntoInventory(bojacoTestList(a))
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 1 || status("a") != "active" || status("b") != SiteStatusRemoved {
		t.Errorf("after b left the list: removed=%d a=%q b=%q", result.Removed, status("a"), status("b"))
	}
	if ms, _ := GetManagedSite("manual-1"); ms == nil || ms.Status != "active" {
		t.Errorf("manual site touched: %+v", ms)
	}

	// An empty list (a broken publish) removes nothing.
	if _, err := SyncBojacoIntoInventory(bojacoTestList()); err != nil {
		t.Fatal(err)
	}
	if s := status("a"); s != "active" {
		t.Errorf("empty list marked a site: %q", s)
	}

	// Listed again, it's back.
	if _, err := SyncBojacoIntoInventory(bojacoTestList(a, b)); err != nil {
		t.Fatal(err)
	}
	if s := status("b"); s != "active" {
		t.Errorf("relisted site status = %q", s)
	}
}

// A site moved from SpinupWP keeps its jman site, and SpinupWP's sync,
// while SpinupWP still lists the old site, leaves it alone.
func TestSyncBojacoTakesOverMovedSpinupWPSite(t *testing.T) {
	setupTaskRepoTest(t)
	spinupServers := []models.Server{{ID: 101, Name: "lon1.spinupwp.com"}}
	spinupSites := []models.Site{
		{ID: 201, ServerID: 101, Domain: "moved.example", SiteUser: "moved", Status: "deployed", IsWordpress: true},
		{ID: 202, ServerID: 101, Domain: "stays.example", SiteUser: "stays", Status: "deployed", IsWordpress: true},
	}
	if err := SyncSpinupWPIntoInventory(spinupServers, spinupSites); err != nil {
		t.Fatal(err)
	}
	movedID := utils.SpinupWPSiteUUID(201)

	moved := bojacoTestSite("moved", "moved.example")
	old := "201"
	moved.MovedFromSpinupWP = &old
	if _, err := SyncBojacoIntoInventory(bojacoTestList(moved)); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		ms, err := GetManagedSite(movedID)
		if err != nil || ms == nil {
			t.Fatalf("%s: moved site: %+v, %v", when, ms, err)
		}
		if ms.Provider != models.ProviderBojaco || ms.ProviderSiteID != "moved" || ms.SSHHost != "192.0.2.10" || ms.Status != "active" {
			t.Errorf("%s: moved site = %+v", when, ms)
		}
	}
	check("after the bojaco sync")
	if ms, _ := GetManagedSite(utils.BojacoSiteUUID("moved")); ms != nil {
		t.Errorf("moved site also got a new row: %+v", ms)
	}

	// SpinupWP still lists it, then deletes it.
	if err := SyncSpinupWPIntoInventory(spinupServers, spinupSites); err != nil {
		t.Fatal(err)
	}
	check("after a SpinupWP sync that still lists it")
	if err := SyncSpinupWPIntoInventory(spinupServers, spinupSites[1:]); err != nil {
		t.Fatal(err)
	}
	check("after SpinupWP deleted it")
	if ms, _ := GetManagedSite(utils.SpinupWPSiteUUID(202)); ms == nil || ms.Provider != "spinupwp" || ms.Status != "deployed" {
		t.Errorf("the other SpinupWP site: %+v", ms)
	}
}
