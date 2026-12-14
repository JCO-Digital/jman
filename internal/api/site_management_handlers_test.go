package api

import (
	"bytes"
	"context"
	"encoding/json"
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
)

func setupSiteManagementTest(t *testing.T) {
	t.Helper()

	tempDir, err := os.MkdirTemp("", "jman-site-mgmt-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}

	oldDataDir := config.RunData.DataDir
	config.RunData.DataDir = tempDir

	if err := db.InitInventory(); err != nil {
		t.Fatalf("Failed to init inventory DB: %v", err)
	}
	if err := db.InitAPI(); err != nil {
		t.Fatalf("Failed to init API DB: %v", err)
	}

	t.Cleanup(func() {
		db.Close()
		os.RemoveAll(tempDir)
		config.RunData.DataDir = oldDataDir
	})
}

func TestCreateAndGetSiteHandler(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "admin", Level: config.LevelEdit}
	ctx := contextWithClaims(context.Background(), claims)

	// 1. Missing domain should return 400
	badBody := []byte(`{"domain": ""}`)
	req := httptest.NewRequest("POST", "/api/sites", bytes.NewReader(badBody)).WithContext(ctx)
	w := httptest.NewRecorder()
	CreateSiteHandler(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}

	// 2. Successful creation
	createPayload := CreateSiteRequest{
		Domain:         "external.example.com",
		Provider:       "wpengine",
		Environment:    models.SiteEnvironmentProduction,
		SSHHost:        "external.ssh.wpengine.net",
		SSHPort:        2222,
		SSHUser:        "extuser",
		SitePath:       "sites/extuser",
		ConnectionType: "ssh",
	}
	body, _ := json.Marshal(createPayload)
	req = httptest.NewRequest("POST", "/api/sites", bytes.NewReader(body)).WithContext(ctx)
	w = httptest.NewRecorder()
	CreateSiteHandler(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	var created models.ManagedSite
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if created.Domain != "external.example.com" || created.SSHHost != "external.ssh.wpengine.net" || created.SSHPort != 2222 {
		t.Fatalf("unexpected created site: %+v", created)
	}
	if !utils.IsValidUUID(created.ID) {
		t.Fatalf("expected valid UUID, got %s", created.ID)
	}

	// 3. Duplicate domain should return 409 Conflict
	req = httptest.NewRequest("POST", "/api/sites", bytes.NewReader(body)).WithContext(ctx)
	w = httptest.NewRecorder()
	CreateSiteHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", w.Code, w.Body.String())
	}

	// 4. Get by UUID
	req = httptest.NewRequest("GET", "/api/sites/"+created.ID, nil).WithContext(ctx)
	req.SetPathValue("id", created.ID)
	w = httptest.NewRecorder()
	GetSiteHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
	var fetched models.ManagedSite
	if err := json.Unmarshal(w.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("failed to decode get response: %v", err)
	}
	if fetched.ID != created.ID || fetched.Domain != "external.example.com" {
		t.Fatalf("fetched site mismatch: %+v", fetched)
	}
}

