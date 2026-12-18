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
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/verda-cloud/verdacloud-sdk-go/pkg/verda/testutil"
)

func TestInstanceService_Get(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("get all instances", func(t *testing.T) {
		ctx := context.Background()
		instances, err := client.Instances.Get(ctx, "")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if len(instances) != 1 {
			t.Errorf("expected 1 instance, got %d", len(instances))
		}

		instance := instances[0]
		if instance.ID != "inst_123" {
			t.Errorf("expected instance ID 'inst_123', got '%s'", instance.ID)
		}

		if instance.InstanceType != "1V100.6V" {
			t.Errorf("expected instance type '1V100.6V', got '%s'", instance.InstanceType)
		}

		if instance.Status != StatusRunning {
			t.Errorf("expected status '%s', got '%s'", StatusRunning, instance.Status)
		}
	})

	t.Run("get instances with status filter", func(t *testing.T) {
		ctx := context.Background()
		instances, err := client.Instances.Get(ctx, StatusRunning)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if len(instances) != 1 {
			t.Errorf("expected 1 instance, got %d", len(instances))
		}
	})
}

func TestInstanceService_List(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("sends status and repeated tag filters", func(t *testing.T) {
		mockServer.SetHandler(http.MethodGet, "/instances", func(w http.ResponseWriter, r *http.Request) {
			query := r.URL.Query()
			if got := query.Get("status"); got != StatusRunning {
				t.Errorf("expected status %q, got %q", StatusRunning, got)
			}
			tags := query["tag"]
			if len(tags) != 2 || tags[0] != "environment=production" || tags[1] != "benchmark" {
				t.Errorf("expected tags [environment=production benchmark], got %v", tags)
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode([]Instance{{ID: "inst_123"}}); err != nil {
				t.Errorf("mock JSON operation failed: %v", err)
				return
			}
		})

		instances, err := client.Instances.List(context.Background(), &ListInstancesOptions{
			Status: StatusRunning,
			Tags: []TagFilter{
				{Key: "environment", Value: "production"},
				{Key: "benchmark"},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(instances) != 1 || instances[0].ID != "inst_123" {
			t.Errorf("unexpected instances: %+v", instances)
		}
	})

	t.Run("sends no query without filters", func(t *testing.T) {
		mockServer.SetHandler(http.MethodGet, "/instances", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery != "" {
				t.Errorf("expected empty query, got %q", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode([]Instance{}); err != nil {
				t.Errorf("mock JSON operation failed: %v", err)
				return
			}
		})

		if _, err := client.Instances.List(context.Background(), nil); err != nil {
			t.Fatalf("unexpected error with nil options: %v", err)
		}
		if _, err := client.Instances.List(context.Background(), &ListInstancesOptions{}); err != nil {
			t.Fatalf("unexpected error with empty options: %v", err)
		}
	})

	t.Run("rejects invalid tag filter before request", func(t *testing.T) {
		mockServer.SetHandler(http.MethodGet, "/instances", func(w http.ResponseWriter, r *http.Request) {
			t.Error("request should not be sent for invalid filter")
		})

		_, err := client.Instances.List(context.Background(), &ListInstancesOptions{
			Tags: []TagFilter{{Key: "a=b"}},
		})
		if err == nil {
			t.Fatal("expected validation error, got nil")
		}
	})
}

func TestInstanceService_GetByID(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("get instance by ID", func(t *testing.T) {
		ctx := context.Background()
		instanceID := "test_instance_123"
		instance, err := client.Instances.GetByID(ctx, instanceID)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if instance == nil {
			t.Fatal("expected instance, got nil")
		}

		if instance.ID != instanceID {
			t.Errorf("expected instance ID '%s', got '%s'", instanceID, instance.ID)
		}

		if instance.InstanceType != "1V100.6V" {
			t.Errorf("expected instance type '1V100.6V', got '%s'", instance.InstanceType)
		}
	})
}

func TestInstanceService_Create(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("create instance with minimal config", func(t *testing.T) {
		req := CreateInstanceRequest{
			InstanceType: "1V100.6V",
			Image:        "ubuntu-24.04-cuda-12.8-open-docker",
			Hostname:     "test-instance",
			Description:  "Test instance",
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if instance == nil {
			t.Fatal("expected instance, got nil")
		}

		if instance.ID != "inst_new_123" {
			t.Errorf("expected instance ID 'inst_new_123', got '%s'", instance.ID)
		}

		if instance.InstanceType != req.InstanceType {
			t.Errorf("expected instance type '%s', got '%s'", req.InstanceType, instance.InstanceType)
		}

		if instance.Hostname != req.Hostname {
			t.Errorf("expected hostname '%s', got '%s'", req.Hostname, instance.Hostname)
		}

		// Should set default location
		if instance.Location != LocationFIN03 {
			t.Errorf("expected location '%s', got '%s'", LocationFIN03, instance.Location)
		}
	})

	t.Run("create instance with full config", func(t *testing.T) {
		req := CreateInstanceRequest{
			InstanceType:    "8V100.48V",
			Image:           "custom-image",
			Hostname:        "ml-server",
			Description:     "ML training server",
			SSHKeyIDs:       []string{"key_123", "key_456"},
			LocationCode:    "US-01",
			Contract:        "PAY_AS_YOU_GO",
			Pricing:         "FIXED_PRICE",
			StartupScriptID: new("script_123"),
			Volumes: []VolumeCreateRequest{
				{Size: 500, Type: VolumeTypeNVMe, Name: "data"},
			},
			ExistingVolumes: []string{"vol_123"},
			OSVolume:        &OSVolumeCreateRequest{Size: 100, Name: "os-vol"},
			IsSpot:          true,
			Coupon:          new("DISCOUNT20"),
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if instance == nil {
			t.Fatal("expected instance, got nil")
		}

		if instance.Location != "US-01" {
			t.Errorf("expected location 'US-01', got '%s'", instance.Location)
		}

		if len(instance.SSHKeyIDs) != 2 {
			t.Errorf("expected 2 SSH keys, got %d", len(instance.SSHKeyIDs))
		}
	})

	t.Run("create instance on private network", func(t *testing.T) {
		privateIP := IPAllocAuto
		publicIP := IPAllocAuto
		req := CreateInstanceRequest{
			InstanceType: "CPU.4V.16G",
			Image:        "ubuntu-24.04",
			Hostname:     "vpc-instance",
			Description:  "instance on a private network",
			Network:      "pn_123",
			Subnet:       "sn_123",
			PrivateIP:    &privateIP,
			PublicIP:     &publicIP,
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if instance == nil {
			t.Fatal("expected instance, got nil")
		}

		if instance.PrivateIP == nil || *instance.PrivateIP != "10.0.0.5" {
			t.Errorf("expected assigned private IP 10.0.0.5, got %v", instance.PrivateIP)
		}

		if instance.PrivateNetworkID == nil || *instance.PrivateNetworkID != "pn_123" {
			t.Errorf("expected private network pn_123, got %v", instance.PrivateNetworkID)
		}

		if instance.SubnetID == nil || *instance.SubnetID != "sn_123" {
			t.Errorf("expected subnet sn_123, got %v", instance.SubnetID)
		}
	})

	t.Run("create instance with literal IPs", func(t *testing.T) {
		privateIP, err := IPAllocIPv4("10.0.0.7")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		publicIP, err := IPAllocIPv4("203.0.113.10")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		req := CreateInstanceRequest{
			InstanceType: "CPU.4V.16G",
			Image:        "ubuntu-24.04",
			Hostname:     "vpc-static",
			Description:  "instance with literal IPs",
			PrivateIP:    &privateIP,
			PublicIP:     &publicIP,
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if instance.PrivateIP == nil || *instance.PrivateIP != "10.0.0.7" {
			t.Errorf("expected private IP 10.0.0.7, got %v", instance.PrivateIP)
		}
	})

	t.Run("create instance without public IP", func(t *testing.T) {
		privateIP := IPAllocAuto
		publicIP := IPAllocNone
		req := CreateInstanceRequest{
			InstanceType: "CPU.4V.16G",
			Image:        "ubuntu-24.04",
			Hostname:     "vpc-private-only",
			Description:  "instance without a public address",
			PrivateIP:    &privateIP,
			PublicIP:     &publicIP,
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if instance.IP != nil {
			t.Errorf("expected no public IP, got %v", *instance.IP)
		}

		if instance.PrivateIP == nil {
			t.Error("expected assigned private IP")
		}
	})

	t.Run("network field validation", func(t *testing.T) {
		auto, none := IPAllocAuto, IPAllocNone
		privLiteral := IPAllocation("10.0.0.5")
		pubLiteral := IPAllocation("1.2.3.4")
		bogus := IPAllocation("bogus")

		cases := []struct {
			name           string
			private, pub   *IPAllocation
			network        string
			subnet         string
			wantErr        bool
			wantErrMention string
		}{
			{name: "both omitted", wantErr: false},
			{name: "both omitted with network", network: "pn_123", wantErr: true, wantErrMention: "network and subnet"},
			{name: "both omitted with subnet", subnet: "sn_123", wantErr: true, wantErrMention: "network and subnet"},
			{name: "auto/auto", private: &auto, pub: &auto, wantErr: false},
			{name: "auto/none on subnet", private: &auto, pub: &none, subnet: "sn_123", wantErr: false},
			{name: "literal private/auto on subnet", private: &privLiteral, pub: &auto, subnet: "sn_123", wantErr: false},
			{name: "auto/literal public", private: &auto, pub: &pubLiteral, wantErr: false},
			{name: "none/auto", private: &none, pub: &auto, wantErr: false},
			{name: "none/auto with network", private: &none, pub: &auto, network: "pn_123", wantErr: true, wantErrMention: "network and subnet"},
			{name: "none/auto with subnet", private: &none, pub: &auto, subnet: "sn_123", wantErr: true, wantErrMention: "network and subnet"},
			{name: "none/none", private: &none, pub: &none, wantErr: true, wantErrMention: "cannot both be"},
			{name: "none/literal public", private: &none, pub: &pubLiteral, wantErr: true, wantErrMention: "public_ip must be"},
			{name: "only private", private: &auto, wantErr: true, wantErrMention: "both be set"},
			{name: "only public", pub: &auto, wantErr: true, wantErrMention: "both be set"},
			{name: "malformed private", private: &bogus, pub: &auto, wantErr: true},
		}

		// Rejected requests go through Instances.Create to prove that the SDK
		// sends no HTTP request for them.
		srv := testutil.NewMockServer()
		defer srv.Close()
		srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, _ *http.Request) {
			t.Errorf("an invalid request reached the server")
			w.WriteHeader(http.StatusBadRequest)
		})
		c := NewTestClient(t, srv)

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := CreateInstanceRequest{
					InstanceType: "CPU.4V.16G",
					Image:        "ubuntu-24.04",
					Hostname:     "vpc-validation",
					PrivateIP:    tc.private,
					PublicIP:     tc.pub,
					Network:      tc.network,
					Subnet:       tc.subnet,
				}
				var err error
				if tc.wantErr {
					_, err = c.Instances.Create(context.Background(), req)
				} else {
					err = req.Validate()
				}
				if tc.wantErr != (err != nil) {
					t.Fatalf("wantErr=%v, got %v", tc.wantErr, err)
				}
				if err == nil {
					return
				}
				if tc.wantErrMention != "" && !strings.Contains(err.Error(), tc.wantErrMention) {
					t.Errorf("expected error to mention %q, got %q", tc.wantErrMention, err)
				}
				if strings.Contains(err.Error(), "or an IPv4 address") {
					t.Errorf("error suggests a combination the API rejects: %q", err)
				}
			})
		}
	})

	t.Run("description on the wire", func(t *testing.T) {
		cases := []struct {
			name        string
			description string
			want        any // nil means the key must be absent
		}{
			{"omitted when empty", "", nil},
			{"sent unchanged", "GPU worker", "GPU worker"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := testutil.NewMockServer()
				defer srv.Close()

				var body map[string]any
				srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, r *http.Request) {
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode request body: %v", err)
					}
					w.Header().Set("Content-Type", "text/plain")
					_, _ = w.Write([]byte("inst_desc"))
				})
				srv.SetHandler(http.MethodGet, "/instances/inst_desc", func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":"inst_desc","status":"provisioning"}`))
				})

				c := NewTestClient(t, srv)
				_, err := c.Instances.Create(context.Background(), CreateInstanceRequest{
					InstanceType: "CPU.4V.16G",
					Image:        "ubuntu-24.04",
					Hostname:     "description-test",
					Description:  tc.description,
				})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				got, present := body["description"]
				if tc.want == nil {
					if present {
						t.Errorf("expected description to be omitted, got %v", got)
					}
					return
				}
				if got != tc.want {
					t.Errorf("expected description %v, got %v (present=%v)", tc.want, got, present)
				}
			})
		}
	})

	t.Run("startup script on the wire", func(t *testing.T) {
		script := "#!/bin/bash\napt-get update && apt-get install -y htop\n"
		cases := []struct {
			name          string
			startupScript string
			want          any // nil means the key must be absent
		}{
			{"omitted when empty", "", nil},
			{"sent unchanged", script, script},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := testutil.NewMockServer()
				defer srv.Close()

				var body map[string]any
				srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, r *http.Request) {
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode request body: %v", err)
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":"inst_startup_script","status":"provisioning"}`))
				})

				c := NewTestClient(t, srv)
				_, err := c.Instances.Create(context.Background(), CreateInstanceRequest{
					InstanceType:  "CPU.4V.16G",
					Image:         "ubuntu-24.04",
					Hostname:      "startup-script-test",
					StartupScript: tc.startupScript,
				})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				got, present := body["startup_script"]
				if tc.want == nil {
					if present {
						t.Errorf("expected startup_script to be omitted, got %v", got)
					}
					return
				}
				if got != tc.want {
					t.Errorf("expected startup_script %v, got %v (present=%v)", tc.want, got, present)
				}
			})
		}
	})

	t.Run("startup script validation", func(t *testing.T) {
		maxLengthScript := "#!" + strings.Repeat("a", maxStartupScriptRunes-2)
		maxLengthUnicodeScript := "#!" + strings.Repeat("💥", maxStartupScriptRunes-2)
		cases := []struct {
			name            string
			startupScript   string
			startupScriptID *string
			wantErr         bool
			wantErrMention  string
		}{
			{name: "neither script"},
			{name: "script ID only", startupScriptID: new("script_123")},
			{name: "valid inline script", startupScript: "#!/bin/sh\necho ready\n"},
			{name: "maximum length", startupScript: maxLengthScript},
			{name: "maximum length with multibyte Unicode", startupScript: maxLengthUnicodeScript},
			{name: "too many multibyte Unicode characters", startupScript: maxLengthUnicodeScript + "💥", wantErr: true, wantErrMention: "startup_script"},
			{name: "missing shebang", startupScript: "echo ready", wantErr: true, wantErrMention: `startup_script: must start with "#!"`},
			{name: "too long", startupScript: maxLengthScript + "a", wantErr: true, wantErrMention: "startup_script"},
			{name: "both script fields", startupScript: "#!/bin/sh\n", startupScriptID: new("script_123"), wantErr: true, wantErrMention: "startup_script_id"},
		}

		srv := testutil.NewMockServer()
		defer srv.Close()
		srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, _ *http.Request) {
			t.Error("an invalid startup script request reached the server")
			w.WriteHeader(http.StatusBadRequest)
		})
		c := NewTestClient(t, srv)

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := CreateInstanceRequest{
					InstanceType:    "CPU.4V.16G",
					Image:           "ubuntu-24.04",
					Hostname:        "startup-script-validation",
					StartupScript:   tc.startupScript,
					StartupScriptID: tc.startupScriptID,
				}
				var err error
				if tc.wantErr {
					_, err = c.Instances.Create(context.Background(), req)
				} else {
					err = req.Validate()
				}
				if tc.wantErr != (err != nil) {
					t.Fatalf("wantErr=%v, got %v", tc.wantErr, err)
				}
				if err != nil && tc.wantErrMention != "" && !strings.Contains(err.Error(), tc.wantErrMention) {
					t.Errorf("expected error to mention %q, got %q", tc.wantErrMention, err)
				}
			})
		}
	})
}

