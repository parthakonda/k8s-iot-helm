package pistons

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func init() { Register(httpDriver{}) }

// httpDriver calls an HTTP API: a modern device, a gateway or another
// system. It is also the simplest sink for a Job (a webhook).
//
// Device address: host:port. Options:
//
//	scheme    http (default) or https
//	basePath  prefix for every path, e.g. /api/v2
//	headers   headers sent with every request
//	token     sent as "Authorization: Bearer <token>"; take it from a Secret
//	username, password
//	          HTTP basic authentication
//	timeout   for the whole request (default 10s)
//
// Workload spec:
//
//	path     path below basePath, starting with "/" (required)
//	query    query string parameters
//	headers  extra headers for this request
//	body     request body; maps and lists are sent as JSON, text as it is
type httpDriver struct{}

func (httpDriver) Protocol() string { return "http" }

func (httpDriver) Kinds() []string { return []string{"Get", "Post", "Put", "Patch", "Delete"} }

func (httpDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, "scheme", "basePath", "headers", "token", "username", "password", "timeout"); err != nil {
		return nil, err
	}
	if err := checkHostPort(device); err != nil {
		return nil, err
	}
	conn := &httpConn{device: device, headers: map[string]string{}}
	var err error
	if conn.scheme, err = optString(device.Options, "scheme", "http"); err != nil {
		return nil, err
	}
	if conn.scheme != "http" && conn.scheme != "https" {
		return nil, fmt.Errorf("option \"scheme\" must be http or https, got %q", conn.scheme)
	}
	if conn.basePath, err = optString(device.Options, "basePath", ""); err != nil {
		return nil, err
	}
	conn.basePath = strings.TrimRight(conn.basePath, "/")
	if conn.token, err = optString(device.Options, "token", ""); err != nil {
		return nil, err
	}
	if conn.username, err = optString(device.Options, "username", ""); err != nil {
		return nil, err
	}
	if conn.password, err = optString(device.Options, "password", ""); err != nil {
		return nil, err
	}
	if conn.headers, err = stringMap(device.Options["headers"], "option \"headers\""); err != nil {
		return nil, err
	}
	timeout, err := optDuration(device.Options, "timeout", 10*time.Second)
	if err != nil {
		return nil, err
	}
	conn.client = &http.Client{
		Timeout: timeout,
		// A redirect could lead away from the declared device.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return conn, nil
}

type httpConn struct {
	device   Device
	scheme   string
	basePath string
	headers  map[string]string
	token    string
	username string
	password string
	client   *http.Client
}

func (c *httpConn) Close() error {
	c.client.CloseIdleConnections()
	return nil
}

const maxHTTPReply = 4 << 20

func (c *httpConn) Execute(ctx context.Context, call Call) (interface{}, error) {
	method := strings.ToUpper(call.Kind)
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, callErrorf("http does not support kind %q", call.Kind)
	}
	path, err := specString(call.Spec, "path", "")
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(path, "/") {
		return nil, callErrorf("spec.path must start with \"/\", got %q", path)
	}
	query, err := stringMap(call.Spec["query"], "spec.query")
	if err != nil {
		return nil, &CallError{Message: err.Error()}
	}
	headers, err := stringMap(call.Spec["headers"], "spec.headers")
	if err != nil {
		return nil, &CallError{Message: err.Error()}
	}

	// The host always comes from the Device, never from the request.
	target := url.URL{Scheme: c.scheme, Host: c.device.Address, Path: c.basePath + path}
	values := url.Values{}
	for key, value := range query {
		values.Set(key, value)
	}
	target.RawQuery = values.Encode()

	var body io.Reader
	contentType := ""
	switch typed := call.Spec["body"].(type) {
	case nil:
	case string:
		body, contentType = strings.NewReader(typed), "text/plain; charset=utf-8"
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil, callErrorf("spec.body cannot be sent as JSON: %v", err)
		}
		body, contentType = bytes.NewReader(encoded), "application/json"
	}

	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, callErrorf("the request could not be built: %v", err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("Accept", "application/json, */*;q=0.5")
	for key, value := range c.headers {
		request.Header.Set(key, value)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.username != "" {
		request.SetBasicAuth(c.username, c.password)
	}

	response, err := c.client.Do(request)
	if err != nil {
		return nil, deviceError(c.device, err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxHTTPReply))
	if err != nil {
		return nil, deviceError(c.device, err)
	}
	if response.StatusCode == http.StatusNotFound {
		return nil, &NotFoundError{Message: fmt.Sprintf("device %q: %s %s answered 404", c.device.Name, method, target.Path)}
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, deviceError(c.device, fmt.Errorf("%s %s answered %s: %s", method, target.Path, response.Status, snippet(raw)))
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if strings.Contains(response.Header.Get("Content-Type"), "json") {
		var decoded interface{}
		if err := json.Unmarshal(trimmed, &decoded); err != nil {
			return nil, deviceError(c.device, fmt.Errorf("%s %s answered invalid JSON: %v", method, target.Path, err))
		}
		return decoded, nil
	}
	return string(raw), nil
}

func snippet(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	return text
}

// stringMap reads a map of text values, turning plain numbers and booleans
// into text.
func stringMap(value interface{}, where string) (map[string]string, error) {
	result := map[string]string{}
	if value == nil {
		return result, nil
	}
	entries, isMap := value.(map[string]interface{})
	if !isMap {
		return nil, fmt.Errorf("%s must be a map of names to values", where)
	}
	for key, entry := range entries {
		switch typed := entry.(type) {
		case string:
			result[key] = typed
		case float64, bool, int64:
			result[key] = fmt.Sprintf("%v", typed)
		default:
			return nil, fmt.Errorf("%s.%s must be text, a number or true/false", where, key)
		}
	}
	return result, nil
}
