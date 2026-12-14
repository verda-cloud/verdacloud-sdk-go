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
	"errors"
	"fmt"
	"regexp"
	"time"

	validation "github.com/verda-cloud/verdacloud-sdk-go/pkg/verda/internal/validation"
)

// InstanceCPU represents CPU information
type InstanceCPU struct {
	Description   string `json:"description"`
	NumberOfCores int    `json:"number_of_cores"`
}

// InstanceGPU represents GPU information
type InstanceGPU struct {
	Description  string `json:"description"`
	NumberOfGPUs int    `json:"number_of_gpus"`
}

// InstanceMemory represents memory information
type InstanceMemory struct {
	Description     string `json:"description"`
	SizeInGigabytes int    `json:"size_in_gigabytes"`
}

// InstanceStorage represents storage information
type InstanceStorage struct {
	Description string `json:"description"`
}

// Instance represents a Verda instance.
// PrivateIP, PrivateNetworkID and SubnetID are nil for classic (non-VPC) instances.
type Instance struct {
	ID               string          `json:"id"`
	IP               *string         `json:"ip"`
	PrivateIP        *string         `json:"private_ip"`
	PrivateNetworkID *string         `json:"private_network_id"`
	SubnetID         *string         `json:"subnet_id"`
	Status           string          `json:"status"`
	CreatedAt        time.Time       `json:"created_at"`
	CPU              InstanceCPU     `json:"cpu"`
	GPU              InstanceGPU     `json:"gpu"`
	GPUMemory        InstanceMemory  `json:"gpu_memory"`
	Memory           InstanceMemory  `json:"memory"`
	Storage          InstanceStorage `json:"storage"`
	Hostname         string          `json:"hostname"`
	Description      string          `json:"description"`
	Location         string          `json:"location"`
	PricePerHour     FlexibleFloat   `json:"price_per_hour"`
	IsSpot           bool            `json:"is_spot"`
	InstanceType     string          `json:"instance_type"`
	Image            string          `json:"image"`
	OSName           string          `json:"os_name"`
	StartupScriptID  *string         `json:"startup_script_id"`
	SSHKeyIDs        []string        `json:"ssh_key_ids"`
	OSVolumeID       *string         `json:"os_volume_id"`
	JupyterToken     string          `json:"jupyter_token"`
	Contract         string          `json:"contract"`
	Pricing          string          `json:"pricing"`
	VolumeIDs        []string        `json:"volume_ids"`
	Tags             []Tag           `json:"tags"`
}

// ListInstancesOptions filters the instances returned by InstanceService.List
type ListInstancesOptions struct {
	// Status limits results to instances with this status. Optional.
	Status string
	// Tags limits results to instances carrying every listed tag. Optional.
	Tags []TagFilter
}

// Validate validates the ListInstancesOptions fields
func (opts ListInstancesOptions) Validate() error {
	return validation.ValidateStruct(&opts,
		validation.Field(&opts.Tags),
	)
}