func TestInstanceService_CreateWithLaunchSecurity(t *testing.T) {
	block := bytes.Repeat([]byte{1}, LaunchSecurityIDBlockSize)
	auth := bytes.Repeat([]byte{2}, LaunchSecurityIDAuthSize)
	host := bytes.Repeat([]byte{3}, LaunchSecurityHostDataSize)
	for _, tc := range []struct {
		name  string
		input *LaunchSecurity
		want  map[string]any
	}{
		{"SNP", &LaunchSecurity{HostData: host, IDBlock: block, IDAuth: auth, AuthorKeyEnabled: true}, map[string]any{
			"host_data": base64.StdEncoding.EncodeToString(host), "id_block": base64.StdEncoding.EncodeToString(block),
			"id_auth": base64.StdEncoding.EncodeToString(auth), "author_key_enabled": true,
		}},
		{"TDX", &LaunchSecurity{MRConfigID: bytes.Repeat([]byte{4}, LaunchSecurityTDXMRSize), MROwner: bytes.Repeat([]byte{5}, LaunchSecurityTDXMRSize), MROwnerConfig: bytes.Repeat([]byte{6}, LaunchSecurityTDXMRSize)}, map[string]any{
			"mr_config_id":    base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, LaunchSecurityTDXMRSize)),
			"mr_owner":        base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, LaunchSecurityTDXMRSize)),
			"mr_owner_config": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{6}, LaunchSecurityTDXMRSize)),
		}},
		{"none", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testutil.NewMockServer()
			defer srv.Close()
			srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				got, present := body["launch_security"]
				if present != (tc.want != nil) || (present && !reflect.DeepEqual(got, tc.want)) {
					t.Errorf("launch_security = %v, want %v", got, tc.want)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"inst_cc","hostname":"cc"}`))
			})
			c := NewTestClient(t, srv)
			instance, err := c.Instances.Create(context.Background(), CreateInstanceRequest{
				InstanceType: "8B300.240V.CC", Image: "ubuntu-24.04", Hostname: "cc", LaunchSecurity: tc.input,
			})
			if err != nil || instance.ID != "inst_cc" {
				t.Fatalf("create failed: %v (%v)", err, instance)
			}
		})
	}
}

func TestLaunchSecurityValidation(t *testing.T) {
	block := make([]byte, LaunchSecurityIDBlockSize)
	auth := make([]byte, LaunchSecurityIDAuthSize)
	mr := make([]byte, LaunchSecurityTDXMRSize)
	for _, tc := range []struct {
		name    string
		input   LaunchSecurity
		wantErr string
	}{
		{"host data", LaunchSecurity{HostData: make([]byte, LaunchSecurityHostDataSize)}, ""},
		{"ID block pair", LaunchSecurity{IDBlock: block, IDAuth: auth, AuthorKeyEnabled: true}, ""},
		{"TDX", LaunchSecurity{MRConfigID: mr, MROwner: mr, MROwnerConfig: mr}, ""},
		{"nothing set", LaunchSecurity{}, "no inputs set"},
		{"empty host data", LaunchSecurity{HostData: []byte{}}, "host_data: the length must be exactly 32"},
		{"empty ID block pair", LaunchSecurity{IDBlock: []byte{}, IDAuth: []byte{}}, "id_block: the length must be exactly 96"},
		{"empty MR", LaunchSecurity{MRConfigID: mr, MROwner: []byte{}}, "mr_owner: the length must be exactly 48"},
		{"host data size", LaunchSecurity{HostData: make([]byte, 31)}, "host_data: the length must be exactly 32"},
		{"ID auth size", LaunchSecurity{IDBlock: block, IDAuth: auth[:10]}, "id_auth: the length must be exactly 4096"},
		{"MR size", LaunchSecurity{MROwner: mr[:47]}, "mr_owner: the length must be exactly 48"},
		{"block without auth", LaunchSecurity{IDBlock: block}, "set together"},
		{"auth without block", LaunchSecurity{IDAuth: auth}, "set together"},
		{"author key alone", LaunchSecurity{AuthorKeyEnabled: true}, "requires id_block and id_auth"},
		{"mixed vendors", LaunchSecurity{HostData: make([]byte, LaunchSecurityHostDataSize), MROwner: mr}, "cannot be combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := CreateInstanceRequest{InstanceType: "8B300.240V.CC", Image: "ubuntu-24.04", Hostname: "cc", LaunchSecurity: &tc.input}
			err := req.Validate()
			if (tc.wantErr != "") != (err != nil) || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error %q, got %v", tc.wantErr, err)
			}
		})
	}

	t.Run("invalid input never reaches the API", func(t *testing.T) {
		srv := testutil.NewMockServer()
		defer srv.Close()
		srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, _ *http.Request) {
			t.Errorf("an invalid request reached the server")
			w.WriteHeader(http.StatusBadRequest)
		})
		c := NewTestClient(t, srv)
		_, err := c.Instances.Create(context.Background(), CreateInstanceRequest{
			InstanceType: "8B300.240V.CC", Image: "ubuntu-24.04", Hostname: "cc",
			LaunchSecurity: &LaunchSecurity{IDBlock: []byte{}, IDAuth: []byte{}},
		})
		if err == nil || !strings.Contains(err.Error(), "id_block: the length must be exactly 96") {
			t.Fatalf("expected a validation error, got %v", err)
		}
	})
}

func TestInstanceService_CreateFailureLogsRedactedBody(t *testing.T) {
	host := bytes.Repeat([]byte{0xff}, LaunchSecurityHostDataSize)
	encoded := base64.StdEncoding.EncodeToString(host)
	srv := testutil.NewMockServer()
	defer srv.Close()
	srv.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		escaped := strings.ReplaceAll(encoded, "/", `\/`)
		_, _ = w.Write([]byte(`{"message":"launch_security rejected: ` + escaped + `","details":["` + escaped + `"],"launch_security":{"host_data":"` + encoded + `"},"startup_script":"echo top-secret"}`))
	})
	c := NewTestClient(t, srv)
	logger := &recordingLogger{}
	c.Logger = logger
	c.Middleware = NewDefaultMiddlewareWithUserAgent(logger, c.UserAgent)
	_, err := c.Instances.Create(context.Background(), CreateInstanceRequest{
		InstanceType: "8B300.240V.CC", Image: "ubuntu-24.04", Hostname: "cc", LaunchSecurity: &LaunchSecurity{HostData: host},
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected a 400 API error, got %v", err)
	}
	if apiErr.Message != "launch_security rejected: [REDACTED]" || apiErr.Details != `["[REDACTED]"]` {
		t.Fatal("expected the API diagnostic with echoed inputs redacted")
	}
	logged := strings.Join(logger.lines, "\n")
	for _, want := range []string{"status 400", "launch_security rejected", `"host_data":"[REDACTED]"`} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected %q in the debug log, got:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, encoded) || strings.Contains(logged, "top-secret") {
		t.Fatalf("a sensitive value leaked into the debug log:\n%s", logged)
	}
}

func TestInstanceService_CreateInInstanceGroup(t *testing.T) {
	tests := []struct {
		name string
		req  CreateInstanceRequest
		want map[string]any
	}{
		{
			name: "inherit group defaults",
			req: CreateInstanceRequest{
				Hostname:        "worker-1",
				InstanceGroupID: "group_123",
			},
			want: map[string]any{
				"hostname":          "worker-1",
				"instance_group_id": "group_123",
			},
		},
		{
			name: "set type and location explicitly",
			req: CreateInstanceRequest{
				Hostname:        "worker-explicit",
				InstanceGroupID: "group_123",
				InstanceType:    "8V100.80S",
				Image:           "ubuntu-24.04",
				LocationCode:    LocationFIN02,
			},
			want: map[string]any{
				"hostname":          "worker-explicit",
				"instance_group_id": "group_123",
				"instance_type":     "8V100.80S",
				"image":             "ubuntu-24.04",
				"location_code":     "FIN-02",
			},
		},
		{
			name: "override group defaults",
			req: CreateInstanceRequest{
				Hostname:        "worker-2",
				InstanceGroupID: "group_123",
				Image:           "ubuntu-22.04",
				SSHKeyIDs:       []string{"key_b"},
				StartupScriptID: new("script_b"),
				OSVolume:        &OSVolumeCreateRequest{Name: "worker-2-os", Size: 500},
			},
			want: map[string]any{
				"hostname":          "worker-2",
				"instance_group_id": "group_123",
				"image":             "ubuntu-22.04",
				"ssh_key_ids":       []any{"key_b"},
				"startup_script_id": "script_b",
				"os_volume":         map[string]any{"name": "worker-2-os", "size": float64(500)},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mockServer := testutil.NewMockServer()
			defer mockServer.Close()
			client := NewTestClient(t, mockServer)

			mockServer.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode create request: %v", err)
				}
				if !reflect.DeepEqual(body, test.want) {
					t.Errorf("create body = %#v, want %#v", body, test.want)
				}
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusAccepted)
				if _, err := w.Write([]byte("inst_group_123")); err != nil {
					t.Errorf("write mock response: %v", err)
				}
			})
			mockServer.SetHandler(http.MethodGet, "/instances/inst_group_123", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := w.Write([]byte(`{"id":"inst_group_123"}`)); err != nil {
					t.Errorf("write mock response: %v", err)
				}
			})

			instance, err := client.Instances.Create(t.Context(), test.req)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if instance.ID != "inst_group_123" {
				t.Errorf("instance ID = %q, want inst_group_123", instance.ID)
			}
		})
	}
}

func TestInstanceService_CreateSpotWithDiscontinuePolicy(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("create spot instance with on_spot_discontinue on os_volume", func(t *testing.T) {
		req := CreateInstanceRequest{
			InstanceType: "CPU.4V.16G",
			Image:        "ubuntu-24.04",
			Hostname:     "test-spot-instance",
			Description:  "test spot instance",
			SSHKeyIDs:    []string{"key_123"},
			LocationCode: "FIN-03",
			IsSpot:       true,
			OSVolume: &OSVolumeCreateRequest{
				Name:              "test-os-volume",
				Size:              55,
				OnSpotDiscontinue: SpotDiscontinueDeletePermanent,
			},
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if instance == nil {
			t.Fatal("expected instance, got nil")
		}
	})

	t.Run("create spot instance with on_spot_discontinue on additional volumes", func(t *testing.T) {
		req := CreateInstanceRequest{
			InstanceType: "CPU.4V.16G",
			Image:        "ubuntu-24.04",
			Hostname:     "test-spot-volumes",
			Description:  "test spot volumes",
			SSHKeyIDs:    []string{"key_123"},
			LocationCode: "FIN-03",
			IsSpot:       true,
			OSVolume: &OSVolumeCreateRequest{
				Name:              "test-os-volume",
				Size:              55,
				OnSpotDiscontinue: SpotDiscontinueKeepDetached,
			},
			Volumes: []VolumeCreateRequest{
				{
					Size:              500,
					Type:              VolumeTypeNVMe,
					Name:              "data-vol",
					OnSpotDiscontinue: SpotDiscontinueMoveToTrash,
				},
			},
		}

		ctx := context.Background()
		instance, err := client.Instances.Create(ctx, req)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if instance == nil {
			t.Fatal("expected instance, got nil")
		}
	})
}

func TestInstanceService_Action(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("202 single instance returns results", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action: ActionShutdown,
			ID:     []string{"inst_123"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(results))
		}
		if results[0].InstanceID != "inst_123" {
			t.Errorf("expected instanceId 'inst_123', got '%s'", results[0].InstanceID)
		}
		if results[0].Status != "success" {
			t.Errorf("expected status 'success', got '%s'", results[0].Status)
		}
	})

	t.Run("202 multiple instances returns results", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action: ActionShutdown,
			ID:     []string{"inst_123", "inst_456"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 2 {
			t.Fatalf("expected 2 results, got %d", len(results))
		}
	})

	t.Run("action delete with volumes", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action:    ActionDelete,
			ID:        []string{"inst_123"},
			VolumeIDs: []string{"vol_123"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(results))
		}
	})

	t.Run("action delete with empty volume_ids (no volumes deleted)", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action:    ActionDelete,
			ID:        []string{"inst_123"},
			VolumeIDs: []string{},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(results))
		}
	})

	t.Run("action delete with nil volume_ids (API default)", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action: ActionDelete,
			ID:     []string{"inst_123"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(results))
		}
	})

	t.Run("action delete with volumes permanently", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action:            ActionDelete,
			ID:                []string{"inst_123"},
			VolumeIDs:         []string{"vol_123"},
			DeletePermanently: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(results))
		}
	})

	t.Run("action discontinue with volumes permanently", func(t *testing.T) {
		ctx := context.Background()
		results, err := client.Instances.Action(ctx, InstanceActionRequest{
			Action:            ActionDiscontinue,
			ID:                []string{"inst_123"},
			VolumeIDs:         []string{"vol_123"},
			DeletePermanently: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(results))
		}
	})

}

func TestInstanceService_Action_204_AlreadyInState(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	mockServer.SetHandler("PUT", "/instances", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	client := NewTestClient(t, mockServer)
	ctx := context.Background()

	results, err := client.Instances.Action(ctx, InstanceActionRequest{
		Action: ActionBoot,
		ID:     []string{"inst_123"},
	})
	if err != nil {
		t.Fatalf("unexpected error for 204: %v", err)
	}
	if results != nil {
		t.Errorf("expected nil results for 204, got %v", results)
	}
}

func TestInstanceService_Action_207_PartialFailure(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	mockServer.SetHandler("PUT", "/instances", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusMultiStatus)
		writeTestJSON(t, w, []map[string]any{
			{"action": "shutdown", "instanceId": "inst_123", "status": "success"},
			{"action": "shutdown", "instanceId": "inst_456", "status": "error", "error": "instance not found", "statusCode": 404},
		})
	})

	client := NewTestClient(t, mockServer)
	ctx := context.Background()

	results, err := client.Instances.Action(ctx, InstanceActionRequest{
		Action: ActionShutdown,
		ID:     []string{"inst_123", "inst_456"},
	})

	if err != nil {
		t.Fatalf("unexpected error for 207: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if results[0].Status != "success" {
		t.Errorf("expected first result success, got %s", results[0].Status)
	}
	if results[1].Status != "error" {
		t.Errorf("expected second result error, got %s", results[1].Status)
	}
	if results[1].Error != "instance not found" {
		t.Errorf("expected error message 'instance not found', got '%s'", results[1].Error)
	}
	if results[1].StatusCode != 404 {
		t.Errorf("expected status code 404, got %d", results[1].StatusCode)
	}
}

func TestInstanceService_Action_400_BadRequest(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	mockServer.SetHandler("PUT", "/instances", func(w http.ResponseWriter, _ *http.Request) {
		testutil.ErrorResponse(w, http.StatusBadRequest, "action not allowed in current state")
	})

	client := NewTestClient(t, mockServer)
	ctx := context.Background()

	results, err := client.Instances.Action(ctx, InstanceActionRequest{
		Action: ActionBoot,
		ID:     []string{"inst_123"},
	})

	if err == nil {
		t.Fatal("expected error for 400, got nil")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", apiErr.StatusCode)
	}

	if results != nil {
		t.Errorf("expected nil results for 400, got %v", results)
	}
}

func TestInstanceService_Action_404_NotFound(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	mockServer.SetHandler("PUT", "/instances", func(w http.ResponseWriter, _ *http.Request) {
		testutil.ErrorResponse(w, http.StatusNotFound, "instance not found")
	})

	client := NewTestClient(t, mockServer)
	ctx := context.Background()

	results, err := client.Instances.Action(ctx, InstanceActionRequest{
		Action: ActionDelete,
		ID:     []string{"inst_nonexistent"},
	})

	if err == nil {
		t.Fatal("expected error for 404, got nil")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", apiErr.StatusCode)
	}

	if results != nil {
		t.Errorf("expected nil results for 404, got %v", results)
	}
}

func TestInstanceService_ConvenienceMethods(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("boot instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Boot(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("start instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Start(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("shutdown instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Shutdown(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("delete instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Delete(ctx, []string{"inst_123"}, []string{"vol_123"}, false)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("delete instance permanently", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Delete(ctx, []string{"inst_123"}, []string{"vol_123"}, true)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("discontinue instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Discontinue(ctx, []string{"inst_123"}, nil, false)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("discontinue instance with volumes permanently", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Discontinue(ctx, []string{"inst_123"}, []string{"vol_123"}, true)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("hibernate instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Hibernate(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("configure spot instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.ConfigureSpot(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("force shutdown instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.ForceShutdown(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("delete stuck instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.DeleteStuck(ctx, []string{"vol_123"}, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("deploy instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Deploy(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("transfer instance", func(t *testing.T) {
		ctx := context.Background()
		err := client.Instances.Transfer(ctx, "inst_123")
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func writeTestJSON(t testing.TB, w http.ResponseWriter, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("encode mock JSON response: %v", err)
	}
}
