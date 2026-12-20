// Command edge-manager watches a fleet of IoT agents.
//
// It polls each agent's /-/status and shows them on one page: which agents
// are reachable, which devices are down, which jobs are failing. It can ask
// an agent to reload a tenant.
//
//	edge-manager -agents agents.json -listen 127.0.0.1:8792
//
// agents.json lists the agents and the admin token of each:
//
//	[{"name": "plant-a", "url": "http://10.0.0.5:8790", "token": "..."}]
//
// The file holds admin tokens: keep it private. The manager's own page and
// API need the manager's token (-token or $EDGE_MANAGER_TOKEN; one is
// printed at start if none is set).
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var uiFiles embed.FS

// Agent is one entry of agents.json.
type Agent struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

// AgentState is what the manager knows about one agent.
type AgentState struct {
	Name      string          `json:"name"`
	URL       string          `json:"url"`
	Reachable bool            `json:"reachable"`
	Error     string          `json:"error,omitempty"`
	CheckedAt time.Time       `json:"checkedAt"`
	Status    json.RawMessage `json:"status,omitempty"` // the agent's /-/status, as it is
	Summary   Summary         `json:"summary"`
}

// Summary counts what needs attention on one agent.
type Summary struct {
	Tenants          int `json:"tenants"`
	UnhealthyTenants int `json:"unhealthyTenants"`
	Devices          int `json:"devices"`
	DevicesDown      int `json:"devicesDown"`
	Jobs             int `json:"jobs"`
	JobsFailing      int `json:"jobsFailing"`
	PluginsDown      int `json:"pluginsDown"`
}

type manager struct {
	agents []Agent
	client *http.Client
	token  string

	lock   sync.RWMutex
	states map[string]AgentState
}

func loadAgents(path string) ([]Agent, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var agents []Agent
	if err := json.Unmarshal(content, &agents); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	seen := map[string]bool{}
	for _, agent := range agents {
		parsed, err := url.Parse(agent.URL)
		if agent.Name == "" || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("%s: every agent needs a name and an http(s) url", path)
		}
		if seen[agent.Name] {
			return nil, fmt.Errorf("%s: the name %q is used twice", path, agent.Name)
		}
		seen[agent.Name] = true
	}
	return agents, nil
}

// check asks one agent for its status.
func (m *manager) check(ctx context.Context, agent Agent) AgentState {
	state := AgentState{Name: agent.Name, URL: agent.URL, CheckedAt: time.Now().UTC()}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(agent.URL, "/")+"/-/status", nil)
	if err != nil {
		state.Error = err.Error()
		return state
	}
	request.Header.Set("Authorization", "Bearer "+agent.Token)
	response, err := m.client.Do(request)
	if err != nil {
		state.Error = "not reachable"
		return state
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil || response.StatusCode != http.StatusOK {
		state.Error = fmt.Sprintf("answered %s", response.Status)
		if response.StatusCode == http.StatusUnauthorized {
			state.Error = "the admin token in agents.json was not accepted"
		}
		return state
	}
	var status struct {
		Plugins []struct {
			Running bool `json:"running"`
		} `json:"plugins"`
		Tenants []struct {
			Healthy bool `json:"healthy"`
			Devices []struct {
				State string `json:"state"`
			} `json:"devices"`
			Jobs []struct {
				LastError string `json:"lastError"`
			} `json:"jobs"`
		} `json:"tenants"`
	}
	if err := json.Unmarshal(body, &status); err != nil {
		state.Error = "answered something that is not a status"
		return state
	}
	state.Reachable, state.Status = true, body
	for _, plugin := range status.Plugins {
		if !plugin.Running {
			state.Summary.PluginsDown++
		}
	}
	for _, tenant := range status.Tenants {
		state.Summary.Tenants++
		if !tenant.Healthy {
			state.Summary.UnhealthyTenants++
		}
		for _, device := range tenant.Devices {
			state.Summary.Devices++
			if device.State == "down" {
				state.Summary.DevicesDown++
			}
		}
		for _, job := range tenant.Jobs {
			state.Summary.Jobs++
			if job.LastError != "" {
				state.Summary.JobsFailing++
			}
		}
	}
	return state
}