func TestUpdateAndDeleteSiteHandler(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "admin", Level: config.LevelEdit}
	ctx := contextWithClaims(context.Background(), claims)

	siteID := utils.NewV7UUID()
	site := models.ManagedSite{
		ID:             siteID,
		Domain:         "update-test.com",
		Provider:       "manual",
		Environment:    models.SiteEnvironmentStaging,
		SSHHost:        "host1.example.com",
		SSHPort:        22,
		SSHUser:        "user1",
		SitePath:       "files",
		ConnectionType: "ssh",
	}
	if err := db.SaveManagedSite(site); err != nil {
		t.Fatalf("failed to seed site: %v", err)
	}

	// Update site
	updatePayload := CreateSiteRequest{
		Environment: models.SiteEnvironmentProduction,
		SSHPort:     2200,
	}
	body, _ := json.Marshal(updatePayload)
	req := httptest.NewRequest("PUT", "/api/sites/"+siteID, bytes.NewReader(body)).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w := httptest.NewRecorder()
	UpdateSiteHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var updated models.ManagedSite
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("failed to decode updated response: %v", err)
	}
	if updated.Environment != models.SiteEnvironmentProduction || updated.SSHPort != 2200 {
		t.Fatalf("unexpected updated fields: %+v", updated)
	}

	// Cached core and an open core exposure, which deleting must clear.
	if err := db.SaveSiteCore(siteID, "6.9.6", "6.9.11", ""); err != nil {
		t.Fatal(err)
	}
	exposure := models.VulnExposure{Kind: models.VulnExposureCore, Slug: models.CoreExposureSlug, SiteID: siteID,
		Version: "6.9.6", FixState: models.VulnFixAvailable, FirstSeenAt: time.Now(), LastSeenAt: time.Now()}
	if err := db.InsertVulnExposure(&exposure); err != nil {
		t.Fatal(err)
	}

	// Delete site
	req = httptest.NewRequest("DELETE", "/api/sites/"+siteID, nil).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w = httptest.NewRecorder()
	DeleteSiteHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
	if cores, err := db.GetAllSiteCore(); err != nil || len(cores) != 0 {
		t.Errorf("site_core after delete = %+v, %v; want empty", cores, err)
	}
	if e, err := db.GetOpenVulnExposure(models.VulnExposureCore, models.CoreExposureSlug, siteID); err != nil || e != nil {
		t.Errorf("open exposure after delete = %+v, %v; want none", e, err)
	}

	// Verify gone
	req = httptest.NewRequest("GET", "/api/sites/"+siteID, nil).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w = httptest.NewRecorder()
	GetSiteHandler(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestCreateAndDeleteServerHandler(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "admin", Level: config.LevelEdit}
	ctx := contextWithClaims(context.Background(), claims)

	// Create server
	createPayload := CreateServerRequest{
		Name:      "WPEngine Cluster",
		Provider:  "wpengine",
		IsLogical: true,
	}
	body, _ := json.Marshal(createPayload)
	req := httptest.NewRequest("POST", "/api/servers", bytes.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	CreateServerHandler(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	var created models.ManagedServer
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if created.Name != "WPEngine Cluster" || !created.IsLogical {
		t.Fatalf("unexpected server: %+v", created)
	}

	// Delete server
	req = httptest.NewRequest("DELETE", "/api/servers/"+created.ID, nil).WithContext(ctx)
	req.SetPathValue("id", created.ID)
	w = httptest.NewRecorder()
	DeleteServerHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSitesHandler_FormatManaged(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "user", Level: config.LevelBasic}
	ctx := contextWithClaims(context.Background(), claims)

	site := models.ManagedSite{
		ID:             utils.NewV7UUID(),
		Domain:         "managed-format-test.com",
		Provider:       "manual",
		Environment:    models.SiteEnvironmentProduction,
		SSHHost:        "host.example.com",
		SSHUser:        "user",
		SitePath:       "files",
		ConnectionType: "ssh",
	}
	if err := db.SaveManagedSite(site); err != nil {
		t.Fatalf("failed to seed site: %v", err)
	}

	// Call GET /api/sites?format=managed
	req := httptest.NewRequest("GET", "/api/sites?format=managed", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	SitesHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var sites []models.ManagedSite
	if err := json.Unmarshal(w.Body.Bytes(), &sites); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(sites) != 1 || sites[0].Domain != "managed-format-test.com" {
		t.Fatalf("unexpected sites list: %+v", sites)
	}
}

func TestServersHandler_FormatManaged(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "user", Level: config.LevelBasic}
	ctx := contextWithClaims(context.Background(), claims)

	// Empty inventory returns an empty array, not null
	req := httptest.NewRequest("GET", "/api/servers?format=managed", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	ServersHandler(w, req)
	if w.Code != http.StatusOK || bytes.TrimSpace(w.Body.Bytes())[0] != '[' {
		t.Fatalf("expected 200 with empty array, got %d: %s", w.Code, w.Body.String())
	}

	server := models.ManagedServer{ID: utils.NewV7UUID(), Name: "Kinsta", Provider: "kinsta", IsLogical: true, SSHPort: 22}
	if err := db.SaveManagedServer(server); err != nil {
		t.Fatalf("failed to seed server: %v", err)
	}

	req = httptest.NewRequest("GET", "/api/servers?format=managed", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	ServersHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var servers []models.ManagedServer
	if err := json.Unmarshal(w.Body.Bytes(), &servers); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(servers) != 1 || servers[0].Name != "Kinsta" || !servers[0].IsLogical {
		t.Fatalf("unexpected servers list: %+v", servers)
	}
}

func TestSpinupWPEntitiesAreReadOnly(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "admin", Level: config.LevelEdit}
	ctx := contextWithClaims(context.Background(), claims)

	serverID := utils.SpinupWPServerUUID(10)
	if err := db.SaveManagedServer(models.ManagedServer{ID: serverID, Name: "spinup1", Provider: "spinupwp", SSHPort: 22}); err != nil {
		t.Fatalf("failed to seed server: %v", err)
	}
	siteID := utils.SpinupWPSiteUUID(20)
	if err := db.SaveManagedSite(models.ManagedSite{
		ID:             siteID,
		ServerID:       &serverID,
		Provider:       "spinupwp",
		Domain:         "spinup-site.com",
		Environment:    models.SiteEnvironmentProduction,
		SSHHost:        "spinup1",
		SSHUser:        "u",
		SitePath:       "files",
		ConnectionType: "agent",
	}); err != nil {
		t.Fatalf("failed to seed site: %v", err)
	}

	body := []byte(`{"ssh_port": 2222}`)
	req := httptest.NewRequest("PUT", "/api/sites/"+siteID, bytes.NewReader(body)).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w := httptest.NewRecorder()
	UpdateSiteHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on update, got %d: %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("DELETE", "/api/sites/"+siteID, nil).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w = httptest.NewRecorder()
	DeleteSiteHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on site delete, got %d: %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("DELETE", "/api/servers/"+serverID, nil).WithContext(ctx)
	req.SetPathValue("id", serverID)
	w = httptest.NewRecorder()
	DeleteServerHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on server delete, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSiteServerAssignment(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "admin", Level: config.LevelEdit}
	ctx := contextWithClaims(context.Background(), claims)

	serverID := utils.NewV7UUID()
	if err := db.SaveManagedServer(models.ManagedServer{ID: serverID, Name: "WPEngine", Provider: "wpengine", IsLogical: true, SSHPort: 22}); err != nil {
		t.Fatalf("failed to seed server: %v", err)
	}

	// Empty server_id on create is treated as unassigned
	body := []byte(`{"domain": "unassigned.com", "server_id": ""}`)
	req := httptest.NewRequest("POST", "/api/sites", bytes.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	CreateSiteHandler(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	body, _ = json.Marshal(CreateSiteRequest{Domain: "assigned.com", ServerID: &serverID})
	req = httptest.NewRequest("POST", "/api/sites", bytes.NewReader(body)).WithContext(ctx)
	w = httptest.NewRecorder()
	CreateSiteHandler(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var created models.ManagedSite
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if created.ServerID == nil || *created.ServerID != serverID {
		t.Fatalf("expected server assignment, got %+v", created.ServerID)
	}

	// Server with assigned sites cannot be deleted
	req = httptest.NewRequest("DELETE", "/api/servers/"+serverID, nil).WithContext(ctx)
	req.SetPathValue("id", serverID)
	w = httptest.NewRecorder()
	DeleteServerHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting server with sites, got %d: %s", w.Code, w.Body.String())
	}

	// Empty server_id on update unassigns the site
	body = []byte(`{"server_id": ""}`)
	req = httptest.NewRequest("PUT", "/api/sites/"+created.ID, bytes.NewReader(body)).WithContext(ctx)
	req.SetPathValue("id", created.ID)
	w = httptest.NewRecorder()
	UpdateSiteHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var updated models.ManagedSite
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if updated.ServerID != nil {
		t.Fatalf("expected server to be unassigned, got %v", *updated.ServerID)
	}

	// Now the server can be deleted
	req = httptest.NewRequest("DELETE", "/api/servers/"+serverID, nil).WithContext(ctx)
	req.SetPathValue("id", serverID)
	w = httptest.NewRecorder()
	DeleteServerHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSitesListHidesRemovedSpinupWPSites(t *testing.T) {
	setupSiteManagementTest(t)

	for _, ms := range []models.ManagedSite{
		{ID: "spin-live", Provider: "spinupwp", Domain: "live.example", Status: "deployed"},
		{ID: "spin-gone", Provider: "spinupwp", Domain: "gone.example", Status: db.SiteStatusRemoved},
		{ID: "bojaco-gone", Provider: models.ProviderBojaco, Domain: "gone-bojaco.example", Status: db.SiteStatusRemoved},
	} {
		if err := db.SaveManagedSite(ms); err != nil {
			t.Fatal(err)
		}
	}

	w := httptest.NewRecorder()
	SitesHandler(w, httptest.NewRequest("GET", "/api/sites", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "live.example") || strings.Contains(w.Body.String(), "gone.example") || strings.Contains(w.Body.String(), "gone-bojaco.example") {
		t.Errorf("site list: %d %s", w.Code, w.Body.String())
	}

	// Site management still lists it, marked removed.
	w = httptest.NewRecorder()
	SitesHandler(w, httptest.NewRequest("GET", "/api/sites?format=managed", nil))
	if !strings.Contains(w.Body.String(), "gone.example") {
		t.Errorf("managed list lacks the removed site: %s", w.Body.String())
	}
}

func TestBatchCreateSitesHandler(t *testing.T) {
	setupSiteManagementTest(t)
	claims := &AuthClaims{Username: "admin", Level: config.LevelEdit}
	ctx := contextWithClaims(context.Background(), claims)

	if err := db.SaveManagedSite(models.ManagedSite{
		ID:       utils.NewV7UUID(),
		Provider: "manual",
		Domain:   "existing.example.com",
		Status:   "active",
	}); err != nil {
		t.Fatalf("seed site: %v", err)
	}

	post := func(body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/sites/batch", bytes.NewReader(body)).WithContext(ctx)
		w := httptest.NewRecorder()
		BatchCreateSitesHandler(w, req)
		return w
	}

	if w := post([]byte(`{"sites": []}`)); w.Code != http.StatusBadRequest {
		t.Fatalf("empty batch: expected 400, got %d", w.Code)
	}

	payload := BatchCreateSitesRequest{Sites: []CreateSiteRequest{
		{Domain: "one.example.com", Provider: "wpengine", SSHHost: "one.ssh.wpengine.net", SSHUser: "one"},
		{Domain: " two.example.com ", SitePath: "/sites/two/files"},
		{Domain: ""},
		{Domain: "EXISTING.example.com"},
		{Domain: "One.example.com"},
	}}
	body, _ := json.Marshal(payload)
	w := post(body)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp BatchCreateSitesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Created) != 2 {
		t.Fatalf("expected 2 created sites, got %d: %+v", len(resp.Created), resp.Created)
	}
	if resp.Created[0].Provider != "wpengine" || resp.Created[0].SSHUser != "one" {
		t.Errorf("first site not saved as sent: %+v", resp.Created[0])
	}
	if resp.Created[1].Domain != "two.example.com" || resp.Created[1].Provider != "manual" || resp.Created[1].SSHPort != 22 {
		t.Errorf("second site defaults not applied: %+v", resp.Created[1])
	}

	wantErrors := map[int]string{2: "required", 3: "already exists", 4: "more than once"}
	if len(resp.Errors) != len(wantErrors) {
		t.Fatalf("expected %d errors, got %+v", len(wantErrors), resp.Errors)
	}
	for _, e := range resp.Errors {
		if want, ok := wantErrors[e.Index]; !ok || !strings.Contains(e.Error, want) {
			t.Errorf("entry %d: unexpected error %q", e.Index, e.Error)
		}
	}

	sites, err := db.ListManagedSites()
	if err != nil {
		t.Fatalf("list sites: %v", err)
	}
	if len(sites) != 3 {
		t.Errorf("expected 3 sites in inventory, got %d", len(sites))
	}
}

// Sites and servers from bojaco-edge's site list are read-only, like SpinupWP's.
func TestBojacoSitesAreReadOnly(t *testing.T) {
	setupSiteManagementTest(t)
	ctx := contextWithClaims(context.Background(), &AuthClaims{Username: "admin", Level: config.LevelEdit})

	serverID := utils.BojacoServerUUID("app-01")
	if err := db.SaveManagedServer(models.ManagedServer{ID: serverID, Name: "edge-app-01", Provider: models.ProviderBojaco, SSHPort: 22}); err != nil {
		t.Fatal(err)
	}
	siteID := utils.BojacoSiteUUID("wppilot")
	if err := db.SaveManagedSite(models.ManagedSite{
		ID: siteID, ServerID: &serverID, Provider: models.ProviderBojaco, Domain: "wp-pilot.example",
		SSHHost: "192.0.2.10", SSHUser: "wppilot", SitePath: "files", ConnectionType: "ssh", Status: "active",
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("PUT", "/api/sites/"+siteID, bytes.NewReader([]byte(`{"ssh_port": 2222}`))).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w := httptest.NewRecorder()
	UpdateSiteHandler(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "bojaco-edge-managed site is read-only") {
		t.Errorf("update: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("DELETE", "/api/sites/"+siteID, nil).WithContext(ctx)
	req.SetPathValue("id", siteID)
	w = httptest.NewRecorder()
	DeleteSiteHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("site delete: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("DELETE", "/api/servers/"+serverID, nil).WithContext(ctx)
	req.SetPathValue("id", serverID)
	w = httptest.NewRecorder()
	DeleteServerHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("server delete: %d %s", w.Code, w.Body.String())
	}
}
