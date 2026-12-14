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

package testutil

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"
)

// API path constants
const (
	pathSSHKeys    = "/sshkeys"
	pathSSHKeysAlt = "/ssh-keys"
	pathScripts    = "/scripts"
	pathClusters   = "/clusters"
	pathVolumes    = "/volumes"
)

// Mock data constants
const (
	mockIPAddress = "1.2.3.4"
)

// Mock response constants
const mockScalingOptionsResponse = `{
	"min_replica_count": 1,
	"max_replica_count": 50,
	"scale_down_policy": {
		"delay_seconds": 300
	},
	"scale_up_policy": {
		"delay_seconds": 300
	},
	"queue_message_ttl_seconds": 500,
	"concurrent_requests_per_replica": 1,
	"scaling_triggers": {
		"queue_load": {
			"threshold": 0.5
		},
		"cpu_utilization": {
			"enabled": true,
			"threshold": 80
		},
		"gpu_utilization": {
			"enabled": true,
			"threshold": 80
		}
	}
}`

const mockUpdatedContainerDeploymentResponse = `{
	"name": "test-deployment",
	"containers": [
		{
			"name": "updated-container",
			"image": {
				"image": "nginx:latest",
				"last_updated_at": "2024-01-01T00:00:00.000Z"
			},
			"exposed_port": 8080
		}
	],
	"endpoint_base_url": "https://containers.datacrunch.io/test-deployment",
	"created_at": "2024-01-01T00:00:00.000Z",
	"compute": {
		"name": "H100",
		"size": 1
	},
	"container_registry_settings": {
		"is_private": false
	},
	"is_spot": false
}`

const mockUpdatedJobDeploymentResponse = `{
	"name": "test-job",
	"containers": [
		{
			"name": "updated-job-container",
			"image": {
				"image": "registry-1.docker.io/chentex/random-logger:v1.0.1",
				"last_updated_at": "2025-11-26T16:37:50.932Z"
			},
			"exposed_port": 8080
		}
	],
	"endpoint_base_url": "https://containers.datacrunch.io/test-job",
	"created_at": "2021-08-31T12:00:00.000Z",
	"compute": {
		"name": "H100",
		"size": 1
	},
	"container_registry_settings": {
		"is_private": false
	},
	"scaling": {
		"max_replica_count": 2,
		"queue_message_ttl_seconds": 300,
		"deadline_seconds": 3600
	}
}`

// TestClientConfig holds configuration for creating test clients
type TestClientConfig struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
}

// NewTestClientConfig creates a standard test client configuration for the given mock server
func NewTestClientConfig(mockServer *MockServer) TestClientConfig {
	return TestClientConfig{
		BaseURL:      mockServer.URL(),
		ClientID:     "test_client_id",
		ClientSecret: "test_client_secret",
	}
}

// Mock types to avoid circular imports
type Instance struct {
	ID               string         `json:"id"`
	IP               *string        `json:"ip"`
	PrivateIP        *string        `json:"private_ip"`
	PrivateNetworkID *string        `json:"private_network_id"`
	SubnetID         *string        `json:"subnet_id"`
	Status           string         `json:"status"`
	CreatedAt        time.Time      `json:"created_at"`
	CPU              map[string]any `json:"cpu"`
	GPU              map[string]any `json:"gpu"`
	GPUMemory        map[string]any `json:"gpu_memory"`
	Memory           map[string]any `json:"memory"`
	Storage          map[string]any `json:"storage"`
	Hostname         string         `json:"hostname"`
	Description      string         `json:"description"`
	Location         string         `json:"location"`
	PricePerHour     float64        `json:"price_per_hour"`
	IsSpot           bool           `json:"is_spot"`
	InstanceType     string         `json:"instance_type"`
	Image            string         `json:"image"`
	OSName           string         `json:"os_name"`
	StartupScriptID  *string        `json:"startup_script_id"`
	SSHKeyIDs        []string       `json:"ssh_key_ids"`
	OSVolumeID       *string        `json:"os_volume_id"`
	JupyterToken     string         `json:"jupyter_token"`
	Contract         string         `json:"contract"`
	Pricing          string         `json:"pricing"`
	VolumeIDs        []string       `json:"volume_ids"`
	Tags             []Tag          `json:"tags"`
}

type CreateInstanceRequest struct {
	InstanceType    string                 `json:"instance_type"`
	Image           string                 `json:"image"`
	Hostname        string                 `json:"hostname"`
	Description     string                 `json:"description"`
	SSHKeyIDs       []string               `json:"ssh_key_ids,omitempty"`
	LocationCode    string                 `json:"location_code,omitempty"`
	Contract        string                 `json:"contract,omitempty"`
	Pricing         string                 `json:"pricing,omitempty"`
	StartupScriptID *string                `json:"startup_script_id,omitempty"`
	Volumes         []VolumeCreateRequest  `json:"volumes,omitempty"`
	ExistingVolumes []string               `json:"existing_volumes,omitempty"`
	OSVolume        *OSVolumeCreateRequest `json:"os_volume,omitempty"`
	IsSpot          bool                   `json:"is_spot,omitempty"`
	Coupon          *string                `json:"coupon,omitempty"`
	Network         string                 `json:"network,omitempty"`
	Subnet          string                 `json:"subnet,omitempty"`
	PrivateIP       *string                `json:"private_ip,omitempty"`
	PublicIP        *string                `json:"public_ip,omitempty"`
}

type VolumeCreateRequest struct {
	Size int          `json:"size"`
	Type string       `json:"type"`
	Name string       `json:"name"`
	Tags []TagRequest `json:"tags,omitempty"`
}

type OSVolumeCreateRequest struct {
	Name              string       `json:"name"`
	Size              int          `json:"size"`
	OnSpotDiscontinue string       `json:"on_spot_discontinue,omitempty"`
	Tags              []TagRequest `json:"tags,omitempty"`
}

type InstanceActionRequest struct {
	Action    string   `json:"action"`
	ID        []string `json:"id"`
	VolumeIDs []string `json:"volume_ids,omitempty"`
}