// CreateInstanceRequest represents the request to create an instance
type CreateInstanceRequest struct {
	InstanceType string `json:"instance_type,omitempty"`
	Image        string `json:"image,omitempty"`
	Hostname     string `json:"hostname"`
	// InstanceGroupID joins a group and permits omitted type/location; extra volume fields must be empty.
	// Experimental: Instance-group support may change in backwards-incompatible ways.
	InstanceGroupID string   `json:"instance_group_id,omitempty"`
	Description     string   `json:"description,omitempty"`
	SSHKeyIDs       []string `json:"ssh_key_ids,omitempty"`
	LocationCode    string   `json:"location_code,omitempty"`
	Contract        string   `json:"contract,omitempty"`
	Pricing         string   `json:"pricing,omitempty"`
	StartupScriptID *string  `json:"startup_script_id,omitempty"`
	// StartupScript is an inline script that runs once on first boot.
	// It must start with "#!" and cannot be combined with StartupScriptID.
	StartupScript   string                 `json:"startup_script,omitempty"`
	Volumes         []VolumeCreateRequest  `json:"volumes,omitempty"`
	ExistingVolumes []string               `json:"existing_volumes,omitempty"`
	OSVolume        *OSVolumeCreateRequest `json:"os_volume,omitempty"`
	IsSpot          bool                   `json:"is_spot,omitempty"`
	Coupon          *string                `json:"coupon,omitempty"`
	// Network and Subnet select the private network attachment for the instance.
	// Omitting both takes the project's default network and its default subnet
	// in the instance's location when the IPs request a private network.
	// Network and Subnet require PrivateIP set to IPAllocAuto or an IPv4 address.
	Network string `json:"network,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
	// PrivateIP and PublicIP must be set together or not at all: IPAllocAuto,
	// IPAllocNone, or a literal IPv4 (see IPAllocIPv4). PublicIP may only be
	// IPAllocNone when a private address is assigned. Both omitted means
	// platform default.
	//
	// When PrivateIP is IPAllocNone, PublicIP must be IPAllocAuto. The API
	// accepts an IPv4 address for PublicIP only for an address that the
	// project reserved, and only when the API enables this feature for the
	// project. In a datacenter that supports only private networks,
	// the API attaches every instance to a private network, also when
	// PrivateIP is IPAllocNone.
	PrivateIP *IPAllocation `json:"private_ip,omitempty"`
	PublicIP  *IPAllocation `json:"public_ip,omitempty"`
	// Tags are key-value tags applied to the new instance. Maximum 10.
	Tags []TagRequest `json:"tags,omitempty"`
	// LaunchSecurity carries customer launch inputs. Confidential-compute
	// instance types only: the API rejects it for other types and for the
	// wrong CPU vendor.
	LaunchSecurity *LaunchSecurity `json:"launch_security,omitempty"`
}

// Exact decoded sizes of the LaunchSecurity fields; the firmware rejects any other size.
const (
	LaunchSecurityHostDataSize = 32
	LaunchSecurityIDBlockSize  = 96
	LaunchSecurityIDAuthSize   = 4096
	LaunchSecurityTDXMRSize    = 48
)

// LaunchSecurity holds the launch inputs of a confidential-compute instance.
// Each byte slice is sent as standard base64.
//
// AMD SEV-SNP: HostData is copied unchanged into every attestation report.
// IDBlock and IDAuth, always together, make the firmware refuse a launch whose
// measurement or policy differs from the signed block; AuthorKeyEnabled also
// verifies the author key signature carried in IDAuth.
//
// Intel TDX: MRConfigID, MROwner and MROwnerConfig are reflected in the TD
// report. SNP and TDX fields cannot be combined.
type LaunchSecurity struct {
	HostData         []byte `json:"host_data,omitempty"`
	IDBlock          []byte `json:"id_block,omitempty"`
	IDAuth           []byte `json:"id_auth,omitempty"`
	AuthorKeyEnabled bool   `json:"author_key_enabled,omitempty"`
	MRConfigID       []byte `json:"mr_config_id,omitempty"`
	MROwner          []byte `json:"mr_owner,omitempty"`
	MROwnerConfig    []byte `json:"mr_owner_config,omitempty"`
}

// exactBytes accepts a nil slice (field omitted) and rejects any supplied
// slice of another length, including an empty one: an empty file must not
// silently drop the launch constraint the caller intended.
func exactBytes(size int) validation.Rule {
	return validation.By(func(value any) error {
		b, _ := value.([]byte)
		if b == nil {
			return nil
		}
		if len(b) != size {
			return fmt.Errorf("the length must be exactly %d", size)
		}
		return nil
	})
}

// Validate validates the LaunchSecurity fields
func (s LaunchSecurity) Validate() error {
	err := validation.ValidateStruct(&s,
		validation.Field(&s.HostData, exactBytes(LaunchSecurityHostDataSize)),
		validation.Field(&s.IDBlock, exactBytes(LaunchSecurityIDBlockSize)),
		validation.Field(&s.IDAuth, exactBytes(LaunchSecurityIDAuthSize)),
		validation.Field(&s.MRConfigID, exactBytes(LaunchSecurityTDXMRSize)),
		validation.Field(&s.MROwner, exactBytes(LaunchSecurityTDXMRSize)),
		validation.Field(&s.MROwnerConfig, exactBytes(LaunchSecurityTDXMRSize)),
	)
	if err != nil {
		return err
	}
	snp := s.HostData != nil || s.IDBlock != nil || s.IDAuth != nil
	tdx := s.MRConfigID != nil || s.MROwner != nil || s.MROwnerConfig != nil
	if !snp && !tdx && !s.AuthorKeyEnabled {
		return errors.New("launch_security has no inputs set")
	}
	if (s.IDBlock == nil) != (s.IDAuth == nil) {
		return errors.New("id_block and id_auth must be set together")
	}
	if s.AuthorKeyEnabled && s.IDAuth == nil {
		return errors.New("author_key_enabled requires id_block and id_auth")
	}
	if snp && tdx {
		return errors.New("AMD SEV-SNP and Intel TDX launch inputs cannot be combined")
	}
	return nil
}

// OSVolumeCreateRequest represents OS volume configuration
type OSVolumeCreateRequest struct {
	Name              string `json:"name"`
	Size              int    `json:"size"`
	OnSpotDiscontinue string `json:"on_spot_discontinue,omitempty"`
}

// InstanceActionRequest represents an action to perform on instances.
// VolumeIDs: nil omits the field (API default: OS volume deleted, rest detached),
// empty slice sends [] (no volumes deleted), slice with IDs deletes those volumes.
type InstanceActionRequest struct {
	Action            string   `json:"action"`
	ID                []string `json:"id"`
	VolumeIDs         []string `json:"volume_ids"`
	DeletePermanently bool     `json:"delete_permanently,omitempty"`
}

// InstanceActionResult represents the per-instance outcome of an action request.
// Returned as an array for 202 (all succeeded) and 207 (some failed) responses.
type InstanceActionResult struct {
	Action     string `json:"action"`
	InstanceID string `json:"instanceId"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	StatusCode int    `json:"statusCode,omitempty"`
}

