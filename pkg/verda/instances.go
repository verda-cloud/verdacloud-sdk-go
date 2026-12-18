// Copyright 2026 Verda Cloud Oy
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package verda

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type InstanceService struct {
	client *Client
}

// Get returns instances, optionally filtered by status.
//
// Deprecated: Use List.
func (s *InstanceService) Get(ctx context.Context, status string) ([]Instance, error) {
	return s.List(ctx, &ListInstancesOptions{Status: status})
}

// List returns instances matching all of the given filters. A nil opts lists all instances.
func (s *InstanceService) List(ctx context.Context, opts *ListInstancesOptions) ([]Instance, error) {
	path := "/instances"
	if opts != nil {
		if err := opts.Validate(); err != nil {
			return nil, err
		}

		params := url.Values{}
		if opts.Status != "" {
			params.Set("status", opts.Status)
		}
		for _, tag := range opts.Tags {
			params.Add("tag", tag.String())
		}
		if len(params) > 0 {
			path += "?" + params.Encode()
		}
	}

	instances, _, err := getRequest[[]Instance](ctx, s.client, path)
	if err != nil {
		return nil, err
	}

	return instances, nil
}

func (s *InstanceService) GetByID(ctx context.Context, id string) (*Instance, error) {
	path, err := joinPath("/instances", "id", id, "")
	if err != nil {
		return nil, err
	}

	instance, _, err := getRequest[Instance](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return &instance, nil
}

func (s *InstanceService) Create(ctx context.Context, req CreateInstanceRequest) (*Instance, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	if req.LocationCode == "" && req.InstanceGroupID == "" {
		req.LocationCode = LocationFIN03
	}

	if req.SSHKeyIDs == nil && req.InstanceGroupID == "" {
		req.SSHKeyIDs = []string{}
	}

	return s.createWithPlainTextResponse(ctx, req)
}

// createWithPlainTextResponse handles API's inconsistent response format (sometimes JSON, sometimes plain text ID)
func (s *InstanceService) createWithPlainTextResponse(ctx context.Context, req CreateInstanceRequest) (*Instance, error) {
	resp, err := s.client.makeRequest(ctx, http.MethodPost, "/instances", req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, err := readAndCloseResponseBody(resp)
		if err != nil {
			return nil, err
		}
		if req.LaunchSecurity != nil {
			body = req.LaunchSecurity.redactErrorBody(body)
		}
		// makeRequest bypasses the logging middleware, so redact here.
		s.client.Logger.Debug("Instance creation failed with status %d: %s", resp.StatusCode, redactDebugBody(body, "/instances"))

		return nil, parseAPIError(resp.StatusCode, body)
	}

	body, err := readAndCloseResponseBody(resp)
	if err != nil {
		return nil, err
	}

	var instance Instance
	if err := json.Unmarshal(body, &instance); err != nil {
		// Fall back to plain text ID
		instanceID := strings.TrimSpace(string(body))
		return s.GetByID(ctx, instanceID)
	}

	return &instance, nil
}

func (s *LaunchSecurity) redactErrorBody(body []byte) []byte {
	if bytes.ContainsRune(body, '\\') && json.Valid(body) {
		// A validation error can echo base64 with JSON escapes.
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err == nil {
			if normalized, err := json.Marshal(value); err == nil {
				body = normalized
			}
		}
	}
	for _, value := range [][]byte{s.IDAuth, s.IDBlock, s.MRConfigID, s.MROwner, s.MROwnerConfig, s.HostData} {
		if len(value) > 0 {
			body = bytes.ReplaceAll(body, []byte(base64.StdEncoding.EncodeToString(value)), []byte(redacted))
		}
	}
	return body
}

// Action performs an action on one or more instances.
func (s *InstanceService) Action(ctx context.Context, req InstanceActionRequest) ([]InstanceActionResult, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	resp, err := s.client.makeRequest(ctx, http.MethodPut, "/instances", req)
	if err != nil {
		return nil, err
	}

	body, err := readAndCloseResponseBody(resp)
	if err != nil {
		return nil, err
	}

	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil, nil

	case http.StatusAccepted, http.StatusMultiStatus:
		var results []InstanceActionResult
		if err := json.Unmarshal(body, &results); err != nil {
			return nil, fmt.Errorf("failed to parse action results: %w", err)
		}
		return results, nil

	default:
		return nil, parseAPIError(resp.StatusCode, body)
	}
}

