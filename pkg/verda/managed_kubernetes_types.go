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
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	validation "github.com/verda-cloud/verdacloud-sdk-go/pkg/verda/internal/validation"
)

// Lifecycle phases of a ManagedKubernetesCluster.
const (
	ManagedKubernetesClusterPhaseProvisioning = "provisioning"
	ManagedKubernetesClusterPhaseRunning      = "running"
	ManagedKubernetesClusterPhaseDegraded     = "degraded"
	ManagedKubernetesClusterPhaseDeleting     = "deleting"
)

// ManagedKubernetesCondition is a per-component readiness state of a cluster.
// Field names keep the Kubernetes conditions JSON shape (camelCase).
type ManagedKubernetesCondition struct {
	Type               string    `json:"type"`
	Status             string    `json:"status"`
	ObservedGeneration int       `json:"observedGeneration,omitempty"`
	LastTransitionTime time.Time `json:"lastTransitionTime"`
	Reason             string    `json:"reason"`
	Message            string    `json:"message"`
}

// ManagedKubernetesCluster represents a managed Kubernetes cluster.
type ManagedKubernetesCluster struct {
	// ID is the server-generated cluster ID ("mkc_…"), sent by the API as
	// "name". It addresses the cluster in every call and encodes its
	// location. For a cluster created through the v1 API it is the plain
	// name given at creation; see IsLegacy.
	ID string `json:"name"`
	// DisplayName is the name given at creation.
	DisplayName string `json:"display_name,omitempty"`
	// Labels and Annotations are user-defined; system-owned entries are
	// omitted.
	Labels            map[string]string            `json:"labels,omitempty"`
	Annotations       map[string]string            `json:"annotations,omitempty"`
	KubernetesVersion string                       `json:"kubernetes_version"`
	Location          string                       `json:"location"`
	NetworkID         string                       `json:"network"`
	SubnetID          string                       `json:"subnet"`
	PodCIDR           string                       `json:"pod_cidr"`
	ServiceCIDR       string                       `json:"service_cidr"`
	DNSSuffix         string                       `json:"dns_suffix,omitempty"`
	Phase             string                       `json:"phase"`
	ExternalEndpoint  string                       `json:"external_endpoint,omitempty"`
	Conditions        []ManagedKubernetesCondition `json:"conditions,omitempty"`
	CreatedAt         time.Time                    `json:"created_at"`
}

// managedKubernetesClusterIDPrefix starts every cluster ID issued by the v2 API.
const managedKubernetesClusterIDPrefix = "mkc_"

// IsLegacy reports whether the cluster was created through the deprecated v1
// API. Such a cluster has no generated ID: ID holds its plain name. Whether
// v2 calls accept that name depends on the API version; DeleteLegacyCluster
// deletes it through the v1 API.
func (c ManagedKubernetesCluster) IsLegacy() bool {
	return !strings.HasPrefix(c.ID, managedKubernetesClusterIDPrefix)
}