// Action constants
const (
	ActionBoot        = "boot"
	ActionStart       = "start"
	ActionShutdown    = "shutdown"
	ActionDelete      = "delete"
	ActionDiscontinue = "discontinue"
	// Deprecated: Hibernate will be removed in a future version. Retained for compatibility.
	ActionHibernate     = "hibernate"
	ActionConfigureSpot = "configure_spot"
	ActionForceShutdown = "force_shutdown"
	ActionDeleteStuck   = "delete_stuck"
	ActionDeploy        = "deploy"
	ActionTransfer      = "transfer"
)

// Instance status constants
const (
	StatusNew          = "new"
	StatusOrdered      = "ordered"
	StatusProvisioning = "provisioning"
	StatusValidating   = "validating"
	StatusRunning      = "running"
	StatusOffline      = "offline"
	StatusPending      = "pending"
	StatusDiscontinued = "discontinued"
	StatusUnknown      = "unknown"
	StatusNotFound     = "notfound"
	StatusError        = "error"
	StatusDeleting     = "deleting"
	StatusNoCapacity   = "no_capacity"
)

// Spot discontinue policy constants for volume behavior when a spot instance is discontinued
const (
	SpotDiscontinueKeepDetached    = "keep_detached"
	SpotDiscontinueMoveToTrash     = "move_to_trash"
	SpotDiscontinueDeletePermanent = "delete_permanently"
)

// OpenAPI maxLength counts Unicode code points, not UTF-8 bytes.
const maxStartupScriptRunes = 65536

var startupScriptShebangRegexp = regexp.MustCompile(`^#!`)