func (s *InstanceService) GetLocationAvailabilities(ctx context.Context) ([]LocationAvailability, error) {
	availabilities, _, err := getRequest[[]LocationAvailability](ctx, s.client, "/instance-availability")
	if err != nil {
		return nil, err
	}

	return availabilities, nil
}

func (s *InstanceService) CheckInstanceTypeAvailability(ctx context.Context, instanceType string) (bool, error) {
	path, err := instanceAvailabilityPath(instanceType)
	if err != nil {
		return false, err
	}

	// API returns "true"/"false" as JSON string, not boolean
	resp, err := s.client.makeRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return false, err
	}

	body, err := readAndCloseResponseBody(resp)
	if err != nil {
		return false, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, parseAPIError(resp.StatusCode, body)
	}

	var boolResult bool
	if err := json.Unmarshal(body, &boolResult); err == nil {
		return boolResult, nil
	}

	var stringResult string
	if err := json.Unmarshal(body, &stringResult); err == nil {
		return stringResult == trueString, nil
	}

	return false, fmt.Errorf("unexpected response format: %s", string(body))
}

func (s *InstanceService) Boot(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionBoot, ID: ids})
	return err
}

func (s *InstanceService) Start(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionStart, ID: ids})
	return err
}

func (s *InstanceService) Shutdown(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionShutdown, ID: ids})
	return err
}

func (s *InstanceService) Delete(ctx context.Context, ids []string, volumeIDs []string, deletePermanently bool) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionDelete, ID: ids, VolumeIDs: volumeIDs, DeletePermanently: deletePermanently})
	return err
}

func (s *InstanceService) Discontinue(ctx context.Context, ids []string, volumeIDs []string, deletePermanently bool) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionDiscontinue, ID: ids, VolumeIDs: volumeIDs, DeletePermanently: deletePermanently})
	return err
}

// Hibernate discontinues an instance and retains its volumes. Storage charges continue.
//
// Deprecated: Hibernate will be removed in a future version. Retained for compatibility.
func (s *InstanceService) Hibernate(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionHibernate, ID: ids})
	return err
}

func (s *InstanceService) ConfigureSpot(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionConfigureSpot, ID: ids})
	return err
}

func (s *InstanceService) ForceShutdown(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionForceShutdown, ID: ids})
	return err
}

func (s *InstanceService) DeleteStuck(ctx context.Context, volumeIDs []string, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionDeleteStuck, ID: ids, VolumeIDs: volumeIDs})
	return err
}

func (s *InstanceService) Deploy(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionDeploy, ID: ids})
	return err
}

func (s *InstanceService) Transfer(ctx context.Context, ids ...string) error {
	_, err := s.Action(ctx, InstanceActionRequest{Action: ActionTransfer, ID: ids})
	return err
}

// AddTag adds a single key-value tag to an instance. Maximum 10 tags per instance.
// Leave req.Value empty for a freeform tag.
//
// Keys are lowercased by the API. Adding a key that already exists returns an
// *APIError with StatusCode 409 — delete the tag first to change its value.
func (s *InstanceService) AddTag(ctx context.Context, instanceID string, req TagRequest) (*Tag, error) {
	return addResourceTag(ctx, s.client, "/instances", instanceID, req)
}

// DeleteTag removes the tag with the given key from an instance.
func (s *InstanceService) DeleteTag(ctx context.Context, instanceID, key string) error {
	return deleteResourceTag(ctx, s.client, "/instances", instanceID, key)
}
