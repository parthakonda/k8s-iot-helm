package simulators

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
)

// HTTP is a small HTTP device: fixed answers for fixed routes.
type HTTP struct {
	listener net.Listener
	server   *http.Server

	mu       sync.Mutex
	requests []HTTPRequest
}

// HTTPRequest is one request the simulator received.
type HTTPRequest struct {
	Method string
	Path   string
	Body   string
}

type httpRoute struct {
	method  string
	path    string
	status  int
	body    []byte
	headers map[string]string
}

// An HTTP simulator from a manifest:
//
//	routes:
//	  - {method: GET, path: /status, json: {state: idle}}
//	  - {method: POST, path: /readings, status: 201}
//	  - {path: /version, text: "1.4.2"}
func httpFromConfig(listen string, config map[string]interface{}) (Instance, error) {
	if err := knownKeys(config, "routes"); err != nil {
		return nil, err
	}
	entries, err := entryList(config, "routes")
	if err != nil {
		return nil, err
	}
	var routes []httpRoute
	for index, entry := range entries {
		if err := knownKeys(entry, "method", "path", "status", "json", "text", "headers"); err != nil {
			return nil, fmt.Errorf("routes[%d]: %v", index, err)
		}
		route := httpRoute{method: "GET", status: http.StatusOK, headers: map[string]string{}}
		if method, given := entry["method"].(string); given {
			route.method = strings.ToUpper(method)
		}
		route.path, _ = entry["path"].(string)
		if !strings.HasPrefix(route.path, "/") {
			return nil, fmt.Errorf("routes[%d].path must start with \"/\"", index)
		}
		if status, given := entry["status"].(float64); given {
			route.status = int(status)
		}
		if text, given := entry["text"].(string); given {
			route.body = []byte(text)
			route.headers["Content-Type"] = "text/plain; charset=utf-8"
		}
		if document, given := entry["json"]; given {
			if route.body, err = json.Marshal(document); err != nil {
				return nil, fmt.Errorf("routes[%d].json: %v", index, err)
			}
			route.headers["Content-Type"] = "application/json"
		}
		if headers, given := entry["headers"].(map[string]interface{}); given {
			for name, value := range headers {
				route.headers[name] = fmt.Sprintf("%v", value)
			}
		}
		routes = append(routes, route)
	}

	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	simulator := &HTTP{listener: listener}
	simulator.server = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		simulator.mu.Lock()
		simulator.requests = append(simulator.requests, HTTPRequest{Method: r.Method, Path: r.URL.Path, Body: string(body)})
		simulator.mu.Unlock()
		for _, route := range routes {
			if route.method == r.Method && route.path == r.URL.Path {
				for name, value := range route.headers {
					w.Header().Set(name, value)
				}
				w.WriteHeader(route.status)
				w.Write(route.body)
				return
			}
		}
		http.NotFound(w, r)
	})}
	go simulator.server.Serve(listener)
	return simulator, nil
}

// Addr is the address the simulator listens on.
func (h *HTTP) Addr() string { return h.listener.Addr().String() }

// Close stops the simulator.
func (h *HTTP) Close() { h.server.Close() }

// Requests lists every request received so far.
func (h *HTTP) Requests() []HTTPRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]HTTPRequest(nil), h.requests...)
}
