package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/utils"
	"golang.org/x/crypto/bcrypt"
)

func setupAgentTest(t *testing.T) {
	t.Helper()
	setupSettingsTest(t)

	cacheDir, err := os.MkdirTemp("", "jman-agent-cache-*")
	if err != nil {
		t.Fatalf("failed to create temp cache dir: %v", err)
	}
	oldCacheDir := config.RunData.CacheDir
	config.RunData.CacheDir = cacheDir

	t.Cleanup(func() {
		os.RemoveAll(cacheDir)
		config.RunData.CacheDir = oldCacheDir
	})

	if err := db.InitInventory(); err != nil {
		t.Fatalf("failed to init inventory DB: %v", err)
	}
}

// seedAgentSites stores SpinupWP-style inventory sites; each entry is
// {legacy site ID, legacy server ID, domain, status, is WordPress}.
func seedAgentSites(t *testing.T, sites ...agentSite) {
	t.Helper()
	for _, s := range sites {
		serverUUID := utils.SpinupWPServerUUID(s.serverID)
		if err := db.SaveManagedServer(models.ManagedServer{ID: serverUUID, Name: fmt.Sprintf("server-%d", s.serverID), Provider: "spinupwp", SSHPort: 22}); err != nil {
			t.Fatalf("failed to seed server: %v", err)
		}
		if err := db.SaveManagedSite(models.ManagedSite{
			ID:             utils.SpinupWPSiteUUID(s.id),
			ServerID:       &serverUUID,
			Provider:       "spinupwp",
			ProviderSiteID: fmt.Sprint(s.id),
			Domain:         s.domain,
			Environment:    models.SiteEnvironmentProduction,
			IsWordpress:    s.isWordpress,
			SSHUser:        "user",
			Status:         s.status,
		}); err != nil {
			t.Fatalf("failed to seed site: %v", err)
		}
	}
}

type agentSite = struct {
	id, serverID int
	domain       string
	status       string
	isWordpress  bool
}

func TestAgentManifestHandler_IncludesNonWPSites(t *testing.T) {
	setupAgentTest(t)

	seedAgentSites(t,
		agentSite{101, 5, "wp-site.com", "deployed", true},
		agentSite{102, 5, "app-site.com", "deployed", false},
		agentSite{103, 5, "pending-site.com", "deploying", true},
		agentSite{104, 9, "other-server.com", "deployed", true},
	)
	server5 := utils.SpinupWPServerUUID(5)

	req := httptest.NewRequest("GET", "/api/agent/manifest", nil)
	ctx := contextWithAgentClaims(context.Background(), &AgentClaims{TokenID: 1, ServerID: server5})
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	AgentManifestHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var manifest models.AgentManifest
	if err := json.Unmarshal(w.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("failed to decode manifest response: %v", err)
	}

	if manifest.ServerID != server5 {
		t.Errorf("ServerID = %s, want %s", manifest.ServerID, server5)
	}
	if len(manifest.Sites) != 2 {
		t.Fatalf("expected 2 deployed sites in manifest, got %d", len(manifest.Sites))
	}

	byDomain := map[string]models.AgentManifestSite{}
	for _, s := range manifest.Sites {
		byDomain[s.Domain] = s
	}
	if s := byDomain["wp-site.com"]; s.SiteID != utils.SpinupWPSiteUUID(101) || s.LegacySiteID != 101 || !s.IsWordpress {
		t.Errorf("unexpected wp-site.com entry: %+v", s)
	}
	if s := byDomain["app-site.com"]; s.SiteID != utils.SpinupWPSiteUUID(102) || s.LegacySiteID != 102 || s.IsWordpress {
		t.Errorf("unexpected app-site.com entry: %+v", s)
	}
}