type Balance struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type SSHKey struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	PublicKey   string    `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

type Location struct {
	Code                      string  `json:"code"`
	Name                      string  `json:"name"`
	Country                   string  `json:"country"`
	CountryCode               string  `json:"country_code"`
	Available                 bool    `json:"available"`
	IsPrivateNetworksEnabled  bool    `json:"is_private_networks_enabled"`
	PrivateNetworkAutoSubnet  *string `json:"private_network_auto_subnet"`
	IsLegacyNetworkingEnabled bool    `json:"is_legacy_networking_enabled"`
}

type PrivateNetwork struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Mode            string    `json:"mode"`
	IsDefault       bool      `json:"is_default"`
	CreatedByUserID string    `json:"created_by_user_id"`
	CreatedAt       time.Time `json:"created_at"`
}

type CreatePrivateNetworkRequest struct {
	Name      string `json:"name"`
	Mode      string `json:"mode,omitempty"`
	IsDefault bool   `json:"is_default,omitempty"`
}

type UpdatePrivateNetworkRequest struct {
	Name      *string `json:"name,omitempty"`
	IsDefault *bool   `json:"is_default,omitempty"`
}

type AttachedInstance struct {
	ID        string  `json:"id"`
	Hostname  string  `json:"hostname"`
	PrivateIP string  `json:"private_ip"`
	PublicIP  *string `json:"public_ip"`
	Status    string  `json:"status"`
}

type Subnet struct {
	ID                   string            `json:"id"`
	Location             Location          `json:"location"`
	Name                 string            `json:"name"`
	CIDR                 string            `json:"cidr"`
	IsDefault            bool              `json:"is_default"`
	UsedIPCount          int               `json:"used_ip_count"`
	TotalIPCount         int               `json:"total_ip_count"`
	DefaultRouteInstance *AttachedInstance `json:"default_route_instance"`
	CreatedByUserID      string            `json:"created_by_user_id"`
	CreatedAt            time.Time         `json:"created_at"`
}

type CreateSubnetRequest struct {
	LocationCode string `json:"location_code"`
	Name         string `json:"name"`
	CIDR         string `json:"cidr"`
	IsDefault    *bool  `json:"is_default,omitempty"`
}

type PrivateNetworkWorkloadModel struct {
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	Category         string  `json:"category"`
	Manufacturer     string  `json:"manufacturer"`
	ClusterModelCode *string `json:"cluster_model_code"`
}

type PrivateNetworkWorkloadTemplate struct {
	InstanceType string  `json:"instance_type"`
	CPUCores     int     `json:"cpu_cores"`
	CPUModel     *string `json:"cpu_model"`
	GPUNumber    int     `json:"gpu_number"`
	GPUVRAMGB    int     `json:"gpu_vram_gb"`
	RAMGB        int     `json:"ram_gb"`
}

type PrivateNetworkWorkload struct {
	ID              string                         `json:"id"`
	SubnetID        string                         `json:"subnet_id"`
	Location        Location                       `json:"location"`
	Hostname        string                         `json:"hostname"`
	Status          string                         `json:"status"`
	Model           PrivateNetworkWorkloadModel    `json:"model"`
	Template        PrivateNetworkWorkloadTemplate `json:"template"`
	PrivateIP       string                         `json:"private_ip"`
	PublicIP        *string                        `json:"public_ip"`
	CreatedAt       time.Time                      `json:"created_at"`
	CreatedByUserID *string                        `json:"created_by_user_id"`
}

type UpdateSubnetRequest struct {
	Name      *string `json:"name,omitempty"`
	IsDefault *bool   `json:"is_default,omitempty"`
}

type Route struct {
	ID              string            `json:"id"`
	SubnetID        string            `json:"subnet_id"`
	Location        Location          `json:"location"`
	Instance        *AttachedInstance `json:"instance"`
	Destination     string            `json:"destination"`
	CreatedByUserID string            `json:"created_by_user_id"`
	CreatedAt       time.Time         `json:"created_at"`
}

type CreateRouteRequest struct {
	Destination string `json:"destination"`
	InstanceID  string `json:"instance_id"`
}

type VolumeAttachedInstance struct {
	ID                  string  `json:"id"`
	AutoRentalExtension *bool   `json:"auto_rental_extension"`
	IP                  *string `json:"ip"`
	InstanceType        string  `json:"instance_type"`
	Status              string  `json:"status"`
	OSVolumeID          *string `json:"os_volume_id"`
	Hostname            string  `json:"hostname"`
}

type VolumeLongTerm struct {
	EndDate             time.Time `json:"end_date"`
	LongTermPeriod      string    `json:"long_term_period"`
	DiscountPercentage  int       `json:"discount_percentage"`
	AutoRentalExtension bool      `json:"auto_rental_extension"`
	NextPeriodPrice     float64   `json:"next_period_price"`
	CurrentPeriodPrice  float64   `json:"current_period_price"`
}

type Volume struct {
	ID                       string                   `json:"id"`
	Name                     string                   `json:"name"`
	Size                     int                      `json:"size"`
	Type                     string                   `json:"type"`
	Status                   string                   `json:"status"`
	CreatedAt                time.Time                `json:"created_at"`
	InstanceID               *string                  `json:"instance_id"`
	Instances                []VolumeAttachedInstance `json:"instances"`
	Location                 string                   `json:"location"`
	Contract                 string                   `json:"contract,omitempty"`
	IsOSVolume               bool                     `json:"is_os_volume"`
	Target                   *string                  `json:"target"`
	SSHKeyIDs                []string                 `json:"ssh_key_ids"`
	PseudoPath               *string                  `json:"pseudo_path"`
	CreateDirectoryCommand   *string                  `json:"create_directory_command"`
	MountCommand             *string                  `json:"mount_command"`
	FilesystemToFstabCommand *string                  `json:"filesystem_to_fstab_command"`
	BaseHourlyCost           float64                  `json:"base_hourly_cost"`
	MonthlyPrice             float64                  `json:"monthly_price"`
	Currency                 string                   `json:"currency"`
	LongTerm                 *VolumeLongTerm          `json:"long_term"`
	Tags                     []Tag                    `json:"tags"`
}

// Tag mirrors verda.Tag for mock responses
type Tag struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// TagRequest mirrors verda.TagRequest for decoding mock requests
type TagRequest struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

type StartupScript struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Script    string    `json:"script"`
	CreatedAt time.Time `json:"created_at"`
}

type VolumeType struct {
	Type                 string          `json:"type"`
	Price                VolumeTypePrice `json:"price"`
	IsSharedFS           bool            `json:"is_shared_fs"`
	BurstBandwidth       float64         `json:"burst_bandwidth"`
	ContinuousBandwidth  float64         `json:"continuous_bandwidth"`
	InternalNetworkSpeed float64         `json:"internal_network_speed"`
	IOPS                 string          `json:"iops"`
}

type VolumeTypePrice struct {
	PricePerMonthPerGB float64 `json:"price_per_month_per_gb"`
	CPSPerGB           float64 `json:"cps_per_gb"`
	Currency           string  `json:"currency"`
}

type Image struct {
	ID        string   `json:"id"`
	ImageType string   `json:"image_type"`
	Name      string   `json:"name"`
	IsDefault bool     `json:"is_default"`
	IsCluster bool     `json:"is_cluster"`
	Details   []string `json:"details"`
	Category  string   `json:"category"`
}

type ContainerType struct {
	ID                  string         `json:"id"`
	Model               string         `json:"model"`
	Name                string         `json:"name"`
	InstanceType        string         `json:"instance_type"`
	CPU                 map[string]any `json:"cpu"`
	GPU                 map[string]any `json:"gpu"`
	GPUMemory           map[string]any `json:"gpu_memory"`
	Memory              map[string]any `json:"memory"`
	ServerlessPrice     float64        `json:"serverless_price"`
	ServerlessSpotPrice float64        `json:"serverless_spot_price"`
	Currency            string         `json:"currency"`
	Manufacturer        string         `json:"manufacturer"`
}

type InstanceTypeInfo struct {
	ID              string         `json:"id"`
	InstanceType    string         `json:"instance_type"`
	Model           string         `json:"model"`
	Name            string         `json:"name"`
	CPU             map[string]any `json:"cpu"`
	GPU             map[string]any `json:"gpu"`
	GPUMemory       map[string]any `json:"gpu_memory"`
	Memory          map[string]any `json:"memory"`
	PricePerHour    float64        `json:"price_per_hour"`
	SpotPrice       float64        `json:"spot_price"`
	DynamicPrice    float64        `json:"dynamic_price"`
	MaxDynamicPrice float64        `json:"max_dynamic_price"`
	Storage         map[string]any `json:"storage"`
	Currency        string         `json:"currency"`
	Manufacturer    string         `json:"manufacturer"`
	BestFor         []string       `json:"best_for"`
	Description     string         `json:"description"`
}

type LocationAvailability struct {
	LocationCode   string   `json:"location_code"`
	Availabilities []string `json:"availabilities"`
}

type PriceHistoryRecord struct {
	Date                string  `json:"date"`
	FixedPricePerHour   float64 `json:"fixed_price_per_hour"`
	DynamicPricePerHour float64 `json:"dynamic_price_per_hour"`
	Currency            string  `json:"currency"`
}

type LongTermPeriod struct {
	Code               string  `json:"code"`
	Name               string  `json:"name"`
	IsEnabled          bool    `json:"is_enabled"`
	UnitName           string  `json:"unit_name"`
	UnitValue          int     `json:"unit_value"`
	DiscountPercentage float64 `json:"discount_percentage"`
}

type ClusterWorkerNode struct {
	ID        string `json:"id"`
	Hostname  string `json:"hostname"`
	PublicIP  string `json:"public_ip"`
	PrivateIP string `json:"private_ip"`
	Status    string `json:"status"`
}

type ClusterSharedVolume struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	MountPoint      string `json:"mount_point"`
	SizeInGigabytes int    `json:"size_in_gigabytes"`
}

type Cluster struct {
	ID                string                `json:"id"`
	IP                *string               `json:"ip"`
	Status            string                `json:"status"`
	CreatedAt         time.Time             `json:"created_at"`
	CPU               map[string]any        `json:"cpu"`
	GPU               map[string]any        `json:"gpu"`
	GPUMemory         map[string]any        `json:"gpu_memory"`
	Memory            map[string]any        `json:"memory"`
	Hostname          string                `json:"hostname"`
	Description       string                `json:"description"`
	Location          string                `json:"location"`
	PricePerHour      float64               `json:"price_per_hour"`
	ClusterType       string                `json:"cluster_type"`
	Image             string                `json:"image"`
	OSName            string                `json:"os_name"`
	SSHKeyIDs         []string              `json:"ssh_key_ids"`
	Contract          string                `json:"contract"`
	StartupScriptID   *string               `json:"startup_script_id,omitempty"`
	AutoRentExtension *bool                 `json:"auto_rent_extension,omitempty"`
	TurnToPayAsYouGo  *bool                 `json:"turn_to_pay_as_you_go,omitempty"`
	LongTermPeriod    *string               `json:"long_term_period,omitempty"`
	WorkerNodes       []ClusterWorkerNode   `json:"worker_nodes,omitempty"`
	SharedVolumes     []ClusterSharedVolume `json:"shared_volumes,omitempty"`
	Tags              []Tag                 `json:"tags"`
}

type ClusterSharedVolumeSpec struct {
	Name string `json:"name"`
	Size int    `json:"size"`
}

type ClusterExistingVolume struct {
	ID string `json:"id"`
}

type CreateClusterRequest struct {
	ClusterType       string                  `json:"cluster_type"`
	Image             string                  `json:"image"`
	Hostname          string                  `json:"hostname"`
	Description       string                  `json:"description"`
	SSHKeyIDs         []string                `json:"ssh_key_ids"`
	LocationCode      string                  `json:"location_code,omitempty"`
	Contract          string                  `json:"contract,omitempty"`
	StartupScriptID   *string                 `json:"startup_script_id,omitempty"`
	AutoRentExtension *bool                   `json:"auto_rent_extension,omitempty"`
	TurnToPayAsYouGo  *bool                   `json:"turn_to_pay_as_you_go,omitempty"`
	SharedVolume      ClusterSharedVolumeSpec `json:"shared_volume"`
	ExistingVolumes   []ClusterExistingVolume `json:"existing_volumes,omitempty"`
}

type ClusterActionItem struct {
	Action string `json:"action"`
	ID     string `json:"id"`
}

type ClusterActionsRequest struct {
	Actions []ClusterActionItem `json:"actions"`
}

type ClusterType struct {
	ID           string         `json:"id"`
	Model        string         `json:"model"`
	Name         string         `json:"name"`
	ClusterType  string         `json:"cluster_type"`
	CPU          map[string]any `json:"cpu"`
	GPU          map[string]any `json:"gpu"`
	GPUMemory    map[string]any `json:"gpu_memory"`
	Memory       map[string]any `json:"memory"`
	PricePerHour float64        `json:"price_per_hour"`
	Currency     string         `json:"currency"`
	Manufacturer string         `json:"manufacturer"`
	NodeDetails  []any          `json:"node_details"`
	SupportedOS  []string       `json:"supported_os"`
}

type ClusterAvailability struct {
	LocationCode   string   `json:"location_code"`
	Availabilities []string `json:"availabilities"`
}

type ClusterImage struct {
	ID        string   `json:"id"`
	ImageType string   `json:"image_type"`
	Name      string   `json:"name"`
	IsDefault bool     `json:"is_default"`
	Details   []string `json:"details"`
	Category  string   `json:"category"`
	IsCluster bool     `json:"is_cluster"`
}

// Instance status constants - must match pkg/verda/types.go values
const (
	StatusRunning = "running"
	StatusPending = "pending"
	LocationFIN03 = "FIN-03"
	pathInstances = "/instances"
	// nolint:gosec // G101: This is a URL path, not a credential
	pathOAuth2Token     = "/oauth2/token"
	pathPrivateNetworks = "/private-networks"
)

// MockServer provides a test HTTP server for mocking Verda API responses
type MockServer struct {
	server   *httptest.Server
	handlers map[string]http.HandlerFunc
	mu       sync.RWMutex
	sshKeys  map[string]SSHKey        // Store created SSH keys
	scripts  map[string]StartupScript // Store created startup scripts
	tags     map[string][]Tag         // Store tags per "<basePath>/<resourceID>"
	// Subnets per private network ID, in creation order. A network with an
	// entry (even an empty one) is served from this store; other networks get
	// fixtures.
	subnets   map[string][]Subnet
	subnetSeq int
}

// NewMockServer creates a new mock server
func NewMockServer() *MockServer {
	ms := &MockServer{
		handlers: make(map[string]http.HandlerFunc),
		sshKeys:  make(map[string]SSHKey),
		scripts:  make(map[string]StartupScript),
		tags:     make(map[string][]Tag),
		subnets:  make(map[string][]Subnet),
	}

	ms.server = httptest.NewServer(http.HandlerFunc(ms.handleRequest))
	return ms
}

// URL returns the mock server URL
func (ms *MockServer) URL() string {
	return ms.server.URL
}

// Close shuts down the mock server
func (ms *MockServer) Close() {
	ms.server.Close()
}

// SetHandler sets a custom handler for a specific path and method
func (ms *MockServer) SetHandler(method, path string, handler http.HandlerFunc) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	key := method + " " + path
	ms.handlers[key] = handler
}

// handleRequest routes requests to appropriate handlers
//
//nolint:gocyclo // Mock server router naturally has high complexity
func (ms *MockServer) handleRequest(w http.ResponseWriter, r *http.Request) {
	ms.mu.RLock()
	key := r.Method + " " + r.URL.Path
	handler, exists := ms.handlers[key]
	ms.mu.RUnlock()

	if exists {
		handler(w, r)
		return
	}

	// Default handlers
	switch {
	case r.Method == http.MethodPost && r.URL.Path == pathOAuth2Token:
		ms.handleAuth(w, r)
	// Tags - shared shape across instances, volumes and clusters. These must be
	// matched before the resource-level prefix routes below.
	case r.Method == http.MethodPost && isTaggableResourcePath(r.URL.Path) && strings.HasSuffix(r.URL.Path, "/tags"):
		ms.handleAddTag(w, r)
	case r.Method == http.MethodDelete && isTaggableResourcePath(r.URL.Path) && strings.Contains(r.URL.Path, "/tags/"):
		ms.handleDeleteTag(w, r)
	case r.Method == http.MethodGet && r.URL.Path == pathInstances:
		ms.handleGetInstances(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathInstances+"/"):
		ms.handleGetInstance(w, r)
	case r.Method == http.MethodPost && r.URL.Path == pathInstances:
		ms.handleCreateInstance(w, r)
	case r.Method == http.MethodPut && r.URL.Path == pathInstances:
		ms.handleInstanceAction(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/balance":
		ms.handleGetBalance(w, r)
	// SSH Keys - support both /ssh-keys and deprecated /sshkeys paths
	case r.Method == http.MethodGet && (r.URL.Path == pathSSHKeysAlt || r.URL.Path == pathSSHKeys):
		ms.handleGetSSHKeys(w, r)
	case r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, pathSSHKeysAlt+"/") || strings.HasPrefix(r.URL.Path, pathSSHKeys+"/")):
		ms.handleGetSSHKey(w, r)
	case r.Method == http.MethodPost && (r.URL.Path == pathSSHKeysAlt || r.URL.Path == pathSSHKeys):
		ms.handleCreateSSHKey(w, r)
	case r.Method == http.MethodDelete && (strings.HasPrefix(r.URL.Path, pathSSHKeysAlt+"/") || strings.HasPrefix(r.URL.Path, pathSSHKeys+"/")):
		ms.handleDeleteSSHKey(w, r)
	case r.Method == http.MethodDelete && (r.URL.Path == pathSSHKeysAlt || r.URL.Path == pathSSHKeys):
		ms.handleDeleteMultipleSSHKeys(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/locations":
		ms.handleGetLocations(w, r)
	// Private Networks - deepest routes first so /routes and /workloads beat /subnets, which beats the network itself
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.HasSuffix(r.URL.Path, "/workloads"):
		ms.handleGetPrivateNetworkWorkloads(w, r)
	case r.Method == http.MethodPost && r.URL.Path == pathPrivateNetworks:
		ms.handleCreatePrivateNetwork(w, r)
	case r.Method == http.MethodGet && r.URL.Path == pathPrivateNetworks:
		ms.handleGetPrivateNetworks(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.Contains(r.URL.Path, "/routes/"):
		ms.handleDeletePrivateNetworkRoute(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.HasSuffix(r.URL.Path, "/routes"):
		ms.handleCreatePrivateNetworkRoute(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.HasSuffix(r.URL.Path, "/routes"):
		ms.handleGetPrivateNetworkRoutes(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.HasSuffix(r.URL.Path, "/subnets"):
		ms.handleCreatePrivateNetworkSubnet(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.HasSuffix(r.URL.Path, "/subnets"):
		ms.handleGetPrivateNetworkSubnets(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.Contains(r.URL.Path, "/subnets/"):
		ms.handleGetPrivateNetworkSubnet(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.Contains(r.URL.Path, "/subnets/"):
		ms.handleUpdatePrivateNetworkSubnet(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/") && strings.Contains(r.URL.Path, "/subnets/"):
		ms.handleDeletePrivateNetworkSubnet(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/"):
		ms.handleGetPrivateNetwork(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/"):
		ms.handleUpdatePrivateNetwork(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, pathPrivateNetworks+"/"):
		ms.handleDeletePrivateNetwork(w, r)
	case r.Method == http.MethodGet && r.URL.Path == pathScripts:
		ms.handleGetScripts(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathScripts+"/"):
		ms.handleGetScript(w, r)
	case r.Method == http.MethodPost && r.URL.Path == pathScripts:
		ms.handleCreateScript(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, pathScripts+"/"):
		ms.handleDeleteScript(w, r)
	case r.Method == http.MethodDelete && r.URL.Path == pathScripts:
		ms.handleDeleteMultipleScripts(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/volume-types":
		ms.handleGetVolumeTypes(w, r)
	case r.Method == http.MethodGet && r.URL.Path == pathClusters:
		ms.handleGetClusters(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, pathClusters+"/"):
		ms.handleGetCluster(w, r)
	case r.Method == http.MethodPost && r.URL.Path == pathClusters:
		ms.handleCreateCluster(w, r)
	case r.Method == http.MethodPut && r.URL.Path == pathClusters:
		ms.handleClusterAction(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/cluster-types":
		ms.handleGetClusterTypes(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/cluster-availability":
		ms.handleGetClusterAvailabilities(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/cluster-availability/"):
		ms.handleCheckClusterTypeAvailability(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/images/cluster":
		ms.handleGetClusterImages(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/images":
		ms.handleGetImages(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/container-types":
		ms.handleGetContainerTypes(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/instance-types":
		ms.handleGetInstanceTypes(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/instance-types/price-history":
		ms.handleGetPriceHistory(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/instance-types/"):
		ms.handleGetInstanceType(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/instance-availability":
		ms.handleGetInstanceAvailabilities(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/instance-availability/"):
		ms.handleCheckInstanceAvailability(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/long-term/periods/instances":
		ms.handleGetInstancePeriods(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/long-term/periods/clusters":
		ms.handleGetClusterPeriods(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/long-term/periods":
		ms.handleGetPeriods(w, r)
	// Container Deployments
	case r.Method == http.MethodGet && r.URL.Path == "/container-deployments":
		ms.handleGetContainerDeployments(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/container-deployments":
		ms.handleCreateContainerDeployment(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleGetDeploymentStatus(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/scaling") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleGetDeploymentScaling(w, r)
	case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/scaling") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleUpdateDeploymentScaling(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/replicas") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleGetDeploymentReplicas(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/environment-variables") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleGetEnvironmentVariables(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/environment-variables") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleAddEnvironmentVariables(w, r)
	case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/environment-variables") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleUpdateEnvironmentVariables(w, r)
	case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/environment-variables") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleDeleteEnvironmentVariables(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restart") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleDeploymentAction(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pause") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleDeploymentAction(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/resume") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleDeploymentAction(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/purge-queue") && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleDeploymentAction(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleDeleteContainerDeployment(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/container-deployments/") && !strings.HasSuffix(r.URL.Path, "/scaling") && !strings.HasSuffix(r.URL.Path, "/environment-variables"):
		ms.handleUpdateContainerDeployment(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/container-deployments/"):
		ms.handleGetContainerDeploymentByName(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/serverless-compute-resources":
		ms.handleGetServerlessComputeResources(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/secrets":
		ms.handleGetSecrets(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/secrets":
		ms.handleCreateSecret(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/secrets/"):
		ms.handleDeleteSecret(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/file-secrets":
		ms.handleGetFileSecrets(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/file-secrets":
		ms.handleCreateFileSecret(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/file-secrets/"):
		ms.handleDeleteFileSecret(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/container-registry-credentials/"):
		ms.handleDeleteRegistryCredentials(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/container-registry-credentials":
		ms.handleGetRegistryCredentials(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/container-registry-credentials":
		ms.handleCreateRegistryCredentials(w, r)
	// Serverless Jobs
	case r.Method == http.MethodGet && r.URL.Path == "/job-deployments":
		ms.handleGetJobDeployments(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/job-deployments":
		ms.handleCreateJobDeployment(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleUpdateJobDeployment(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/scaling") && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleGetJobDeploymentScaling(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status") && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleGetJobDeploymentStatus(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleDeleteJobDeployment(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/purge-queue") && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleJobDeploymentAction(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pause") && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleJobDeploymentAction(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/resume") && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleJobDeploymentAction(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/job-deployments/"):
		ms.handleGetJobDeploymentByName(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (ms *MockServer) handleAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var grantType, clientID, clientSecret string

	// Check content type and parse accordingly
	contentType := r.Header.Get("Content-Type")
	if strings.Contains(contentType, "application/json") {
		// Parse JSON body
		var tokenReq struct {
			GrantType    string `json:"grant_type"`
			ClientID     string `json:"client_id"`
			ClientSecret string `json:"client_secret"`
		}
		if err := json.NewDecoder(r.Body).Decode(&tokenReq); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_json"})
			return
		}
		grantType = tokenReq.GrantType
		clientID = tokenReq.ClientID
		clientSecret = tokenReq.ClientSecret
	} else {
		// Parse form data
		if err := r.ParseForm(); err != nil { //nolint:gosec // G120: test mock server, not production
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		grantType = r.FormValue("grant_type")       //nolint:gosec // G120: test mock server
		clientID = r.FormValue("client_id")         //nolint:gosec // G120: test mock server
		clientSecret = r.FormValue("client_secret") //nolint:gosec // G120: test mock server
	}

	if grantType == "" || clientID == "" || clientSecret == "" {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_request"})
		return
	}

	// Mock successful authentication
	response := map[string]any{
		"access_token":  "mock_access_token_12345",
		"refresh_token": "mock_refresh_token_67890",
		"token_type":    "Bearer",
		"expires_in":    3600,
		"scope":         "read write",
	}

	writeJSON(w, response)
}

func (ms *MockServer) handleGetInstances(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	ip := mockIPAddress
	scriptID := "script_123"
	osVolumeID := "vol_os_123"

	instances := []Instance{
		{ //nolint:gosec // G101: test fixture, not real credentials
			ID:              "inst_123",
			IP:              &ip,
			Status:          StatusRunning,
			CreatedAt:       time.Now(),
			CPU:             map[string]any{"description": "6 CPU", "number_of_cores": 6},
			GPU:             map[string]any{"description": "1x Tesla V100 16GB", "number_of_gpus": 1},
			GPUMemory:       map[string]any{"description": "16GB GPU RAM", "size_in_gigabytes": 16},
			Memory:          map[string]any{"description": "32GB RAM", "size_in_gigabytes": 32},
			Storage:         map[string]any{"description": "100GB SSD"},
			Hostname:        "test-instance",
			Description:     "Test instance",
			Location:        LocationFIN03,
			PricePerHour:    0.50,
			IsSpot:          false,
			InstanceType:    "1V100.6V",
			Image:           "ubuntu-24.04-cuda-12.8-open-docker",
			OSName:          "Ubuntu 24.04",
			StartupScriptID: &scriptID,
			SSHKeyIDs:       []string{"key_123"},
			OSVolumeID:      &osVolumeID,
			JupyterToken:    "b9e6d8517db3a722ccfb309ca599a35f",
			Contract:        "PAY_AS_YOU_GO",
			Pricing:         "FIXED_PRICE",
			VolumeIDs:       []string{"vol_123", "vol_456"},
		},
	}

	writeJSON(w, instances)
}

func (ms *MockServer) handleGetInstance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Extract instance ID from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	instanceID := parts[2]

	ip := mockIPAddress
	scriptID := "script_123"
	osVolumeID := "vol_os_123"

	instance := Instance{ //nolint:gosec // G101: test fixture, not real credentials
		ID:              instanceID,
		IP:              &ip,
		Status:          StatusRunning,
		CreatedAt:       time.Now(),
		CPU:             map[string]any{"description": "6 CPU", "number_of_cores": 6},
		GPU:             map[string]any{"description": "1x Tesla V100 16GB", "number_of_gpus": 1},
		GPUMemory:       map[string]any{"description": "16GB GPU RAM", "size_in_gigabytes": 16},
		Memory:          map[string]any{"description": "32GB RAM", "size_in_gigabytes": 32},
		Storage:         map[string]any{"description": "100GB SSD"},
		Hostname:        "test-instance",
		Description:     "Test instance",
		Location:        LocationFIN03,
		PricePerHour:    0.50,
		IsSpot:          false,
		InstanceType:    "1V100.6V",
		Image:           "ubuntu-24.04-cuda-12.8-open-docker",
		OSName:          "Ubuntu 24.04",
		StartupScriptID: &scriptID,
		SSHKeyIDs:       []string{"key_123"},
		OSVolumeID:      &osVolumeID,
		JupyterToken:    "b9e6d8517db3a722ccfb309ca599a35f",
		Contract:        "PAY_AS_YOU_GO",
		Pricing:         "FIXED_PRICE",
		VolumeIDs:       []string{"vol_123", "vol_456"},
		Tags:            ms.ResourceTags(pathInstances + "/" + instanceID),
	}

	writeJSON(w, instance)
}

func (ms *MockServer) handleCreateInstance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req CreateInstanceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Use LocationCode if provided, otherwise default
	location := req.LocationCode
	if location == "" {
		location = LocationFIN03
	}

	// Use Contract and Pricing if provided, otherwise use defaults
	contract := req.Contract
	if contract == "" {
		contract = "PAY_AS_YOU_GO"
	}

	pricing := req.Pricing
	if pricing == "" {
		pricing = "FIXED_PRICE"
	}

	// Instances get a public IP unless explicitly created with public_ip "none"
	publicIP := mockIPAddress
	ip := &publicIP
	if req.PublicIP != nil && *req.PublicIP == "none" {
		ip = nil
	}
	osVolumeID := "vol_os_new_123"

	// Echo private networking attachment, if requested
	var privateIP *string
	if req.PrivateIP != nil {
		switch *req.PrivateIP {
		case "auto":
			assigned := "10.0.0.5"
			privateIP = &assigned
		case "none":
		default:
			privateIP = req.PrivateIP
		}
	}

	var networkID, subnetID *string
	if privateIP != nil {
		network := req.Network
		if network == "" {
			network = "pn_default_123"
		}
		networkID = &network

		subnet := req.Subnet
		if subnet == "" {
			subnet = "sn_default_123"
		}
		subnetID = &subnet
	}

	instance := Instance{ //nolint:gosec // G101: test fixture, not real credentials
		ID:               "inst_new_123",
		IP:               ip,
		PrivateIP:        privateIP,
		PrivateNetworkID: networkID,
		SubnetID:         subnetID,
		Status:           StatusPending,
		CreatedAt:        time.Now(),
		CPU:              map[string]any{"description": "6 CPU", "number_of_cores": 6},
		GPU:              map[string]any{"description": "1x Tesla V100 16GB", "number_of_gpus": 1},
		GPUMemory:        map[string]any{"description": "16GB GPU RAM", "size_in_gigabytes": 16},
		Memory:           map[string]any{"description": "32GB RAM", "size_in_gigabytes": 32},
		Storage:          map[string]any{"description": "100GB SSD"},
		Hostname:         req.Hostname,
		Description:      req.Description,
		Location:         location,
		PricePerHour:     0.50,
		IsSpot:           req.IsSpot,
		InstanceType:     req.InstanceType,
		Image:            req.Image,
		OSName:           "Ubuntu 24.04",
		StartupScriptID:  req.StartupScriptID,
		SSHKeyIDs:        req.SSHKeyIDs,
		OSVolumeID:       &osVolumeID,
		JupyterToken:     "b9e6d8517db3a722ccfb309ca599a35f",
		Contract:         contract,
		Pricing:          pricing,
		VolumeIDs:        []string{"vol_new_123"},
	}

	w.WriteHeader(http.StatusCreated)
	writeJSON(w, instance)
}

func (ms *MockServer) handleInstanceAction(w http.ResponseWriter, r *http.Request) {
	var req InstanceActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)

	type actionResult struct {
		Action     string `json:"action"`
		InstanceID string `json:"instanceId"`
		Status     string `json:"status"`
	}

	var results []actionResult
	for _, id := range req.ID {
		results = append(results, actionResult{
			Action:     req.Action,
			InstanceID: id,
			Status:     "success",
		})
	}
	writeJSON(w, results)
}

func (ms *MockServer) handleGetBalance(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	balance := Balance{
		Amount:   100.50,
		Currency: "USD",
	}

	writeJSON(w, balance)
}

func (ms *MockServer) handleGetSSHKeys(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	keys := []SSHKey{
		{
			ID:          "key_123",
			Name:        "Test Key",
			PublicKey:   "ssh-rsa AAAAB3NzaC1yc2E...",
			Fingerprint: "SHA256:abc123...",
			CreatedAt:   time.Now(),
		},
	}

	writeJSON(w, keys)
}

func (ms *MockServer) handleGetLocations(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	autoSubnet := "10.99.0.0/20"
	locations := []Location{
		{
			Code:                      LocationFIN03,
			Name:                      "Finland 03",
			Country:                   "Finland",
			CountryCode:               "FI",
			Available:                 true,
			IsPrivateNetworksEnabled:  true,
			PrivateNetworkAutoSubnet:  &autoSubnet,
			IsLegacyNetworkingEnabled: true,
		},
	}

	writeJSON(w, locations)
}

// mockPrivateNetworkFixture returns the default network fixture with id applied
func mockPrivateNetworkFixture(id string) PrivateNetwork {
	return PrivateNetwork{
		ID:              id,
		Name:            "prod-net",
		Mode:            "custom",
		IsDefault:       true,
		CreatedByUserID: "7dfc2631-0158-4f74-93f6-6b46dcb90fef",
		CreatedAt:       time.Now(),
	}
}

func mockSubnetFixture(id, locationCode string) Subnet {
	return Subnet{
		ID: id,
		Location: Location{
			Code: locationCode, Name: "Finland 1", CountryCode: "FI",
			IsPrivateNetworksEnabled: true,
		},
		Name:            "workers",
		CIDR:            "10.0.0.0/24",
		IsDefault:       true,
		UsedIPCount:     3,
		TotalIPCount:    254,
		CreatedByUserID: "7dfc2631-0158-4f74-93f6-6b46dcb90fef",
		CreatedAt:       time.Now(),
	}
}

func (ms *MockServer) handleCreatePrivateNetwork(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req CreatePrivateNetworkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	network := mockPrivateNetworkFixture("pn_new_123")
	network.Name = req.Name
	if req.Mode != "" {
		network.Mode = req.Mode
	}
	network.IsDefault = req.IsDefault

	w.WriteHeader(http.StatusCreated)
	writeJSON(w, network)
}

func (ms *MockServer) handleGetPrivateNetworks(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeJSON(w, []PrivateNetwork{mockPrivateNetworkFixture("pn_123")})
}

func (ms *MockServer) handleGetPrivateNetwork(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}

	writeJSON(w, mockPrivateNetworkFixture(parts[2]))
}

func (ms *MockServer) handleUpdatePrivateNetwork(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}

	var req UpdatePrivateNetworkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	network := mockPrivateNetworkFixture(parts[2])
	if req.Name != nil {
		network.Name = *req.Name
	}
	if req.IsDefault != nil {
		network.IsDefault = *req.IsDefault
	}

	writeJSON(w, network)
}

func (ms *MockServer) handleDeletePrivateNetwork(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleCreatePrivateNetworkSubnet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req CreateSubnetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.LocationCode == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	networkID := networkIDFromPath(r.URL.Path)

	ms.mu.Lock()
	defer ms.mu.Unlock()

	subnets := ms.subnets[networkID]
	ms.subnetSeq++
	subnet := mockSubnetFixture(fmt.Sprintf("sn_new_%d", ms.subnetSeq), req.LocationCode)
	subnet.Name = req.Name
	subnet.CIDR = req.CIDR
	// The API's rule: without is_default, the subnet becomes the default only
	// when the network has no default subnet in that location
	if req.IsDefault != nil {
		subnet.IsDefault = *req.IsDefault
	} else {
		subnet.IsDefault = !hasDefaultSubnet(subnets, req.LocationCode)
	}
	if subnet.IsDefault {
		clearDefaultSubnet(subnets, req.LocationCode)
	}
	ms.subnets[networkID] = append(subnets, subnet)

	w.WriteHeader(http.StatusCreated)
	writeJSON(w, subnet)
}

func (ms *MockServer) handleGetPrivateNetworkSubnets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	ms.mu.RLock()
	defer ms.mu.RUnlock()

	if subnets, stored := ms.subnets[networkIDFromPath(r.URL.Path)]; stored {
		writeJSON(w, append([]Subnet{}, subnets...))
		return
	}
	writeJSON(w, []Subnet{mockSubnetFixture("sn_123", "FIN-01")})
}

func (ms *MockServer) handleGetPrivateNetworkSubnet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	ms.mu.RLock()
	defer ms.mu.RUnlock()

	subnetID, locationCode := subnetLocation(r.URL.Path)
	if subnets, stored := ms.subnets[networkIDFromPath(r.URL.Path)]; stored {
		i := subnetIndex(subnets, subnetID)
		if i < 0 {
			writeSubnetNotFound(w)
			return
		}
		writeJSON(w, subnets[i])
		return
	}
	writeJSON(w, mockSubnetFixture(subnetID, locationCode))
}

func (ms *MockServer) handleUpdatePrivateNetworkSubnet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req UpdateSubnetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	ms.mu.Lock()
	defer ms.mu.Unlock()

	subnetID, locationCode := subnetLocation(r.URL.Path)
	subnets, stored := ms.subnets[networkIDFromPath(r.URL.Path)]
	if !stored {
		subnet := mockSubnetFixture(subnetID, locationCode)
		if req.Name != nil {
			subnet.Name = *req.Name
		}
		if req.IsDefault != nil {
			subnet.IsDefault = *req.IsDefault
		}
		writeJSON(w, subnet)
		return
	}

	i := subnetIndex(subnets, subnetID)
	if i < 0 {
		writeSubnetNotFound(w)
		return
	}
	if req.Name != nil {
		subnets[i].Name = *req.Name
	}
	if req.IsDefault != nil {
		if *req.IsDefault {
			clearDefaultSubnet(subnets, subnets[i].Location.Code)
		}
		subnets[i].IsDefault = *req.IsDefault
	}

	writeJSON(w, subnets[i])
}

// handleDeletePrivateNetworkSubnet removes a stored subnet. Like the API, it
// does not move the default to another subnet.
func (ms *MockServer) handleDeletePrivateNetworkSubnet(w http.ResponseWriter, r *http.Request) {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	networkID := networkIDFromPath(r.URL.Path)
	subnets, stored := ms.subnets[networkID]
	if !stored {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	subnetID, _ := subnetLocation(r.URL.Path)
	i := subnetIndex(subnets, subnetID)
	if i < 0 {
		w.Header().Set("Content-Type", "application/json")
		writeSubnetNotFound(w)
		return
	}
	// Keep the (possibly empty) entry so the network stays served from the store
	ms.subnets[networkID] = append(subnets[:i:i], subnets[i+1:]...)
	w.WriteHeader(http.StatusNoContent)
}

// networkIDFromPath returns {id} from /private-networks/{id}[/...]
func networkIDFromPath(path string) string {
	parts := strings.Split(path, "/")
	if len(parts) > 2 {
		return parts[2]
	}
	return ""
}

func subnetIndex(subnets []Subnet, subnetID string) int {
	for i := range subnets {
		if subnets[i].ID == subnetID {
			return i
		}
	}
	return -1
}

func hasDefaultSubnet(subnets []Subnet, locationCode string) bool {
	for i := range subnets {
		if subnets[i].IsDefault && subnets[i].Location.Code == locationCode {
			return true
		}
	}
	return false
}

func clearDefaultSubnet(subnets []Subnet, locationCode string) {
	for i := range subnets {
		if subnets[i].Location.Code == locationCode {
			subnets[i].IsDefault = false
		}
	}
}

func writeSubnetNotFound(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNotFound)
	writeJSON(w, map[string]string{"code": "not_found", "message": "Subnet not found"})
}

func (ms *MockServer) handleCreatePrivateNetworkRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req CreateRouteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	subnetID, locationCode := subnetLocation(r.URL.Path)
	publicIP := mockIPAddress
	route := Route{
		ID:       "rt_new_123",
		SubnetID: subnetID,
		Location: Location{
			Code: locationCode, Name: "Finland 1", CountryCode: "FI",
			IsPrivateNetworksEnabled: true,
		},
		Instance: &AttachedInstance{
			ID:        req.InstanceID,
			Hostname:  "hazy-star-swims-fin-01",
			PrivateIP: "10.0.0.5",
			PublicIP:  &publicIP,
			Status:    StatusRunning,
		},
		Destination:     req.Destination,
		CreatedByUserID: "7dfc2631-0158-4f74-93f6-6b46dcb90fef",
		CreatedAt:       time.Now(),
	}

	writeJSON(w, route)
}

func (ms *MockServer) handleGetPrivateNetworkRoutes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	subnetID, locationCode := subnetLocation(r.URL.Path)
	publicIP := mockIPAddress
	routes := []Route{
		{
			ID:       "rt_123",
			SubnetID: subnetID,
			Location: Location{
				Code: locationCode, Name: "Finland 1", CountryCode: "FI",
				IsPrivateNetworksEnabled: true,
			},
			Instance: &AttachedInstance{
				ID:        "inst_route_123",
				Hostname:  "hazy-star-swims-fin-01",
				PrivateIP: "10.0.0.5",
				PublicIP:  &publicIP,
				Status:    StatusRunning,
			},
			Destination:     "0.0.0.0/0",
			CreatedByUserID: "7dfc2631-0158-4f74-93f6-6b46dcb90fef",
			CreatedAt:       time.Now(),
		},
	}

	writeJSON(w, routes)
}

func (ms *MockServer) handleDeletePrivateNetworkRoute(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// handleGetPrivateNetworkWorkloads serves both /private-networks/{id}/workloads
// and /private-networks/{id}/subnets/{subnetId}/workloads. Network "pn_empty"
// returns an empty list and "pn_missing" a 404.
func (ms *MockServer) handleGetPrivateNetworkWorkloads(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	parts := strings.Split(r.URL.Path, "/")
	networkID := ""
	if len(parts) > 2 {
		networkID = parts[2]
	}
	switch networkID {
	case "pn_missing":
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]string{"code": "not_found", "message": "Private network not found"})
		return
	case "pn_empty":
		writeJSON(w, []PrivateNetworkWorkload{})
		return
	}

	subnetID := "sn_123"
	if strings.Contains(r.URL.Path, "/subnets/") {
		subnetID, _ = subnetLocation(r.URL.Path)
	}

	location := Location{Code: "FIN-01", Name: "Finland 1", CountryCode: "FI", IsPrivateNetworksEnabled: true}
	publicIP := mockIPAddress
	userID := "7dfc2631-0158-4f74-93f6-6b46dcb90fef"
	clusterModel := "B200"
	cpuModel := "AMD EPYC 9654"

	writeJSON(w, []PrivateNetworkWorkload{
		{
			ID:       "inst_wl_full",
			SubnetID: subnetID,
			Location: location,
			Hostname: "hazy-star-swims-fin-01",
			Status:   StatusRunning,
			Model: PrivateNetworkWorkloadModel{
				Code: "B200", Name: "NVIDIA B200", Category: "gpu",
				Manufacturer: "NVIDIA", ClusterModelCode: &clusterModel,
			},
			Template: PrivateNetworkWorkloadTemplate{
				InstanceType: "1B200.30V", CPUCores: 30, CPUModel: &cpuModel,
				GPUNumber: 1, GPUVRAMGB: 180, RAMGB: 184,
			},
			PrivateIP:       "10.0.0.5",
			PublicIP:        &publicIP,
			CreatedAt:       time.Now(),
			CreatedByUserID: &userID,
		},
		{
			ID:       "inst_wl_nulls",
			SubnetID: subnetID,
			Location: location,
			Hostname: "quiet-moon-rests-fin-01",
			Status:   "provisioning",
			Model: PrivateNetworkWorkloadModel{
				Code: "CPU", Name: "CPU Node", Category: "cpu", Manufacturer: "AMD",
			},
			Template: PrivateNetworkWorkloadTemplate{
				InstanceType: "CPU.4V.16G", CPUCores: 4, RAMGB: 16,
			},
			PrivateIP: "10.0.0.6",
			CreatedAt: time.Now(),
		},
	})
}

// subnetLocation extracts the subnet ID and derives a location code hint from
// /private-networks/{id}/subnets/{subnetId}[/...] paths
func subnetLocation(path string) (subnetID, locationCode string) {
	parts := strings.Split(path, "/")
	if len(parts) > 4 {
		subnetID = parts[4]
	}
	return subnetID, "FIN-01"
}

func (ms *MockServer) handleGetSSHKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Extract SSH key ID from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}

	keyID := parts[2]

	ms.mu.RLock()
	key, exists := ms.sshKeys[keyID]
	ms.mu.RUnlock()

	if !exists {
		// Return a default SSH key for unknown IDs
		// For key_new_123, return data that matches the SSH key creation test
		if keyID == "key_new_123" {
			key = SSHKey{
				ID:          keyID,
				Name:        "My New Key",
				PublicKey:   "ssh-rsa AAAAB3NzaC1yc2EAAAADAQAB...",
				Fingerprint: "SHA256:generated...",
				CreatedAt:   time.Now(),
			}
		} else {
			key = SSHKey{
				ID:          keyID,
				Name:        "Mock SSH Key",
				PublicKey:   "ssh-rsa AAAAB3NzaC1yc2E...",
				Fingerprint: "SHA256:mock...",
				CreatedAt:   time.Now(),
			}
		}
	}

	// Return as an array (to match the real API)
	writeJSON(w, []SSHKey{key})
}

func (ms *MockServer) handleCreateSSHKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")

	// Parse the request to get SSH key data
	var req struct {
		Name      string `json:"name"`
		PublicKey string `json:"key"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Generate ID and store the key
	keyID := "key_new_123"
	key := SSHKey{
		ID:          keyID,
		Name:        req.Name,
		PublicKey:   req.PublicKey,
		Fingerprint: "SHA256:generated...",
		CreatedAt:   time.Now(),
	}

	ms.mu.Lock()
	ms.sshKeys[keyID] = key
	ms.mu.Unlock()

	// Return just the ID as plain text (to match the real API)
	w.WriteHeader(http.StatusCreated)
	writeBytes(w, []byte(keyID))
}

