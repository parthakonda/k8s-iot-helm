// Package controllers turns HTTP requests into engine requests and engine
// results into HTTP responses. The protocol work itself lives in the engine
// and its drivers.
package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"iot_engine/api/middlewares"
	"iot_engine/configs"
	"iot_engine/engine"
	"iot_engine/helpers"
	"iot_engine/pistons"
	"iot_engine/resolvers"
)

var log = helpers.Logger("API")

// ErrorBody is the JSON shape of every error response.
type ErrorBody struct {
	Message string   `json:"message"`
	Details []string `json:"details,omitempty"`
}

// DynamicController serves one service: it collects the request's inputs,
// runs the service's workload and writes the result.
func DynamicController(agent *engine.Engine, service *resolvers.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		request := engine.Request{Method: c.Request.Method, Params: map[string]interface{}{}}
		for key, values := range c.Request.URL.Query() {
			if len(values) > 0 {
				request.Params[key] = values[0]
			}
		}
		// Path parameters win over query parameters of the same name.
		for _, parameter := range c.Params {
			request.Params[parameter.Key] = parameter.Value
		}
		if device, named := request.Params[configs.DeviceParam].(string); named {
			request.Device = device
			delete(request.Params, configs.DeviceParam)
		}

		data, err := readBody(c)
		if err != nil {
			fail(c, service, err)
			return
		}
		request.Data = data
		if service.BodySchema != nil {
			document := map[string]interface{}{}
			if data != nil {
				document = data
			}
			if problems := helpers.Validate(service.BodySchema, document); len(problems) > 0 {
				fail(c, service, &engine.InputError{Message: "the request body does not match the service's schema", Details: problems})
				return
			}
		}

		result, err := agent.Execute(c.Request.Context(), service.Workload, request)
		if err != nil {
			fail(c, service, err)
			return
		}
		c.JSON(http.StatusOK, result)
	}
}

// readBody decodes an optional JSON object body.
func readBody(c *gin.Context) (map[string]interface{}, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, configs.MaxBodyBytes))
	if err != nil {
		return nil, &engine.InputError{Message: "the request body could not be read (it may be too large)"}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var data map[string]interface{}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, &engine.InputError{Message: "the request body must be a JSON object", Details: []string{err.Error()}}
	}
	return data, nil
}

// fail maps an error onto a status code and writes it.
func fail(c *gin.Context, service *resolvers.Service, err error) {
	status, body := describe(err)
	fields := []interface{}{
		"requestId", c.GetString(middlewares.RequestIDHeader),
		"route", service.Method + " " + service.Path,
		"workload", service.Workload.Metadata.Name,
		"status", status, "error", err.Error(), "details", body.Details,
	}
	switch {
	case status == http.StatusInternalServerError:
		// A manifest or the agent itself is at fault.
		log.Errorw("request failed", fields...)
	case status > http.StatusInternalServerError:
		// The device is unreachable or slow.
		log.Warnw("device unavailable", fields...)
	}
	c.JSON(status, gin.H{"error": body})
}

func describe(err error) (int, ErrorBody) {
	var (
		inputErr    *engine.InputError
		notFoundErr *engine.NotFoundError
		manifestErr *engine.ManifestError
		callErr     *pistons.CallError
		missingErr  *pistons.NotFoundError
		deviceErr   *pistons.DeviceError
	)
	body := ErrorBody{Message: err.Error()}
	switch {
	case errors.As(err, &inputErr):
		body.Details = inputErr.Details
		return http.StatusBadRequest, body
	case errors.As(err, &notFoundErr), errors.As(err, &missingErr):
		return http.StatusNotFound, body
	case errors.As(err, &callErr):
		return http.StatusUnprocessableEntity, body
	case errors.As(err, &deviceErr):
		if deviceErr.Timeout {
			return http.StatusGatewayTimeout, body
		}
		return http.StatusBadGateway, body
	case errors.As(err, &manifestErr):
		body.Details = manifestErr.Details
		return http.StatusInternalServerError, body
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		body.Message = "the request was cancelled before the device was free"
		return http.StatusServiceUnavailable, body
	}
	return http.StatusInternalServerError, body
}