// Validate validates the CreateInstanceRequest fields
func (r CreateInstanceRequest) Validate() error {
	inInstanceGroup := r.InstanceGroupID != ""
	err := validation.ValidateStruct(&r,
		validation.Field(&r.InstanceType, validation.When(!inInstanceGroup, validation.Required)),
		validation.Field(&r.Image, validation.When(!inInstanceGroup, validation.Required)),
		validation.Field(&r.Hostname, validation.Required),
		validation.Field(&r.Contract,
			validation.In("LONG_TERM", "PAY_AS_YOU_GO", "SPOT")),
		validation.Field(&r.StartupScript,
			validation.RuneLength(0, maxStartupScriptRunes),
			validation.Match(startupScriptShebangRegexp).
				Error(`must start with "#!" (for example, "#!/bin/bash")`)),
		validation.Field(&r.OSVolume),
		validation.Field(&r.Volumes),
		validation.Field(&r.Tags, validation.Length(0, MaxTagsPerResource)),
		validation.Field(&r.LaunchSecurity),
	)
	if err != nil {
		return err
	}
	if err := r.validateInstanceGroupFields(); err != nil {
		return err
	}

	if r.StartupScript != "" && r.StartupScriptID != nil {
		return fmt.Errorf("startup_script and startup_script_id cannot both be set")
	}

	return r.validateNetworkFields()
}

func (r CreateInstanceRequest) validateInstanceGroupFields() error {
	if r.InstanceGroupID == "" {
		return nil
	}

	errs := validation.Errors{}
	notAllowed := errors.New("cannot be set when instance_group_id is set")
	if len(r.Volumes) > 0 {
		errs["volumes"] = notAllowed
	}
	if len(r.ExistingVolumes) > 0 {
		errs["existing_volumes"] = notAllowed
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// validateNetworkFields enforces the API's private/public IP pairing rules
func (r CreateInstanceRequest) validateNetworkFields() error {
	if (r.PrivateIP == nil) != (r.PublicIP == nil) {
		return fmt.Errorf("private_ip and public_ip must both be set (or both omitted); for an instance without a private address use private_ip %q with public_ip %q", IPAllocNone, IPAllocAuto)
	}

	for _, alloc := range []*IPAllocation{r.PrivateIP, r.PublicIP} {
		if alloc == nil {
			continue
		}
		if err := alloc.Validate(); err != nil {
			return err
		}
	}

	// Set together with PublicIP, as checked above
	privateNone := r.PrivateIP != nil && *r.PrivateIP == IPAllocNone

	if privateNone && *r.PublicIP == IPAllocNone {
		return fmt.Errorf("private_ip and public_ip cannot both be %q", IPAllocNone)
	}

	// An instance without a private address is a classic instance: it always
	// gets an automatic public IP, never an explicit one.
	if privateNone && *r.PublicIP != IPAllocAuto {
		return fmt.Errorf("public_ip must be %q when private_ip is %q; an explicit public address is only supported on a private network", IPAllocAuto, IPAllocNone)
	}

	if (r.Network != "" || r.Subnet != "") && (r.PrivateIP == nil || privateNone) {
		return fmt.Errorf("network and subnet require a private address: set private_ip to %q (or a free address in the subnet) together with public_ip", IPAllocAuto)
	}

	return nil
}

// Validate validates the OSVolumeCreateRequest fields
func (r OSVolumeCreateRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.Name, validation.Required),
		validation.Field(&r.Size, validation.Required, validation.Min(1)),
		validation.Field(&r.OnSpotDiscontinue,
			validation.In("keep_detached", "move_to_trash", "delete_permanently")),
	)
}

// Validate validates the InstanceActionRequest fields
func (r InstanceActionRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.Action, validation.Required,
			validation.In(ActionBoot, ActionStart, ActionShutdown, ActionDelete,
				ActionDiscontinue, ActionHibernate, ActionConfigureSpot,
				ActionForceShutdown, ActionDeleteStuck, ActionDeploy, ActionTransfer)),
		validation.Field(&r.ID, validation.Required, validation.Length(1, 0)),
	)
}