func (ms *MockServer) handleDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	// Extract SSH key ID from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}

	keyID := parts[2]

	ms.mu.Lock()
	delete(ms.sshKeys, keyID)
	ms.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleDeleteMultipleSSHKeys(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Keys []string `json:"keys"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	ms.mu.Lock()
	for _, keyID := range req.Keys {
		delete(ms.sshKeys, keyID)
	}
	ms.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleGetScripts(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	scripts := []StartupScript{
		{
			ID:        "script_123",
			Name:      "Test Script",
			Script:    "#!/bin/bash\necho 'Hello World'",
			CreatedAt: time.Now(),
		},
	}

	writeJSON(w, scripts)
}

func (ms *MockServer) handleGetScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Extract script ID from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}

	scriptID := parts[2]

	ms.mu.RLock()
	script, exists := ms.scripts[scriptID]
	ms.mu.RUnlock()

	if !exists {
		// Return a default script for unknown IDs
		script = StartupScript{
			ID:        scriptID,
			Name:      "Mock Script",
			Script:    "#!/bin/bash\necho 'Hello World'",
			CreatedAt: time.Now(),
		}
	}

	// Return as an array (to match the real API behavior)
	writeJSON(w, []StartupScript{script})
}

func (ms *MockServer) handleCreateScript(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		Script string `json:"script"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Generate ID and store the script
	scriptID := "script_new_123"
	script := StartupScript{
		ID:        scriptID,
		Name:      req.Name,
		Script:    req.Script,
		CreatedAt: time.Now(),
	}

	ms.mu.Lock()
	ms.scripts[scriptID] = script
	ms.mu.Unlock()

	// Return plain text ID (matching real API behavior)
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusCreated)
	writeBytes(w, []byte(scriptID))
}

