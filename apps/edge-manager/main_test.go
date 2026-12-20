package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAgent answers like an agent's /-/status and reload endpoint.
func fakeAgent(t *testing.T, token, status string, reloaded *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/-/status":
			w.Write([]byte(status))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/reload"):
			*reloaded = append(*reloaded, r.URL.Path)
			w.Write([]byte(`{"name": "acme", "healthy": true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

const healthy = `{"plugins": [{"running": true}], "tenants": [{"name": "acme", "healthy": true,
  "devices": [{"name": "a", "state": "up"}, {"name": "b", "state": "unknown"}], "jobs": [{"name": "poll", "lastError": ""}]}]}`
const troubled = `{"plugins": [{"running": false}], "tenants": [{"name": "acme", "healthy": true,
  "devices": [{"name": "a", "state": "down"}, {"name": "b", "state": "up"}], "jobs": [{"name": "poll", "lastError": "step 1: no answer"}]},
  {"name": "broken", "healthy": false, "devices": [], "jobs": []}]}`

func TestFleet(t *testing.T) {
	var reloaded []string
	good := fakeAgent(t, "token-a", healthy, &reloaded)
	bad := fakeAgent(t, "token-b", troubled, &reloaded)
	locked := fakeAgent(t, "another-token", healthy, &reloaded)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	file := filepath.Join(t.TempDir(), "agents.json")
	agents, _ := json.Marshal([]Agent{
		{Name: "plant-a", URL: good.URL, Token: "token-a"}, {Name: "plant-b", URL: bad.URL, Token: "token-b"},
		{Name: "plant-c", URL: locked.URL, Token: "wrong"}, {Name: "plant-d", URL: gone.URL, Token: "x"},
	})
	os.WriteFile(file, agents, 0o600)
	loaded, err := loadAgents(file)
	if err != nil {
		t.Fatal(err)
	}
	fleet := &manager{agents: loaded, token: "manager-token", states: map[string]AgentState{}, client: http.DefaultClient}
	fleet.refresh(context.Background())
	server := httptest.NewServer(fleet.handler())
	defer server.Close()

	do := func(method, path, token string) (int, string) {
		request, _ := http.NewRequest(method, server.URL+path, nil)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw := new(strings.Builder)
		buffer := make([]byte, 1<<16)
		for {
			n, err := response.Body.Read(buffer)
			raw.Write(buffer[:n])
			if err != nil {
				break
			}
		}
		return response.StatusCode, raw.String()
	}

	if code, _ := do("GET", "/api/fleet", ""); code != http.StatusUnauthorized {
		t.Errorf("fleet without the token: %d", code)
	}
	code, raw := do("GET", "/api/fleet", "manager-token")
	if code != 200 {
		t.Fatalf("fleet: %d %s", code, raw)
	}
	var states []AgentState
	json.Unmarshal([]byte(raw), &states)
	byName := map[string]AgentState{}
	for _, state := range states {
		byName[state.Name] = state
	}
	if a := byName["plant-a"]; !a.Reachable || a.Summary != (Summary{Tenants: 1, Devices: 2, Jobs: 1}) {
		t.Errorf("plant-a: %+v", a)
	}
	if b := byName["plant-b"]; !b.Reachable || b.Summary != (Summary{Tenants: 2, UnhealthyTenants: 1, Devices: 2, DevicesDown: 1, Jobs: 1, JobsFailing: 1, PluginsDown: 1}) {
		t.Errorf("plant-b: %+v", b.Summary)
	}
	if c := byName["plant-c"]; c.Reachable || !strings.Contains(c.Error, "token") {
		t.Errorf("plant-c: %+v", c)
	}
	if d := byName["plant-d"]; d.Reachable || d.Error != "not reachable" {
		t.Errorf("plant-d: %+v", d)
	}
	// The agents' tokens never leave the manager.
	if strings.Contains(raw, "token-a") || strings.Contains(raw, "token-b") {
		t.Error("the fleet answer contains an agent's admin token")
	}

	// Reload goes to the right agent, with that agent's token.
	if code, _ := do("POST", "/api/agents/plant-b/tenants/acme/reload", ""); code != http.StatusUnauthorized {
		t.Errorf("reload without the token: %d", code)
	}
	if code, body := do("POST", "/api/agents/plant-b/tenants/acme/reload", "manager-token"); code != 200 || !strings.Contains(body, "healthy") {
		t.Errorf("reload: %d %s", code, body)
	}
	if len(reloaded) != 1 || reloaded[0] != "/-/tenants/acme/reload" {
		t.Errorf("reload requests seen by the agents: %v", reloaded)
	}
	if code, _ := do("POST", "/api/agents/nowhere/tenants/acme/reload", "manager-token"); code != http.StatusNotFound {
		t.Errorf("reload on an unknown agent: %d", code)
	}

	// The page is served with a policy that lets it load only itself.
	response, _ := http.Get(server.URL + "/")
	if response.StatusCode != 200 || !strings.Contains(response.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("page: %d", response.StatusCode)
	}
}

func TestAgentsFileIsChecked(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":        "agents:",
		"no name":         `[{"url": "http://x:1"}]`,
		"not a URL":       `[{"name": "a", "url": "x:1"}]`,
		"file scheme":     `[{"name": "a", "url": "file:///etc/passwd"}]`,
		"duplicate names": `[{"name": "a", "url": "http://x:1"}, {"name": "a", "url": "http://y:1"}]`,
	} {
		file := filepath.Join(t.TempDir(), "agents.json")
		os.WriteFile(file, []byte(content), 0o600)
		if _, err := loadAgents(file); err == nil {
			t.Errorf("%s: should be rejected", name)
		}
	}
}