func TestAgentReportHandler_AcceptsNonWPSiteData(t *testing.T) {
	setupAgentTest(t)

	seedAgentSites(t,
		agentSite{201, 5, "app.example.com", "deployed", false},
		agentSite{202, 9, "elsewhere.example.com", "deployed", true},
	)
	site201 := utils.SpinupWPSiteUUID(201)

	bytesUsed := int64(12345678)
	report := models.AgentReport{
		CollectedAt:  time.Now().UTC().Format(time.RFC3339),
		AgentVersion: "1.2.3",
		Sites: []models.AgentReportSite{
			{
				SiteID:         site201,
				DiskUsageBytes: &bytesUsed,
				TrafficHourly: []models.TrafficHourlyEntry{
					{
						Hour:          time.Now().UTC().Add(-time.Hour).Truncate(time.Hour).Format(time.RFC3339),
						RequestsTotal: 100,
						RequestsHuman: 80,
						RequestsBot:   20,
					},
				},
			},
		},
	}

	body, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("failed to marshal report: %v", err)
	}

	req := httptest.NewRequest("POST", "/api/agent/report", bytes.NewBuffer(body))
	ctx := contextWithAgentClaims(context.Background(), &AgentClaims{TokenID: 1, ServerID: utils.SpinupWPServerUUID(5)})
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	AgentReportHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]int
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode report response: %v", err)
	}
	if resp["accepted"] != 1 || resp["rejected"] != 0 {
		t.Errorf("expected 1 accepted, 0 rejected, got %+v", resp)
	}

	diskUsageMap, err := db.GetLatestSiteDiskUsage()
	if err != nil {
		t.Fatalf("failed to query disk usage: %v", err)
	}
	if usage, ok := diskUsageMap[site201]; !ok || usage.BytesUsed != 12345678 {
		t.Errorf("expected disk usage 12345678 for site 201, got %+v", usage)
	}
}