func (ms *MockServer) handleDeleteScript(w http.ResponseWriter, r *http.Request) {
	// Extract script ID from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}

	scriptID := parts[2]

	ms.mu.Lock()
	delete(ms.scripts, scriptID)
	ms.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleDeleteMultipleScripts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scripts []string `json:"scripts"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	ms.mu.Lock()
	for _, scriptID := range req.Scripts {
		delete(ms.scripts, scriptID)
	}
	ms.mu.Unlock()

	w.WriteHeader(http.StatusOK)
}

func (ms *MockServer) handleGetVolumeTypes(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	volumeTypes := []VolumeType{
		{
			Type: "NVMe",
			Price: VolumeTypePrice{
				PricePerMonthPerGB: 0.12,
				CPSPerGB:           4.5662100456621005e-8,
				Currency:           "usd",
			},
			IsSharedFS:           false,
			BurstBandwidth:       2000,
			ContinuousBandwidth:  1000,
			InternalNetworkSpeed: 10,
			IOPS:                 "up to 50000",
		},
		{
			Type: "NVMe_Shared",
			Price: VolumeTypePrice{
				PricePerMonthPerGB: 0.15,
				CPSPerGB:           5.707762557077625e-8,
				Currency:           "usd",
			},
			IsSharedFS:           true,
			BurstBandwidth:       3000,
			ContinuousBandwidth:  1500,
			InternalNetworkSpeed: 25,
			IOPS:                 "up to 100000",
		},
		{
			Type: "HDD",
			Price: VolumeTypePrice{
				PricePerMonthPerGB: 0.05,
				CPSPerGB:           1.902587519025875e-8,
				Currency:           "usd",
			},
			IsSharedFS:           false,
			BurstBandwidth:       500,
			ContinuousBandwidth:  250,
			InternalNetworkSpeed: 1,
			IOPS:                 "up to 5000",
		},
	}

	writeJSON(w, volumeTypes)
}

func (ms *MockServer) handleGetClusters(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	clusters := []Cluster{
		{
			ID:           "cluster_123",
			ClusterType:  "8V100.48V",
			Image:        "ubuntu-22.04-cuda-12.0",
			OSName:       "Ubuntu 22.04",
			PricePerHour: 2.50,
			Hostname:     "test-cluster",
			Description:  "Test cluster",
			Status:       StatusRunning,
			CreatedAt:    time.Now(),
			SSHKeyIDs:    []string{"key_123"},
			CPU:          map[string]any{"description": "48 CPU", "number_of_cores": 48},
			GPU:          map[string]any{"description": "8x Tesla V100 16GB", "number_of_gpus": 8},
			Memory:       map[string]any{"description": "256GB RAM", "size_in_gigabytes": 256},
			GPUMemory:    map[string]any{"description": "128GB GPU RAM", "size_in_gigabytes": 128},
			Location:     LocationFIN03,
			Contract:     "PAY_AS_YOU_GO",
		},
	}

	writeJSON(w, clusters)
}

func (ms *MockServer) handleGetCluster(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	clusterID := parts[2]

	cluster := Cluster{
		ID:           clusterID,
		ClusterType:  "8V100.48V",
		Image:        "ubuntu-22.04-cuda-12.0",
		OSName:       "Ubuntu 22.04",
		PricePerHour: 2.50,
		Hostname:     "test-cluster",
		Description:  "Test cluster",
		Status:       StatusRunning,
		CreatedAt:    time.Now(),
		SSHKeyIDs:    []string{"key_123"},
		CPU:          map[string]any{"description": "48 CPU", "number_of_cores": 48},
		GPU:          map[string]any{"description": "8x Tesla V100 16GB", "number_of_gpus": 8},
		Memory:       map[string]any{"description": "256GB RAM", "size_in_gigabytes": 256},
		GPUMemory:    map[string]any{"description": "128GB GPU RAM", "size_in_gigabytes": 128},
		Location:     LocationFIN03,
		Contract:     "PAY_AS_YOU_GO",
		Tags:         ms.ResourceTags(pathClusters + "/" + clusterID),
	}

	writeJSON(w, cluster)
}

func (ms *MockServer) handleCreateCluster(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req CreateClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Return JSON with cluster ID
	response := map[string]string{
		"id": "cluster_new_123",
	}

	w.WriteHeader(http.StatusCreated)
	writeJSON(w, response)
}

func (ms *MockServer) handleClusterAction(w http.ResponseWriter, r *http.Request) {
	var req ClusterActionsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Return 202 Accepted with empty body
	w.WriteHeader(http.StatusAccepted)
}

func (ms *MockServer) handleGetClusterTypes(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	clusterTypes := []ClusterType{
		{
			ID:           "cluster_type_1",
			Model:        "V100 Cluster",
			Name:         "8x NVIDIA Tesla V100 16GB",
			ClusterType:  "8V100.48V",
			CPU:          map[string]any{"description": "48 CPU", "number_of_cores": 48},
			GPU:          map[string]any{"description": "8x Tesla V100 16GB", "number_of_gpus": 8},
			GPUMemory:    map[string]any{"description": "128GB GPU RAM", "size_in_gigabytes": 128},
			Memory:       map[string]any{"description": "256GB RAM", "size_in_gigabytes": 256},
			PricePerHour: 2.50,
			Currency:     "usd",
			Manufacturer: "NVIDIA",
			NodeDetails: []any{
				map[string]any{"GPU VRAM": "128 GB"},
				map[string]any{"CPU": "48 cores"},
				map[string]any{"InfiniBand": "100 Gbit/s"},
			},
			SupportedOS: []string{"ubuntu-22.04-cuda-12.0", "ubuntu-20.04-cuda-11.8"},
		},
	}

	writeJSON(w, clusterTypes)
}

func (ms *MockServer) handleGetClusterAvailabilities(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	availabilities := []ClusterAvailability{
		{
			LocationCode:   LocationFIN03,
			Availabilities: []string{"8V100.48V", "16H200", "32H200"},
		},
	}

	writeJSON(w, availabilities)
}

func (ms *MockServer) handleCheckClusterTypeAvailability(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Extract cluster type from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Return true for availability
	writeJSON(w, true)
}

func (ms *MockServer) handleGetClusterImages(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	images := []ClusterImage{
		{
			ID:        "image_cluster_1",
			ImageType: "ubuntu-22.04-cuda-12.0-cluster",
			Name:      "Ubuntu 22.04 with CUDA 12.0",
			IsDefault: true,
			Details:   []string{"Ubuntu 22.04", "CUDA 12.0"},
			Category:  "ubuntu",
			IsCluster: true,
		},
		{
			ID:        "image_cluster_2",
			ImageType: "ubuntu-20.04-cuda-11.8-cluster",
			Name:      "Ubuntu 20.04 with CUDA 11.8",
			IsDefault: false,
			Details:   []string{"Ubuntu 20.04", "CUDA 11.8"},
			Category:  "ubuntu",
			IsCluster: true,
		},
	}

	writeJSON(w, images)
}

func (ms *MockServer) handleGetContainerTypes(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	containerTypes := []ContainerType{
		{
			ID:                  "container_type_1",
			Model:               "A100",
			Name:                "1x NVIDIA A100 80GB",
			InstanceType:        "1A100.80G",
			CPU:                 map[string]any{"description": "16 vCPU", "number_of_cores": 16},
			GPU:                 map[string]any{"description": "1x NVIDIA A100 80GB", "number_of_gpus": 1},
			GPUMemory:           map[string]any{"description": "80GB GPU RAM", "size_in_gigabytes": 80},
			Memory:              map[string]any{"description": "64GB RAM", "size_in_gigabytes": 64},
			ServerlessPrice:     0.00123,
			ServerlessSpotPrice: 0.00098,
			Currency:            "usd",
			Manufacturer:        "NVIDIA",
		},
		{
			ID:                  "container_type_2",
			Model:               "V100",
			Name:                "1x NVIDIA V100 16GB",
			InstanceType:        "1V100.16G",
			CPU:                 map[string]any{"description": "8 vCPU", "number_of_cores": 8},
			GPU:                 map[string]any{"description": "1x NVIDIA V100 16GB", "number_of_gpus": 1},
			GPUMemory:           map[string]any{"description": "16GB GPU RAM", "size_in_gigabytes": 16},
			Memory:              map[string]any{"description": "32GB RAM", "size_in_gigabytes": 32},
			ServerlessPrice:     0.00089,
			ServerlessSpotPrice: 0.00067,
			Currency:            "usd",
			Manufacturer:        "NVIDIA",
		},
	}

	writeJSON(w, containerTypes)
}

func (ms *MockServer) handleGetImages(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	images := []Image{
		{
			ID:        "image_1",
			ImageType: "ubuntu-22.04-cuda-12.0",
			Name:      "Ubuntu 22.04 with CUDA 12.0",
			IsDefault: true,
			IsCluster: false,
			Details:   []string{"Ubuntu 22.04 LTS", "CUDA 12.0", "Python 3.10"},
			Category:  "gpu",
		},
		{
			ID:        "image_2",
			ImageType: "pytorch-2.0",
			Name:      "PyTorch 2.0",
			IsDefault: false,
			IsCluster: false,
			Details:   []string{"PyTorch 2.0", "CUDA 11.8", "Python 3.10"},
			Category:  "ml",
		},
	}

	writeJSON(w, images)
}

func (ms *MockServer) handleGetInstanceTypes(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	instanceTypes := []InstanceTypeInfo{
		{
			ID:              "instance_type_1",
			InstanceType:    "1H100.80S.22V",
			Model:           "H100",
			Name:            "1x NVIDIA H100 80GB SXM",
			CPU:             map[string]any{"description": "22 vCPU", "number_of_cores": 22},
			GPU:             map[string]any{"description": "1x NVIDIA H100 80GB SXM", "number_of_gpus": 1},
			GPUMemory:       map[string]any{"description": "80GB GPU RAM", "size_in_gigabytes": 80},
			Memory:          map[string]any{"description": "128GB RAM", "size_in_gigabytes": 128},
			PricePerHour:    3.17,
			SpotPrice:       2.54,
			DynamicPrice:    2.85,
			MaxDynamicPrice: 3.50,
			Storage:         map[string]any{"description": "1TB NVMe SSD"},
			Currency:        "usd",
			Manufacturer:    "NVIDIA",
			BestFor:         []string{"Large Language Models", "AI Training", "High-Performance Computing"},
			Description:     "High-performance GPU instance with NVIDIA H100 80GB SXM",
		},
		{
			ID:              "instance_type_2",
			InstanceType:    "1V100.6V",
			Model:           "V100",
			Name:            "1x NVIDIA V100 16GB",
			CPU:             map[string]any{"description": "6 vCPU", "number_of_cores": 6},
			GPU:             map[string]any{"description": "1x NVIDIA V100 16GB", "number_of_gpus": 1},
			GPUMemory:       map[string]any{"description": "16GB GPU RAM", "size_in_gigabytes": 16},
			Memory:          map[string]any{"description": "48GB RAM", "size_in_gigabytes": 48},
			PricePerHour:    0.89,
			SpotPrice:       0.67,
			DynamicPrice:    0.78,
			MaxDynamicPrice: 0.95,
			Storage:         map[string]any{"description": "500GB NVMe SSD"},
			Currency:        "usd",
			Manufacturer:    "NVIDIA",
			BestFor:         []string{"Deep Learning", "Machine Learning", "Data Science"},
			Description:     "GPU instance with NVIDIA V100 16GB",
		},
	}

	writeJSON(w, instanceTypes)
}

func (ms *MockServer) handleGetInstanceType(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Extract instance type from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	instanceType := parts[2]

	// Return appropriate instance type based on request
	var response InstanceTypeInfo

	if strings.Contains(instanceType, "H100") {
		response = InstanceTypeInfo{
			ID:              "instance_type_1",
			InstanceType:    instanceType,
			Model:           "H100",
			Name:            "1x NVIDIA H100 80GB SXM",
			CPU:             map[string]any{"description": "22 vCPU", "number_of_cores": 22},
			GPU:             map[string]any{"description": "1x NVIDIA H100 80GB SXM", "number_of_gpus": 1},
			GPUMemory:       map[string]any{"description": "80GB GPU RAM", "size_in_gigabytes": 80},
			Memory:          map[string]any{"description": "128GB RAM", "size_in_gigabytes": 128},
			PricePerHour:    3.17,
			SpotPrice:       2.54,
			DynamicPrice:    2.85,
			MaxDynamicPrice: 3.50,
			Storage:         map[string]any{"description": "1TB NVMe SSD"},
			Currency:        "usd",
			Manufacturer:    "NVIDIA",
			BestFor:         []string{"Large Language Models", "AI Training", "High-Performance Computing"},
			Description:     "High-performance GPU instance with NVIDIA H100 80GB SXM",
		}
	} else if strings.Contains(instanceType, "V100") {
		response = InstanceTypeInfo{
			ID:              "instance_type_2",
			InstanceType:    instanceType,
			Model:           "V100",
			Name:            "1x NVIDIA V100 16GB",
			CPU:             map[string]any{"description": "6 vCPU", "number_of_cores": 6},
			GPU:             map[string]any{"description": "1x NVIDIA V100 16GB", "number_of_gpus": 1},
			GPUMemory:       map[string]any{"description": "16GB GPU RAM", "size_in_gigabytes": 16},
			Memory:          map[string]any{"description": "48GB RAM", "size_in_gigabytes": 48},
			PricePerHour:    0.89,
			SpotPrice:       0.67,
			DynamicPrice:    0.78,
			MaxDynamicPrice: 0.95,
			Storage:         map[string]any{"description": "500GB NVMe SSD"},
			Currency:        "usd",
			Manufacturer:    "NVIDIA",
			BestFor:         []string{"Deep Learning", "Machine Learning", "Data Science"},
			Description:     "GPU instance with NVIDIA V100 16GB",
		}
	} else {
		// Default response for unknown types
		response = InstanceTypeInfo{
			ID:              "instance_type_unknown",
			InstanceType:    instanceType,
			Model:           "Generic",
			Name:            "Generic Instance Type",
			CPU:             map[string]any{"description": "4 vCPU", "number_of_cores": 4},
			GPU:             map[string]any{"description": "1x Generic GPU", "number_of_gpus": 1},
			GPUMemory:       map[string]any{"description": "8GB GPU RAM", "size_in_gigabytes": 8},
			Memory:          map[string]any{"description": "32GB RAM", "size_in_gigabytes": 32},
			PricePerHour:    0.50,
			SpotPrice:       0.40,
			DynamicPrice:    0.45,
			MaxDynamicPrice: 0.55,
			Storage:         map[string]any{"description": "250GB NVMe SSD"},
			Currency:        "usd",
			Manufacturer:    "Generic",
			BestFor:         []string{"General Purpose"},
			Description:     "Generic instance type",
		}
	}

	writeJSON(w, response)
}

func (ms *MockServer) handleGetInstanceAvailabilities(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	availabilities := []LocationAvailability{
		{
			LocationCode:   LocationFIN03,
			Availabilities: []string{"1V100.6V", "8V100.48V"},
		},
		{
			LocationCode:   "NOR-01",
			Availabilities: []string{"8V100.48V"},
		},
	}

	writeJSON(w, availabilities)
}

func (ms *MockServer) handleCheckInstanceAvailability(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Extract instance type from path
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	instanceType := parts[2]

	// Mock: H100 and V100 types are available
	available := strings.Contains(instanceType, "H100") || strings.Contains(instanceType, "V100")

	writeJSON(w, available)
}

func (ms *MockServer) handleGetPriceHistory(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Mock price history data for the last 30 days
	now := time.Now()
	h100Records := make([]PriceHistoryRecord, 30)
	v100Records := make([]PriceHistoryRecord, 30)

	for i := range 30 {
		date := now.AddDate(0, 0, -i).Format(time.RFC3339)

		h100Records[i] = PriceHistoryRecord{
			Date:                date,
			FixedPricePerHour:   3.17,
			DynamicPricePerHour: 3.17 + float64(i%10)*0.05, // Varies between 3.17-3.62
			Currency:            "usd",
		}

		v100Records[i] = PriceHistoryRecord{
			Date:                date,
			FixedPricePerHour:   0.89,
			DynamicPricePerHour: 0.89 + float64(i%8)*0.03, // Varies between 0.89-1.10
			Currency:            "usd",
		}
	}

	priceHistory := map[string][]PriceHistoryRecord{
		"1H100.80S.22V": h100Records,
		"1V100.6V":      v100Records,
	}

	writeJSON(w, priceHistory)
}

func (ms *MockServer) handleGetInstancePeriods(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	periods := []LongTermPeriod{
		{
			Code:               "3_MONTHS",
			Name:               "3 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          3,
			DiscountPercentage: 5.0,
		},
		{
			Code:               "6_MONTHS",
			Name:               "6 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          6,
			DiscountPercentage: 10.0,
		},
		{
			Code:               "12_MONTHS",
			Name:               "12 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          12,
			DiscountPercentage: 15.0,
		},
	}

	writeJSON(w, periods)
}

func (ms *MockServer) handleGetPeriods(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	periods := []LongTermPeriod{
		{
			Code:               "1_MONTH",
			Name:               "1 Month",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          1,
			DiscountPercentage: 0.0,
		},
		{
			Code:               "3_MONTHS",
			Name:               "3 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          3,
			DiscountPercentage: 5.0,
		},
		{
			Code:               "6_MONTHS",
			Name:               "6 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          6,
			DiscountPercentage: 10.0,
		},
		{
			Code:               "12_MONTHS",
			Name:               "12 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          12,
			DiscountPercentage: 15.0,
		},
	}

	writeJSON(w, periods)
}

func (ms *MockServer) handleGetClusterPeriods(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	periods := []LongTermPeriod{
		{
			Code:               "6_MONTHS",
			Name:               "6 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          6,
			DiscountPercentage: 12.0,
		},
		{
			Code:               "12_MONTHS",
			Name:               "12 Months",
			IsEnabled:          true,
			UnitName:           "month",
			UnitValue:          12,
			DiscountPercentage: 20.0,
		},
	}

	writeJSON(w, periods)
}

// Container Deployments Handlers

func (ms *MockServer) handleGetContainerDeployments(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Return raw JSON matching the actual API response structure
	response := `[
		{
			"name": "flux",
			"containers": [
				{
					"exposed_port": 8080,
					"healthcheck": {
						"enabled": true,
						"port": 8081,
						"path": "/health"
					},
					"entrypoint_overrides": {
						"enabled": true,
						"entrypoint": ["python3", "main.py"],
						"cmd": ["--port", "8080"]
					},
					"env": [
						{
							"name": "MY_ENV_VAR",
							"value_or_reference_to_secret": "my-value",
							"type": "plain"
						}
					],
					"volume_mounts": [
						{
							"type": "scratch",
							"mount_path": "/data"
						}
					],
					"image": {
						"image": "registry-1.docker.io/chentex/random-logger:v1.0.1",
						"last_updated_at": "2025-11-26T16:37:51.230Z"
					},
					"name": "random-logger-0"
				}
			],
			"endpoint_base_url": "https://containers.datacrunch.io/flux",
			"created_at": "2021-08-31T12:00:00.000Z",
			"compute": {
				"name": "H100",
				"size": 1
			},
			"container_registry_settings": {
				"is_private": true,
				"credentials": {
					"name": "dockerhub-credentials"
				}
			},
			"is_spot": false
		}
	]`

	writeBytes(w, []byte(response))
}

func (ms *MockServer) handleCreateContainerDeployment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)

	var req map[string]any
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		req = map[string]any{}
	}

	isInferno := false
	if v, ok := req["is_inferno"].(bool); ok {
		isInferno = v
	}

	response := map[string]any{
		"name": "new-deployment",
		"containers": []map[string]any{
			{
				"exposed_port": 80,
				"image": map[string]any{
					"image":           "nginx:latest",
					"last_updated_at": "2024-01-01T00:00:00.000Z",
				},
				"name": "nginx-0",
			},
		},
		"endpoint_base_url": "https://containers.datacrunch.io/new-deployment",
		"created_at":        "2024-01-01T00:00:00.000Z",
		"compute": map[string]any{
			"name": "RTX 4500 Ada",
			"size": 1,
		},
		"container_registry_settings": map[string]any{
			"is_private": false,
		},
		"is_spot":    false,
		"is_inferno": isInferno,
	}

	writeJSON(w, response)
}

func (ms *MockServer) handleGetContainerDeploymentByName(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	response := `{
		"name": "test-deployment",
		"containers": [
			{
				"exposed_port": 8080,
				"image": {
					"image": "nginx:1.25.3",
					"last_updated_at": "2024-01-01T00:00:00.000Z"
				},
				"name": "nginx-0",
				"env": [],
				"volume_mounts": []
			}
		],
		"endpoint_base_url": "https://containers.datacrunch.io/test-deployment",
		"created_at": "2024-01-01T00:00:00.000Z",
		"compute": {
			"name": "H100",
			"size": 1
		},
		"container_registry_settings": {
			"is_private": false
		},
		"is_spot": false
	}`

	writeBytes(w, []byte(response))
}

func (ms *MockServer) handleDeleteContainerDeployment(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleGetDeploymentStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(`{"status": "healthy"}`))
}

func (ms *MockServer) handleDeploymentAction(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(`{}`))
}

func (ms *MockServer) handleGetDeploymentReplicas(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(`{"list": [{"id": "replica-1", "status": "running", "started_at": "2024-01-01T00:00:00.000Z", "image": "docker.io/library/nginx:1.21", "image_name": "nginx", "image_tag": "1.21"}]}`))
}

func (ms *MockServer) handleGetEnvironmentVariables(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(`[{"name": "MY_VAR", "value_or_reference_to_secret": "my-value", "type": "plain"}]`))
}

func (ms *MockServer) handleCreateSecret(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeBytes(w, []byte(`{}`))
}

func (ms *MockServer) handleDeleteSecret(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleDeleteFileSecret(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleDeleteRegistryCredentials(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleUpdateContainerDeployment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if !decodeAndValidateNamedContainers(w, r) {
		return
	}

	writeBytes(w, []byte(mockUpdatedContainerDeploymentResponse))
}

func (ms *MockServer) handleGetDeploymentScaling(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(mockScalingOptionsResponse))
}

func (ms *MockServer) handleUpdateDeploymentScaling(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// Returns the updated scaling options
	writeBytes(w, []byte(mockScalingOptionsResponse))
}

func (ms *MockServer) handleAddEnvironmentVariables(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)

	// Sample request:
	// {
	//   "container_name": "flux-0",
	//   "env": [
	//     {
	//       "name": "MY_ENV_VAR",
	//       "value_or_reference_to_secret": "my-value",
	//       "type": "plain"
	//     }
	//   ]
	// }

	// Returns success with no body or empty object
	writeBytes(w, []byte(`{}`))
}

func (ms *MockServer) handleUpdateEnvironmentVariables(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Sample request:
	// {
	//   "container_name": "flux-0",
	//   "env": [
	//     {
	//       "name": "MY_ENV_VAR",
	//       "value_or_reference_to_secret": "my-value",
	//       "type": "plain"
	//     }
	//   ]
	// }

	// Returns success with no body or empty object
	writeBytes(w, []byte(`{}`))
}

func (ms *MockServer) handleDeleteEnvironmentVariables(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleGetServerlessComputeResources(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	type ComputeResource struct {
		Name        string `json:"name"`
		Size        int    `json:"size"`
		IsAvailable bool   `json:"is_available"`
	}

	resources := []ComputeResource{
		{
			Name:        "H100",
			Size:        1,
			IsAvailable: true,
		},
		{
			Name:        "A100",
			Size:        1,
			IsAvailable: true,
		},
		{
			Name:        "RTX 4500 Ada",
			Size:        1,
			IsAvailable: false,
		},
	}

	writeJSON(w, resources)
}

func (ms *MockServer) handleGetSecrets(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	type Secret struct {
		Name       string `json:"name"`
		CreatedAt  string `json:"created_at"`
		SecretType string `json:"secret_type"`
	}

	secrets := []Secret{
		{
			Name:       "test-secret",
			CreatedAt:  "2024-01-01T00:00:00Z",
			SecretType: "env",
		},
	}

	writeJSON(w, secrets)
}

func (ms *MockServer) handleGetFileSecrets(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	type FileSecret struct {
		Name       string   `json:"name"`
		CreatedAt  string   `json:"created_at"`
		SecretType string   `json:"secret_type"`
		FileNames  []string `json:"file_names"`
	}

	secrets := []FileSecret{
		{
			Name:       "test-file-secret",
			CreatedAt:  "2024-01-01T00:00:00Z",
			SecretType: "file",
			FileNames:  []string{"config.json", "credentials.txt"},
		},
	}

	writeJSON(w, secrets)
}

func (ms *MockServer) handleCreateFileSecret(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeBytes(w, []byte(`{}`))
}

func (ms *MockServer) handleGetRegistryCredentials(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	type RegistryCredentials struct {
		Name      string `json:"name"`
		CreatedAt string `json:"created_at"`
	}

	credentials := []RegistryCredentials{
		{
			Name:      "dockerhub-credentials",
			CreatedAt: "2024-01-01T00:00:00Z",
		},
	}

	writeJSON(w, credentials)
}

func (ms *MockServer) handleCreateRegistryCredentials(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)

	// Sample request:
	// {
	//   "name": "dockerhub-credentials",
	//   "type": "dockerhub",
	//   "username": "JADES-GS-z14-0",
	//   "access_token": "dckr_pat_EXAMPLE_TOKEN_REPLACE_ME",
	//   "service_account_key": "{...}",
	//   "docker_config_json": "{...}",
	//   "access_key_id": "AKIAEXAMPLE123456",
	//   "secret_access_key": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	//   "region": "eu-north-1",
	//   "ecr_repo": "887841266746.dkr.ecr.eu-north-1.amazonaws.com",
	//   "scaleway_domain": "rg.nl-ams.scw.cloud",
	//   "scaleway_uuid": "ea55b6d2-c789-4b31-88b1-f77ba6ff7cd6"
	// }

	writeBytes(w, []byte(`{}`))
}

// Serverless Jobs Handlers

func (ms *MockServer) handleGetJobDeployments(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Return raw JSON matching the actual API response structure
	response := `[
		{
			"name": "flux-training",
			"created_at": "2021-08-31T12:00:00.000Z",
			"compute": {
				"name": "H100",
				"size": 1
			}
		}
	]`

	writeBytes(w, []byte(response))
}

func (ms *MockServer) handleCreateJobDeployment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Parse and validate request body
	var req map[string]any
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid JSON"})
		return
	}

	// Validate required fields
	if req["name"] == nil || req["name"] == "" {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "name is required"})
		return
	}
	if req["containers"] == nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "containers is required"})
		return
	}
	containers, ok := req["containers"].([]any)
	if !ok || len(containers) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "at least one container is required"})
		return
	}
	// Validate each container has an image
	for i, c := range containers {
		container, ok := c.(map[string]any)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid container format"})
			return
		}
		if container["image"] == nil || container["image"] == "" {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]any{"error": "containers[" + string(rune('0'+i)) + "].image is required"})
			return
		}
	}
	if req["compute"] == nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "compute is required"})
		return
	}
	if req["scaling"] == nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "scaling is required"})
		return
	}

	w.WriteHeader(http.StatusCreated)

	// Return raw JSON matching the actual API response structure
	// Sample mock request body:
	// {
	//     "name": "flux-training",
	//     "container_registry_settings": {
	//       "credentials": {
	//         "name": "dockerhub-credentials"
	//       }
	//     },
	//     "containers": [
	//       {
	//         "image": "registry-1.docker.io/chentex/random-logger:v1.0.1",
	//         "exposed_port": 8080,
	//         "healthcheck": {
	//           "enabled": true,
	//           "port": 8081,
	//           "path": "/health"
	//         },
	//         "entrypoint_overrides": {
	//           "enabled": true,
	//           "entrypoint": ["python3", "main.py"],
	//           "cmd": ["--port", "8080"]
	//         },
	//         "env": [
	//           {
	//             "name": "MY_ENV_VAR",
	//             "value_or_reference_to_secret": "my-value",
	//             "type": "plain"
	//           }
	//         ],
	//         "volume_mounts": [
	//           {
	//             "type": "scratch",
	//             "mount_path": "/data",
	//             "secret_name": "my-secret",
	//             "size_in_mb": 64,
	//             "volumeId": "fa4a0338-65b2-4819-8450-821190fbaf6d"
	//           }
	//         ]
	//       }
	//     ],
	//     "compute": {
	//       "name": "H100",
	//       "size": 1
	//     },
	//     "scaling": {
	//       "max_replica_count": 1,
	//       "queue_message_ttl_seconds": 1,
	//       "deadline_seconds": 1
	//     }
	//   }

	response := `{
		"name": "flux-training",
		"containers": [
			{
				"name": "random-logger-0",
				"image": {
					"image": "registry-1.docker.io/chentex/random-logger:v1.0.1",
					"last_updated_at": "2025-11-26T16:37:50.932Z"
				},
				"exposed_port": 8080,
				"healthcheck": {
					"enabled": true,
					"port": 8081,
					"path": "/health"
				},
				"entrypoint_overrides": {
					"enabled": true,
					"entrypoint": ["python3", "main.py"],
					"cmd": ["--port", "8080"]
				},
				"env": [
					{
						"name": "MY_ENV_VAR",
						"value_or_reference_to_secret": "my-value",
						"type": "plain"
					}
				],
				"volume_mounts": [
					{
						"type": "scratch",
						"mount_path": "/data",
						"secret_name": "my-secret",
						"size_in_mb": 64,
						"volume_id": "fa4a0338-65b2-4819-8450-821190fbaf6d"
					}
				]
			}
		],
		"endpoint_base_url": "https://containers.datacrunch.io/flux-training",
		"created_at": "2021-08-31T12:00:00.000Z",
		"compute": {
			"name": "H100",
			"size": 1
		},
		"container_registry_settings": {
			"is_private": true,
			"credentials": {
				"name": "dockerhub-credentials"
			}
		},
	"scaling": {
		"max_replica_count": 1,
		"queue_message_ttl_seconds": 300,
		"deadline_seconds": 600
	}
	}`

	writeBytes(w, []byte(response))
}

func (ms *MockServer) handleUpdateJobDeployment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if !decodeAndValidateNamedContainers(w, r) {
		return
	}

	writeBytes(w, []byte(mockUpdatedJobDeploymentResponse))
}

func (ms *MockServer) handleGetJobDeploymentScaling(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// Return same response as container deployment scaling (ScalingOptions)
	writeBytes(w, []byte(mockScalingOptionsResponse))
}

func (ms *MockServer) handleGetJobDeploymentByName(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Return raw JSON matching the actual API response structure (same as ContainerDeployment)
	response := `{
		"name": "flux-training",
		"containers": [
			{
				"name": "random-logger-0",
				"image": {
					"image": "registry-1.docker.io/chentex/random-logger:v1.0.1",
					"last_updated_at": "2025-11-26T16:37:50.932Z"
				},
				"exposed_port": 8080,
				"healthcheck": {
					"enabled": true,
					"port": 8081,
					"path": "/health"
				},
				"entrypoint_overrides": {
					"enabled": true,
					"entrypoint": ["python3", "main.py"],
					"cmd": ["--port", "8080"]
				},
				"env": [
					{
						"name": "MY_ENV_VAR",
						"value_or_reference_to_secret": "my-value",
						"type": "plain"
					}
				],
				"volume_mounts": [
					{
						"type": "scratch",
						"mount_path": "/data",
						"secret_name": "my-secret",
						"size_in_mb": 64,
						"volume_id": "fa4a0338-65b2-4819-8450-821190fbaf6d"
					}
				]
			}
		],
		"endpoint_base_url": "https://containers.datacrunch.io/flux-training",
		"created_at": "2021-08-31T12:00:00.000Z",
		"compute": {
			"name": "H100",
			"size": 1
		},
		"container_registry_settings": {
			"is_private": true,
			"credentials": {
				"name": "dockerhub-credentials"
			}
		}
	}`

	writeBytes(w, []byte(response))
}

func (ms *MockServer) handleDeleteJobDeployment(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (ms *MockServer) handleGetJobDeploymentStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(`{"status": "running"}`))
}

func (ms *MockServer) handleJobDeploymentAction(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBytes(w, []byte(`{}`))
}

// Note: CreateTestClient is implemented in test files to avoid circular imports

// writeJSON writes a JSON response, handling errors appropriately for test mocks
// isTaggableResourcePath reports whether path belongs to a resource that supports tags
func isTaggableResourcePath(path string) bool {
	for _, base := range []string{pathInstances, pathVolumes, pathClusters} {
		if strings.HasPrefix(path, base+"/") {
			return true
		}
	}
	return false
}

// splitTagPath splits a tag request path into the owning resource path
// (for example "/instances/abc") and the tag key, which is empty for add
// requests. It expects the escaped path, since tag keys may contain characters
// that would otherwise be indistinguishable from path separators.
func splitTagPath(escapedPath string) (resource, key string, ok bool) {
	idx := strings.Index(escapedPath, "/tags")
	if idx <= 0 {
		return "", "", false
	}

	resource, err := url.PathUnescape(escapedPath[:idx])
	if err != nil {
		return "", "", false
	}

	rest := strings.TrimPrefix(strings.TrimPrefix(escapedPath[idx:], "/tags"), "/")
	if rest != "" {
		key, err = url.PathUnescape(rest)
		if err != nil {
			return "", "", false
		}
	}

	return resource, key, true
}

// ResourceTags returns the tags currently stored for a resource path such as
// "/instances/abc". Intended for assertions in tests.
func (ms *MockServer) ResourceTags(resourcePath string) []Tag {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	stored := ms.tags[resourcePath]
	tags := make([]Tag, len(stored))
	copy(tags, stored)
	return tags
}

func (ms *MockServer) handleAddTag(w http.ResponseWriter, r *http.Request) {
	resource, _, ok := splitTagPath(r.URL.EscapedPath())
	if !ok {
		http.NotFound(w, r)
		return
	}

	var req TagRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeTagError(w, http.StatusBadRequest, "invalid_json", "request body is not valid JSON")
		return
	}

	if req.Key == "" {
		writeTagError(w, http.StatusBadRequest, "bad_request", "key is required")
		return
	}

	// The API lowercases tag keys
	key := strings.ToLower(req.Key)

	ms.mu.Lock()
	defer ms.mu.Unlock()

	for _, existing := range ms.tags[resource] {
		if existing.Key == key {
			writeTagError(w, http.StatusConflict, "conflict", "a tag with this key already exists")
			return
		}
	}

	tag := Tag{
		ID:    fmt.Sprintf("tag_%s_%d", key, len(ms.tags[resource])),
		Key:   key,
		Value: req.Value,
	}
	ms.tags[resource] = append(ms.tags[resource], tag)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, tag)
}

func (ms *MockServer) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	resource, key, ok := splitTagPath(r.URL.EscapedPath())
	if !ok || key == "" {
		http.NotFound(w, r)
		return
	}

	ms.mu.Lock()
	defer ms.mu.Unlock()

	tags := ms.tags[resource]
	for i, existing := range tags {
		if existing.Key == strings.ToLower(key) {
			ms.tags[resource] = append(tags[:i:i], tags[i+1:]...)
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}

	writeTagError(w, http.StatusNotFound, "not_found", "tag not found")
}

func writeTagError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, map[string]string{"code": code, "message": message})
}

func writeJSON(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("mock server: failed to encode JSON response: %v", err)
	}
}

// writeBytes writes raw bytes, handling errors appropriately for test mocks
func writeBytes(w http.ResponseWriter, data []byte) {
	if _, err := w.Write(data); err != nil {
		log.Printf("mock server: failed to write response: %v", err)
	}
}

func decodeAndValidateNamedContainers(w http.ResponseWriter, r *http.Request) bool {
	var req map[string]any
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid JSON"})
		return false
	}

	if containers, ok := req["containers"].([]any); ok && len(containers) > 0 {
		for i, c := range containers {
			container, ok := c.(map[string]any)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(w, map[string]string{"error": "invalid container format"})
				return false
			}

			name, hasName := container["name"]
			if !hasName || name == nil || name == "" {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(w, map[string]any{
					"message": "containers." + string(rune('0'+i)) + ".name should not be null or undefined",
				})
				return false
			}
		}
	}

	return true
}

// ErrorResponse creates a mock error response
func ErrorResponse(w http.ResponseWriter, statusCode int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	writeJSON(w, map[string]any{
		"message": message,
		"status":  statusCode,
	})
}