// refresh checks every agent, all at once.
func (m *manager) refresh(ctx context.Context) {
	var wait sync.WaitGroup
	for _, agent := range m.agents {
		wait.Add(1)
		go func(agent Agent) {
			defer wait.Done()
			state := m.check(ctx, agent)
			m.lock.Lock()
			m.states[agent.Name] = state
			m.lock.Unlock()
		}(agent)
	}
	wait.Wait()
}

func (m *manager) fleet() []AgentState {
	m.lock.RLock()
	defer m.lock.RUnlock()
	states := make([]AgentState, 0, len(m.states))
	for _, state := range m.states {
		states = append(states, state)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Name < states[j].Name })
	return states
}

func (m *manager) authorized(r *http.Request) bool {
	presented := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return presented != "" && subtle.ConstantTimeCompare([]byte(presented), []byte(m.token)) == 1
}

func (m *manager) handler() http.Handler {
	mux := http.NewServeMux()
	assets, _ := fs.Sub(uiFiles, "ui")
	files := http.FileServer(http.FS(assets))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
	answer := func(w http.ResponseWriter, status int, body interface{}) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if !m.authorized(r) {
			answer(w, http.StatusUnauthorized, map[string]string{"message": "the manager's token is required"})
			return
		}
		parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/"), "/"), "/")
		switch {
		case r.Method == http.MethodGet && len(parts) == 1 && parts[0] == "fleet":
			answer(w, http.StatusOK, m.fleet())
		// POST /api/agents/<agent>/tenants/<tenant>/reload
		case r.Method == http.MethodPost && len(parts) == 5 && parts[0] == "agents" && parts[2] == "tenants" && parts[4] == "reload":
			m.reload(w, r, parts[1], parts[3], answer)
		default:
			answer(w, http.StatusNotFound, map[string]string{"message": "no such endpoint"})
		}
	})
	return mux
}

// reload passes a reload request on to the agent, with the agent's token.
func (m *manager) reload(w http.ResponseWriter, r *http.Request, agentName, tenant string, answer func(http.ResponseWriter, int, interface{})) {
	for _, agent := range m.agents {
		if agent.Name != agentName {
			continue
		}
		target := strings.TrimRight(agent.URL, "/") + "/-/tenants/" + url.PathEscape(tenant) + "/reload"
		request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, nil)
		if err != nil {
			answer(w, http.StatusBadGateway, map[string]string{"message": err.Error()})
			return
		}
		request.Header.Set("Authorization", "Bearer "+agent.Token)
		response, err := m.client.Do(request)
		if err != nil {
			answer(w, http.StatusBadGateway, map[string]string{"message": "the agent is not reachable"})
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(response.StatusCode)
		w.Write(body)
		go m.refresh(context.Background())
		return
	}
	answer(w, http.StatusNotFound, map[string]string{"message": "no such agent"})
}

func main() {
	agentsFile := flag.String("agents", "agents.json", "File listing the agents to watch.")
	listen := flag.String("listen", "127.0.0.1:8792", "Address to serve the page on.")
	every := flag.Duration("every", 10*time.Second, "How often to ask the agents for their status.")
	token := flag.String("token", os.Getenv("EDGE_MANAGER_TOKEN"), "Token for this manager's page and API (default: $EDGE_MANAGER_TOKEN, or a new one printed at start).")
	flag.Parse()

	agents, err := loadAgents(*agentsFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if *token == "" {
		raw := make([]byte, 32)
		rand.Read(raw)
		*token = base64.RawURLEncoding.EncodeToString(raw)
		fmt.Fprintf(os.Stderr, "\nToken for this run (set EDGE_MANAGER_TOKEN to choose your own):\n\n    %s\n\n", *token)
	}
	fleet := &manager{agents: agents, token: *token, states: map[string]AgentState{}, client: &http.Client{Timeout: 5 * time.Second}}
	go func() {
		for {
			fleet.refresh(context.Background())
			time.Sleep(*every)
		}
	}()
	fmt.Fprintf(os.Stderr, "Watching %d agent(s) on http://%s\n", len(agents), *listen)
	server := &http.Server{Addr: *listen, Handler: fleet.handler(), ReadHeaderTimeout: 10 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