// CreateManagedKubernetesClusterRequest is the body of POST /mk8s.
// NetworkID, SubnetID, PodCIDR, ServiceCIDR and Location are immutable
// once the cluster exists.
type CreateManagedKubernetesClusterRequest struct {
	// Name becomes the cluster's DisplayName; a DNS-1123 label, unique
	// within the project. The cluster is addressed by the generated ID
	// returned on creation.
	Name string `json:"name"`
	// KubernetesVersion must be an active (non-deprecated) version in the
	// catalogue; see ManagedKubernetesService.ListVersions.
	// Whitespace and a leading "v" are tolerated and stripped by the API.
	KubernetesVersion string `json:"kubernetes_version"`
	// PodCIDR is the pod IP range; prefix /21 or larger.
	PodCIDR string `json:"pod_cidr"`
	// ServiceCIDR is the service ClusterIP range; must not overlap PodCIDR.
	ServiceCIDR string `json:"service_cidr"`
	// Location must be enabled for the project and match the subnet's location.
	Location string `json:"location"`
	// NetworkID is the ID of the project's private network.
	NetworkID string `json:"network"`
	// SubnetID is the ID of the subnet within NetworkID; its CIDR must not
	// overlap PodCIDR or ServiceCIDR.
	SubnetID string `json:"subnet"`
	// Labels and Annotations to set on the cluster. System-reserved keys
	// are rejected by the API.
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func (r CreateManagedKubernetesClusterRequest) Validate() error {
	if err := validation.ValidateStruct(&r,
		validation.Field(&r.Name, validation.Required, validation.Length(1, dns1123LabelMaxLength), validation.Match(dns1123LabelRegexp)),
		validation.Field(&r.KubernetesVersion, validation.Required),
		validation.Field(&r.PodCIDR, validation.Required, validation.By(validateIPv4CIDR), validation.By(validatePodCIDRPrefixLength)),
		validation.Field(&r.ServiceCIDR, validation.Required, validation.By(validateIPv4CIDR)),
		validation.Field(&r.Location, validation.Required),
		validation.Field(&r.NetworkID, validation.Required),
		validation.Field(&r.SubnetID, validation.Required),
	); err != nil {
		return err
	}
	return validateClusterCIDROverlap(r.PodCIDR, r.ServiceCIDR)
}

// UpdateManagedKubernetesClusterRequest is the body of PATCH
// /mk8s/{clusterID}. At least one field must be set.
type UpdateManagedKubernetesClusterRequest struct {
	// KubernetesVersion starts a rolling update to this version. It must be
	// an active version newer than the current one.
	KubernetesVersion string `json:"kubernetes_version,omitempty"`
	// Labels and Annotations are merged by key: supplied entries overwrite
	// existing values and other entries remain unchanged.
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func (r UpdateManagedKubernetesClusterRequest) Validate() error {
	// Empty maps are dropped by omitempty, so they do not count as set.
	if strings.TrimSpace(r.KubernetesVersion) == "" && len(r.Labels) == 0 && len(r.Annotations) == 0 {
		return errors.New("at least one of kubernetes_version, labels or annotations is required")
	}
	return nil
}

// ManagedKubernetesVersion is a registered Kubernetes version.
type ManagedKubernetesVersion struct {
	// Version is the exact Kubernetes version, e.g. "1.37.4". The API sends
	// it as the key of the versions map; ListVersions fills it in.
	Version string `json:"version"`
	// IsDefault marks the default version for new clusters.
	IsDefault bool `json:"isDefault"`
	// IsDeprecated versions are rejected by create and upgrade.
	IsDeprecated bool `json:"isDeprecated"`
	// Locations are the sorted location codes where the version is registered.
	Locations []string `json:"locations"`
}

// managedKubernetesVersionsResponse is the body of GET /mk8s/versions: a map
// keyed by version.
type managedKubernetesVersionsResponse struct {
	Versions map[string]ManagedKubernetesVersion `json:"versions"`
}

// ListManagedKubernetesVersionsOptions filters the versions returned by
// ManagedKubernetesService.ListVersions. Every field is optional; filters
// combine with AND.
type ListManagedKubernetesVersionsOptions struct {
	// Location limits results to versions registered in this location.
	Location string
	// Version limits results to this exact version. An unregistered version
	// returns no results.
	Version string
	// Default, when set, limits results to the default version (true) or to
	// the other versions (false).
	Default *bool
	// IncludeDeprecated also returns deprecated versions, which create and
	// upgrade reject. By default only active versions are returned, so the
	// zero value sends active=true: an exception to the rule that a zero
	// field sends no filter (see AGENTS.md, "Filtered listing").
	IncludeDeprecated bool
}

func (opts ListManagedKubernetesVersionsOptions) Validate() error {
	return nil
}

// CompareKubernetesVersions compares two Kubernetes versions such as
// "1.37.4" numerically, component by component, and returns -1, 0 or +1.
// A leading "v" and build metadata ("+…") are ignored. A version with a
// pre-release suffix ("1.37.0-rc.1") sorts before the same version without
// one; two suffixes compare component by component. Components that are not
// numbers compare as strings, after numeric ones; a version that is a prefix
// of the other sorts first.
func CompareKubernetesVersions(a, b string) int {
	aCore, aPre, aHasPre := splitKubernetesVersion(a)
	bCore, bPre, bHasPre := splitKubernetesVersion(b)
	if c := compareVersionComponents(aCore, bCore); c != 0 {
		return c
	}
	switch {
	case aHasPre && bHasPre:
		return compareVersionComponents(aPre, bPre)
	case aHasPre:
		return -1
	case bHasPre:
		return 1
	}
	return 0
}

// splitKubernetesVersion splits a version into its release part and its
// pre-release suffix, without the leading "v" and the build metadata.
func splitKubernetesVersion(v string) (core, pre string, hasPre bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	return strings.Cut(v, "-")
}

func compareVersionComponents(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := range min(len(as), len(bs)) {
		an, aErr := strconv.ParseUint(as[i], 10, 64)
		bn, bErr := strconv.ParseUint(bs[i], 10, 64)
		var c int
		switch {
		case aErr == nil && bErr == nil:
			c = cmp.Compare(an, bn)
		case aErr == nil:
			c = -1
		case bErr == nil:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

// ManagedKubernetesEnabledLocations lists the sorted location codes the project may
// create managed Kubernetes clusters in.
type ManagedKubernetesEnabledLocations struct {
	Locations []string `json:"locations"`
}

// Lifecycle states of a ManagedKubernetesNodePool.
const (
	ManagedKubernetesNodePoolStateCreating = "creating"
	ManagedKubernetesNodePoolStateActive   = "active"
	ManagedKubernetesNodePoolStateDegraded = "degraded"
	ManagedKubernetesNodePoolStateDeleting = "deleting"
)

// Machine-readable reasons for a node pool error. New codes may be added by
// the API; treat unknown values as provisioning_failed.
const (
	ManagedKubernetesNodePoolErrorReasonInsufficientCapacity         = "insufficient_capacity"
	ManagedKubernetesNodePoolErrorReasonInsufficientFunds            = "insufficient_funds"
	ManagedKubernetesNodePoolErrorReasonInvalidCredentials           = "invalid_credentials" //nolint:gosec // G101: API error-reason string, not a credential
	ManagedKubernetesNodePoolErrorReasonInvalidInstanceConfiguration = "invalid_instance_configuration"
	ManagedKubernetesNodePoolErrorReasonCloudAPIError                = "cloud_api_error"
	ManagedKubernetesNodePoolErrorReasonProvisioningFailed           = "provisioning_failed"
)

// ManagedKubernetesNodePoolError reports why a pool is in an error state.
type ManagedKubernetesNodePoolError struct {
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
}

// ManagedKubernetesNodePool represents a node pool of a managed Kubernetes
// cluster.
type ManagedKubernetesNodePool struct {
	// ID is the server-generated pool ID ("mkp_…"), sent by the API as
	// "name". It addresses the pool in every call.
	ID string `json:"name"`
	// DisplayName is the name given at creation.
	DisplayName string `json:"display_name,omitempty"`
	// Labels and Annotations are user-defined; system-owned entries are
	// omitted.
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Replicas    int               `json:"replicas"`
	InfiniBand  bool              `json:"infiniband"`
	// MinReplicas and MaxReplicas are the replica bounds; nil when not set.
	MinReplicas   *int                             `json:"min_replicas,omitempty"`
	MaxReplicas   *int                             `json:"max_replicas,omitempty"`
	ReadyReplicas int                              `json:"ready_replicas"`
	InstanceType  string                           `json:"instance_type"`
	SSHKeyIDs     []string                         `json:"ssh_key_ids,omitempty"`
	State         string                           `json:"state"`
	Errors        []ManagedKubernetesNodePoolError `json:"errors,omitempty"`
	CreatedAt     time.Time                        `json:"created_at"`
}

// CreateManagedKubernetesNodePoolRequest is the body of POST
// /mk8s/{clusterID}/pools.
type CreateManagedKubernetesNodePoolRequest struct {
	// Name becomes the pool's DisplayName; a DNS-1123 label, unique within
	// the cluster. The pool is addressed by the generated ID returned on
	// creation.
	Name string `json:"name"`
	// Replicas is the desired worker count; nil means the API default of 1.
	// The count, including that default, must lie within MinReplicas and
	// MaxReplicas.
	Replicas *int `json:"replicas,omitempty"`
	// InfiniBand creates an InfiniBand island for the pool; fixed at
	// creation and requires MaxReplicas.
	InfiniBand bool `json:"infiniband,omitempty"`
	// MinReplicas and MaxReplicas bound the replica count; set at creation.
	// MaxReplicas also sets the InfiniBand island capacity.
	MinReplicas *int `json:"min_replicas,omitempty"`
	MaxReplicas *int `json:"max_replicas,omitempty"`
	// InstanceType is the Verda VM type for the pool's workers. The API
	// checks that it is available in the cluster's location.
	InstanceType string `json:"instance_type"`
	// SSHKeyIDs authorize the SSH keys injected into each worker (min 1).
	SSHKeyIDs []string `json:"ssh_key_ids"`
	// Labels and Annotations to set on the pool. System-reserved keys are
	// rejected by the API.
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func (r CreateManagedKubernetesNodePoolRequest) Validate() error {
	if err := validation.ValidateStruct(&r,
		validation.Field(&r.Name, validation.Required, validation.Length(1, dns1123LabelMaxLength), validation.Match(dns1123LabelRegexp)),
		validation.Field(&r.Replicas, validation.Min(0)),
		validation.Field(&r.MinReplicas, validation.Min(0)),
		validation.Field(&r.MaxReplicas, validation.Min(0)),
		validation.Field(&r.InstanceType, validation.Required),
		validation.Field(&r.SSHKeyIDs, validation.Required, validation.Length(1, 0)),
	); err != nil {
		return err
	}
	if r.InfiniBand && r.MaxReplicas == nil {
		return errors.New("max_replicas is required when infiniband is true")
	}
	if r.MinReplicas != nil && r.MaxReplicas != nil && *r.MinReplicas > *r.MaxReplicas {
		return fmt.Errorf("min_replicas (%d) must be less than or equal to max_replicas (%d)", *r.MinReplicas, *r.MaxReplicas)
	}
	// Without Replicas the API uses 1 and checks that against the bounds.
	replicas := 1
	if r.Replicas != nil {
		replicas = *r.Replicas
	}
	if r.MinReplicas != nil && replicas < *r.MinReplicas {
		return fmt.Errorf("replicas (%d) must be greater than or equal to min_replicas (%d)", replicas, *r.MinReplicas)
	}
	if r.MaxReplicas != nil && replicas > *r.MaxReplicas {
		return fmt.Errorf("replicas (%d) must be less than or equal to max_replicas (%d)", replicas, *r.MaxReplicas)
	}
	return nil
}

// UpdateManagedKubernetesNodePoolRequest is the body of PATCH
// /mk8s/{clusterID}/pools/{poolID}. At least one field must be set.
type UpdateManagedKubernetesNodePoolRequest struct {
	// Replicas is the desired worker count; 0 scales the pool down to zero.
	// It must stay within the pool's replica bounds.
	Replicas *int `json:"replicas,omitempty"`
	// Labels and Annotations are merged by key: supplied entries overwrite
	// existing values and other entries remain unchanged.
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func (r UpdateManagedKubernetesNodePoolRequest) Validate() error {
	// Empty maps are dropped by omitempty, so they do not count as set.
	if r.Replicas == nil && len(r.Labels) == 0 && len(r.Annotations) == 0 {
		return errors.New("at least one of replicas, labels or annotations is required")
	}
	return validation.ValidateStruct(&r,
		validation.Field(&r.Replicas, validation.Min(0)),
	)
}

// Lifecycle statuses of a ManagedKubernetesKubeconfig.
const (
	ManagedKubernetesKubeconfigStatusPending = "pending"
	ManagedKubernetesKubeconfigStatusReady   = "ready"
)

// ManagedKubernetesKubeconfig represents a user kubeconfig of a managed
// Kubernetes cluster. Kubeconfig (the rendered YAML) is present only on
// single-GET once Status is ready; NotAfter is set at the same time.
type ManagedKubernetesKubeconfig struct {
	// ID is the server-generated kubeconfig ID ("mkk_…").
	ID          string            `json:"id"`
	DisplayName string            `json:"display_name,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	CommonName  string            `json:"common_name"`
	Groups      []string          `json:"groups,omitempty"`
	Status      string            `json:"status"`
	NotAfter    *time.Time        `json:"not_after,omitempty"`
	Kubeconfig  string            `json:"kubeconfig,omitempty"`
}

// String returns the kubeconfig record with the Kubeconfig YAML redacted;
// the YAML holds a client private key.
func (k ManagedKubernetesKubeconfig) String() string {
	return fmt.Sprintf("%+v", k.redacted())
}

// GoString is String in Go syntax, as used by %#v.
func (k ManagedKubernetesKubeconfig) GoString() string {
	s := fmt.Sprintf("%#v", k.redacted())
	return "verda.ManagedKubernetesKubeconfig" + strings.TrimPrefix(s, "verda.redactedManagedKubernetesKubeconfig")
}

// Format implements fmt.Formatter so that valid verbs, not only %v and %s,
// print the record with the Kubeconfig YAML redacted. fmt handles malformed
// directives such as %w outside fmt.Errorf, or %p on a non-pointer, before
// calling Format, so those can still print the raw fields.
func (k ManagedKubernetesKubeconfig) Format(f fmt.State, verb rune) {
	var s string
	switch {
	case verb == 'v' && f.Flag('#'):
		s = k.GoString()
	case verb == 'v' || verb == 's':
		s = k.String()
	default:
		s = fmt.Sprintf(fmt.FormatString(f, verb), k.redacted())
	}
	_, _ = io.WriteString(f, s) //nolint:errcheck // fmt.Formatter has no error return; fmt records write errors itself
}

// redactedManagedKubernetesKubeconfig has the fields of
// ManagedKubernetesKubeconfig but no fmt methods, so fmt prints its fields.
type redactedManagedKubernetesKubeconfig ManagedKubernetesKubeconfig

func (k ManagedKubernetesKubeconfig) redacted() redactedManagedKubernetesKubeconfig {
	if k.Kubeconfig != "" {
		k.Kubeconfig = redacted
	}
	return redactedManagedKubernetesKubeconfig(k)
}

// CreateManagedKubernetesKubeconfigRequest is the body of POST
// /mk8s/{clusterID}/kubeconfigs. The API generates the kubeconfig's ID.
type CreateManagedKubernetesKubeconfigRequest struct {
	// CommonName is the cert CN; control-plane identities ("system:*") are rejected.
	CommonName string `json:"common_name"`
	// Groups are the cert subject Os. "system:masters" grants cluster-admin;
	// any other "system:*" is rejected.
	Groups []string `json:"groups,omitempty"`
	// DisplayName is a free-form human-facing label (max 128 characters);
	// changing it never re-issues the cert.
	DisplayName string `json:"display_name,omitempty"`
	// Duration is the cert lifetime in Go duration syntax (e.g. "720h");
	// minimum 1 hour. Omitted defaults to 90 days.
	Duration string `json:"duration,omitempty"`
	// Labels and Annotations to set on the kubeconfig. System-reserved keys
	// are rejected by the API.
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func (r CreateManagedKubernetesKubeconfigRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.CommonName, validation.Required, validation.By(validateKubeconfigCommonName)),
		validation.Field(&r.Groups, validation.Each(validation.By(validateKubeconfigGroup))),
		validation.Field(&r.DisplayName, validation.RuneLength(0, 128), validation.By(validatePrintable)),
		validation.Field(&r.Duration, validation.By(validateKubeconfigDuration)),
	)
}

func validateKubeconfigCommonName(value any) error {
	cn, _ := value.(string)
	if strings.HasPrefix(strings.TrimSpace(cn), "system:") {
		return fmt.Errorf("%q is a control-plane identity", cn)
	}
	return nil
}

func validateKubeconfigGroup(value any) error {
	group, _ := value.(string)
	trimmed := strings.TrimSpace(group)
	if trimmed == "" {
		return fmt.Errorf("must not be empty")
	}
	if strings.HasPrefix(trimmed, "system:") && trimmed != "system:masters" {
		return fmt.Errorf("%q is a control-plane identity", trimmed)
	}
	return nil
}

func validatePrintable(value any) error {
	s, _ := value.(string)
	if strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return fmt.Errorf("must contain printable characters only")
	}
	return nil
}

func validateKubeconfigDuration(value any) error {
	s, _ := value.(string)
	if s == "" {
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q", s)
	}
	if d < time.Hour {
		return fmt.Errorf("duration must be at least 1h, got %q", s)
	}
	return nil
}

// dns1123LabelMaxLength is the maximum length of a cluster or pool name.
const dns1123LabelMaxLength = 63

var dns1123LabelRegexp = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func validatePodCIDRPrefixLength(value any) error {
	s, _ := value.(string)
	prefix, err := netip.ParsePrefix(s)
	if err != nil {
		return nil // syntax is reported by the CIDR rule
	}
	if prefix.Bits() > 21 {
		return fmt.Errorf("must be /21 or larger, got %q", s)
	}
	return nil
}

func validateClusterCIDROverlap(podCIDR, serviceCIDR string) error {
	pod, podErr := netip.ParsePrefix(podCIDR)
	service, serviceErr := netip.ParsePrefix(serviceCIDR)
	if podErr != nil || serviceErr != nil {
		return nil // syntax is reported by the CIDR rules
	}
	if pod.Overlaps(service) {
		return fmt.Errorf("service_cidr must not overlap pod_cidr")
	}
	return nil
}