func TestAgentToken_VerificationAndUpgrade(t *testing.T) {
	setupAgentTest(t)

	// 1. Create a new token (should be sha256)
	token, plaintext, err := db.CreateAgentToken(utils.SpinupWPServerUUID(10), "test-server", "test desc", "admin")
	if err != nil {
		t.Fatalf("failed to create agent token: %v", err)
	}

	claims, err := db.VerifyAgentToken(plaintext)
	if err != nil {
		t.Fatalf("failed to verify sha256 token: %v", err)
	}
	if claims.ServerID != utils.SpinupWPServerUUID(10) || claims.TokenID != token.ID {
		t.Errorf("unexpected claims: %+v", claims)
	}

	// 2. Insert a legacy bcrypt token
	legacySecret := "legacySecretValue1234567890123456"
	legacyBcryptHash, err := bcrypt.GenerateFromPassword([]byte(legacySecret), 10)
	if err != nil {
		t.Fatalf("failed to generate bcrypt hash: %v", err)
	}

	dbConn := db.GetAPIDB()
	res, err := dbConn.Exec(
		`INSERT INTO agent_tokens (server_id, server_name, token_hash, token_prefix, description, created_by)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		utils.SpinupWPServerUUID(20), "legacy-server", string(legacyBcryptHash), legacySecret[:8], "legacy", "admin",
	)
	if err != nil {
		t.Fatalf("failed to insert legacy token: %v", err)
	}
	legacyID, _ := res.LastInsertId()
	legacyPlaintext := fmt.Sprintf("%d.%s", legacyID, legacySecret)

	// Verify legacy token
	legacyClaims, err := db.VerifyAgentToken(legacyPlaintext)
	if err != nil {
		t.Fatalf("failed to verify legacy token: %v", err)
	}
	if legacyClaims.ServerID != utils.SpinupWPServerUUID(20) || legacyClaims.TokenID != int(legacyID) {
		t.Errorf("unexpected claims for legacy token: %+v", legacyClaims)
	}

	// Check that the hash in the database was transparently migrated to sha256
	var updatedHash string
	err = dbConn.QueryRow("SELECT token_hash FROM agent_tokens WHERE id = ?", legacyID).Scan(&updatedHash)
	if err != nil {
		t.Fatalf("failed to query updated token hash: %v", err)
	}
	if !strings.HasPrefix(updatedHash, "sha256:") {
		t.Errorf("expected hash to be upgraded to sha256 prefix, got %s", updatedHash)
	}

	// Verify again using the newly upgraded sha256 hash
	secondVerifyClaims, err := db.VerifyAgentToken(legacyPlaintext)
	if err != nil {
		t.Fatalf("failed to verify upgraded token: %v", err)
	}
	if secondVerifyClaims.ServerID != utils.SpinupWPServerUUID(20) {
		t.Errorf("unexpected claims on second verify: %+v", secondVerifyClaims)
	}
}

// A WP_ENVIRONMENT_TYPE that doesn't match the site's environment is
// stored and a job queued to set it; a matching one queues nothing.
func TestAgentReportHandler_WPEnvironment(t *testing.T) {
	setupAgentTest(t)
	serverUUID := utils.SpinupWPServerUUID(5)
	if err := db.SaveManagedServer(models.ManagedServer{ID: serverUUID, Name: "server-5", Provider: "spinupwp", SSHPort: 22}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{301, 302} {
		if err := db.SaveManagedSite(models.ManagedSite{
			ID: utils.SpinupWPSiteUUID(id), ServerID: &serverUUID, Provider: "spinupwp", ProviderSiteID: fmt.Sprint(id),
			Domain: fmt.Sprintf("site%d.example.com", id), Environment: models.SiteEnvironmentProduction,
			IsWordpress: true, CanWPCLI: true, SSHUser: "user", Status: "deployed",
		}); err != nil {
			t.Fatal(err)
		}
	}
	staging, production := utils.SpinupWPSiteUUID(301), utils.SpinupWPSiteUUID(302)
	// The classification wins over the inventory's environment.
	if err := db.SetSiteEnvironment(staging, "staging", "test"); err != nil {
		t.Fatal(err)
	}

	no, prod, unset := false, "production", ""
	report := models.AgentReport{Sites: []models.AgentReportSite{
		{SiteID: staging, IsMultisite: &no, DisallowFileMods: &no, WPEnvironmentType: &prod, WPEnvironmentComputed: &no},
		{SiteID: production, IsMultisite: &no, DisallowFileMods: &no, WPEnvironmentType: &unset, WPEnvironmentComputed: &no},
	}}
	body, _ := json.Marshal(report)
	req := httptest.NewRequest("POST", "/api/agent/report", bytes.NewBuffer(body))
	req = req.WithContext(contextWithAgentClaims(context.Background(), &AgentClaims{TokenID: 1, ServerID: serverUUID}))
	w := httptest.NewRecorder()
	AgentReportHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}

	flags, err := db.GetSiteWpFlags(staging)
	if err != nil || flags == nil || flags.WPEnvironmentType == nil || *flags.WPEnvironmentType != "production" {
		t.Errorf("stored flags = %+v, %v", flags, err)
	}
	job, err := db.LatestSiteUpdateJob(staging, models.UpdateJobKindWPEnvironment)
	if err != nil || job == nil || !strings.Contains(string(job.Payload), `"staging"`) || job.Priority != models.UpdateJobPriorityLow {
		t.Errorf("staging site job = %+v, %v", job, err)
	}
	if job, err := db.LatestSiteUpdateJob(production, models.UpdateJobKindWPEnvironment); err != nil || job != nil {
		t.Errorf("production site job = %+v, %v", job, err)
	}
}

// Changing a site's environment queues a high-priority job; saving it
// again with the same environment queues nothing more.
func TestSetSiteEnvironment_QueuesWPEnvironment(t *testing.T) {
	setupAgentTest(t)
	siteID := utils.SpinupWPSiteUUID(401)
	if err := db.SaveManagedSite(models.ManagedSite{
		ID: siteID, Provider: "manual", Domain: "env.example.com", Environment: models.SiteEnvironmentProduction,
		IsWordpress: true, CanWPCLI: true, SSHUser: "user", Status: "active",
	}); err != nil {
		t.Fatal(err)
	}
	countJobs := func() int {
		jobs, err := db.ListUpdateJobs(time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, j := range jobs {
			if j.Kind == models.UpdateJobKindWPEnvironment && j.SiteID == siteID {
				n++
			}
		}
		return n
	}

	// The inventory edit with the environment it already has.
	ctx := contextWithClaims(context.Background(), &AuthClaims{Username: "admin", Level: config.LevelEdit})
	req := httptest.NewRequest("PUT", "/api/sites/"+siteID, strings.NewReader(`{"environment":"production"}`)).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w := httptest.NewRecorder()
	UpdateSiteHandler(w, req)
	if w.Code != http.StatusOK || countJobs() != 0 {
		t.Fatalf("unchanged edit: status %d, %d jobs", w.Code, countJobs())
	}

	if w := callSiteHandler(t, SetSiteEnvironmentHandler, "PATCH", siteID, `{"environment":"archived"}`); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	job, err := db.LatestSiteUpdateJob(siteID, models.UpdateJobKindWPEnvironment)
	if err != nil || job == nil || !strings.Contains(string(job.Payload), `"staging"`) || job.Priority != models.UpdateJobPriorityHigh || job.CreatedBy != "admin" {
		t.Fatalf("job = %+v, %v", job, err)
	}

	callSiteHandler(t, SetSiteEnvironmentHandler, "PATCH", siteID, `{"environment":"archived"}`)
	if n := countJobs(); n != 1 {
		t.Errorf("%d jobs after setting the same environment again", n)
	}
}

func TestAgentReportHandler_ProbeSeen(t *testing.T) {
	setupAgentTest(t)
	seedAgentSites(t, agentSite{301, 5, "probed.example.com", "deployed", false})
	siteID := utils.SpinupWPSiteUUID(301)

	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	report := func(at time.Time, seen *string) {
		t.Helper()
		body, err := json.Marshal(models.AgentReport{
			CollectedAt: at.Format(time.RFC3339),
			Sites:       []models.AgentReportSite{{SiteID: siteID, LastProbeSeenAt: seen}},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/api/agent/report", bytes.NewReader(body))
		req = req.WithContext(contextWithAgentClaims(context.Background(), &AgentClaims{TokenID: 1, ServerID: utils.SpinupWPServerUUID(5)}))
		w := httptest.NewRecorder()
		AgentReportHandler(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("report: got %d: %s", w.Code, w.Body.String())
		}
	}
	check := func(step string, wantSeen *time.Time, wantChecked time.Time) {
		t.Helper()
		sites, err := loadAPISites()
		if err != nil {
			t.Fatal(err)
		}
		if len(sites) != 1 || sites[0].ProbeSeen == nil {
			t.Fatalf("%s: no probe_seen in %+v", step, sites)
		}
		got := sites[0].ProbeSeen
		if (got.LastSeenAt == nil) != (wantSeen == nil) || (wantSeen != nil && !got.LastSeenAt.Equal(*wantSeen)) {
			t.Errorf("%s: LastSeenAt = %v, want %v", step, got.LastSeenAt, wantSeen)
		}
		if !got.FirstCheckedAt.Equal(start) || !got.CheckedAt.Equal(wantChecked) {
			t.Errorf("%s: checked %v to %v, want %v to %v", step, got.FirstCheckedAt, got.CheckedAt, start, wantChecked)
		}
	}
	str := func(s string) *string { return &s }

	report(start, nil)
	if all, err := db.GetAllSiteProbeSeen(); err != nil || len(all) != 0 {
		t.Fatalf("a report without the field stored %v (err %v)", all, err)
	}

	report(start, str(""))
	check("never seen", nil, start)

	seen, second := start.Add(8*time.Minute), start.Add(10*time.Minute)
	report(second, str(seen.Format(time.RFC3339)))
	check("seen", &seen, second)

	// An agent that lost its state doesn't erase the time.
	third := start.Add(20 * time.Minute)
	report(third, str(""))
	check("state lost", &seen, third)

	report(start.Add(30*time.Minute), str(time.Now().Add(time.Hour).UTC().Format(time.RFC3339)))
	check("future time", &seen, third)
}
