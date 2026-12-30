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
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

const (
	managedKubernetesBasePath = "/mk8s"
	// managedKubernetesLegacyBasePath is the deprecated v1 API, used only by
	// DeleteLegacyCluster.
	managedKubernetesLegacyBasePath = "/mk8sclusters"
)

// ManagedKubernetesService talks to the managed Kubernetes API (/v1/mk8s).
//
// Clusters, node pools and kubeconfigs are addressed by server-generated IDs
// ("mkc_…", "mkp_…", "mkk_…") returned in the ID field on creation. A
// cluster ID also encodes the cluster's location, so no method takes a
// location. Clusters created through the deprecated v1 API have no ID; see
// ManagedKubernetesCluster.IsLegacy.
type ManagedKubernetesService struct {
	client *Client
}

// reservedClusterIDs are the static routes next to /mk8s/{clusterID}. A
// cluster addressed by one of these words would reach that route instead, so
// they are rejected as cluster IDs.
var reservedClusterIDs = []string{"versions", "enabled_locations"}

// clusterPath returns the API path of a cluster followed by suffix. Every
// user-supplied path segment is validated and escaped so that it stays a
// single segment.
func (s *ManagedKubernetesService) clusterPath(clusterID, suffix string) (string, error) {
	if slices.Contains(reservedClusterIDs, clusterID) {
		return "", fmt.Errorf("clusterID %q is a reserved path of the managed Kubernetes API, not a cluster", clusterID)
	}
	return joinPath(managedKubernetesBasePath, "clusterID", clusterID, suffix)
}

func (s *ManagedKubernetesService) childPath(clusterID, collection, field, id string) (string, error) {
	base, err := s.clusterPath(clusterID, "/"+collection)
	if err != nil || field == "" {
		return base, err
	}
	return joinPath(base, field, id, "")
}

// List returns the project's clusters, sorted by name. The list includes
// clusters created through the deprecated v1 API (see
// ManagedKubernetesCluster.IsLegacy).
func (s *ManagedKubernetesService) List(ctx context.Context) ([]ManagedKubernetesCluster, error) {
	clusters, _, err := getRequest[[]ManagedKubernetesCluster](ctx, s.client, managedKubernetesBasePath)
	if err != nil {
		return nil, err
	}
	return clusters, nil
}

func (s *ManagedKubernetesService) Get(ctx context.Context, clusterID string) (*ManagedKubernetesCluster, error) {
	path, err := s.clusterPath(clusterID, "")
	if err != nil {
		return nil, err
	}

	cluster, _, err := getRequest[ManagedKubernetesCluster](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return &cluster, nil
}

// Create creates a cluster. The returned cluster's ID addresses it in every
// other call; req.Name becomes its DisplayName.
func (s *ManagedKubernetesService) Create(ctx context.Context, req CreateManagedKubernetesClusterRequest) (*ManagedKubernetesCluster, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	cluster, _, err := postRequest[ManagedKubernetesCluster](ctx, s.client, managedKubernetesBasePath, req)
	if err != nil {
		return nil, err
	}
	return &cluster, nil
}

// Update changes the Kubernetes version (a rolling update), labels or
// annotations of a cluster.
func (s *ManagedKubernetesService) Update(ctx context.Context, clusterID string, req UpdateManagedKubernetesClusterRequest) (*ManagedKubernetesCluster, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	path, err := s.clusterPath(clusterID, "")
	if err != nil {
		return nil, err
	}

	cluster, _, err := patchRequest[ManagedKubernetesCluster](ctx, s.client, path, req)
	if err != nil {
		return nil, err
	}
	return &cluster, nil
}

// Delete schedules the cluster for deletion (async; poll Get until it
// returns an *APIError with StatusCode 404).
func (s *ManagedKubernetesService) Delete(ctx context.Context, clusterID string) error {
	path, err := s.clusterPath(clusterID, "")
	if err != nil {
		return err
	}

	_, err = deleteRequestAllowEmptyResponse(ctx, s.client, path)
	return err
}

// DeleteLegacyCluster deletes a cluster created through the deprecated v1
// API, addressed by its location and name, through the v1 endpoint
// (DELETE /v1/mk8sclusters/{location}/{name}).
//
// Deprecated: Delete accepts the name of a v1 cluster as its ID where the API
// resolves v1 names on v2 paths. DeleteLegacyCluster is kept for APIs that
// do not, and is removed once the v1 API is shut down.
func (s *ManagedKubernetesService) DeleteLegacyCluster(ctx context.Context, location, clusterName string) error {
	base, err := joinPath(managedKubernetesLegacyBasePath, "location", location, "")
	if err != nil {
		return err
	}
	path, err := joinPath(base, "clusterName", clusterName, "")
	if err != nil {
		return err
	}

	_, err = deleteRequestAllowEmptyResponse(ctx, s.client, path)
	return err
}

func (s *ManagedKubernetesService) GetEnabledLocations(ctx context.Context) (*ManagedKubernetesEnabledLocations, error) {
	path := managedKubernetesBasePath + "/enabled_locations"

	locations, _, err := getRequest[ManagedKubernetesEnabledLocations](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return &locations, nil
}

// ListVersions returns the registered Kubernetes versions, newest first.
// With nil opts, or opts.IncludeDeprecated false, deprecated versions are
// left out; create and upgrade reject them.
func (s *ManagedKubernetesService) ListVersions(ctx context.Context, opts *ListManagedKubernetesVersionsOptions) ([]ManagedKubernetesVersion, error) {
	if opts == nil {
		opts = &ListManagedKubernetesVersionsOptions{}
	}
	if err := opts.Validate(); err != nil {
		return nil, err
	}

	params := url.Values{}
	if !opts.IncludeDeprecated {
		params.Set("active", "true")
	}
	if opts.Location != "" {
		params.Set("location", opts.Location)
	}
	if opts.Version != "" {
		params.Set("version", opts.Version)
	}
	if opts.Default != nil {
		params.Set("default", strconv.FormatBool(*opts.Default))
	}
	path := managedKubernetesBasePath + "/versions"
	if len(params) > 0 {
		path += "?" + params.Encode()
	}

	resp, _, err := getRequest[managedKubernetesVersionsResponse](ctx, s.client, path)
	if err != nil {
		return nil, err
	}

	versions := make([]ManagedKubernetesVersion, 0, len(resp.Versions))
	for version, v := range resp.Versions {
		v.Version = version
		versions = append(versions, v)
	}
	slices.SortFunc(versions, func(a, b ManagedKubernetesVersion) int {
		return CompareKubernetesVersions(b.Version, a.Version)
	})
	return versions, nil
}

func (s *ManagedKubernetesService) ListNodePools(ctx context.Context, clusterID string) ([]ManagedKubernetesNodePool, error) {
	path, err := s.childPath(clusterID, "pools", "", "")
	if err != nil {
		return nil, err
	}

	pools, _, err := getRequest[[]ManagedKubernetesNodePool](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return pools, nil
}

func (s *ManagedKubernetesService) GetNodePool(ctx context.Context, clusterID, poolID string) (*ManagedKubernetesNodePool, error) {
	path, err := s.childPath(clusterID, "pools", "poolID", poolID)
	if err != nil {
		return nil, err
	}

	pool, _, err := getRequest[ManagedKubernetesNodePool](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return &pool, nil
}

// CreateNodePool creates a node pool. The returned pool's ID addresses it in
// every other call; req.Name becomes its DisplayName.
func (s *ManagedKubernetesService) CreateNodePool(ctx context.Context, clusterID string, req CreateManagedKubernetesNodePoolRequest) (*ManagedKubernetesNodePool, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	path, err := s.childPath(clusterID, "pools", "", "")
	if err != nil {
		return nil, err
	}

	pool, _, err := postRequest[ManagedKubernetesNodePool](ctx, s.client, path, req)
	if err != nil {
		return nil, err
	}
	return &pool, nil
}

// UpdateNodePool changes the desired replica count, labels or annotations of
// a node pool.
func (s *ManagedKubernetesService) UpdateNodePool(ctx context.Context, clusterID, poolID string, req UpdateManagedKubernetesNodePoolRequest) (*ManagedKubernetesNodePool, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	path, err := s.childPath(clusterID, "pools", "poolID", poolID)
	if err != nil {
		return nil, err
	}

	pool, _, err := patchRequest[ManagedKubernetesNodePool](ctx, s.client, path, req)
	if err != nil {
		return nil, err
	}
	return &pool, nil
}

// DeleteNodePool schedules the pool for deletion (async; poll GetNodePool
// until it returns an *APIError with StatusCode 404).
func (s *ManagedKubernetesService) DeleteNodePool(ctx context.Context, clusterID, poolID string) error {
	path, err := s.childPath(clusterID, "pools", "poolID", poolID)
	if err != nil {
		return err
	}

	_, err = deleteRequestAllowEmptyResponse(ctx, s.client, path)
	return err
}

// ListKubeconfigs returns the cluster's kubeconfigs with metadata and status
// only; the rendered YAML is never included. Use GetKubeconfig for content.
func (s *ManagedKubernetesService) ListKubeconfigs(ctx context.Context, clusterID string) ([]ManagedKubernetesKubeconfig, error) {
	path, err := s.childPath(clusterID, "kubeconfigs", "", "")
	if err != nil {
		return nil, err
	}

	kubeconfigs, _, err := getRequest[[]ManagedKubernetesKubeconfig](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return kubeconfigs, nil
}

// GetKubeconfig returns one kubeconfig. The rendered YAML in the Kubeconfig
// field, and NotAfter, are present only once Status is ready.
func (s *ManagedKubernetesService) GetKubeconfig(ctx context.Context, clusterID, kubeconfigID string) (*ManagedKubernetesKubeconfig, error) {
	path, err := s.childPath(clusterID, "kubeconfigs", "kubeconfigID", kubeconfigID)
	if err != nil {
		return nil, err
	}

	kubeconfig, _, err := getRequest[ManagedKubernetesKubeconfig](ctx, s.client, path)
	if err != nil {
		return nil, err
	}
	return &kubeconfig, nil
}

// CreateKubeconfig issues a client certificate and returns the new
// kubeconfig record with Status pending; poll GetKubeconfig until ready.
func (s *ManagedKubernetesService) CreateKubeconfig(ctx context.Context, clusterID string, req CreateManagedKubernetesKubeconfigRequest) (*ManagedKubernetesKubeconfig, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	path, err := s.childPath(clusterID, "kubeconfigs", "", "")
	if err != nil {
		return nil, err
	}

	kubeconfig, _, err := postRequest[ManagedKubernetesKubeconfig](ctx, s.client, path, req)
	if err != nil {
		return nil, err
	}
	return &kubeconfig, nil
}

// DeleteKubeconfig schedules the kubeconfig for deletion (async; 202).
// Already-downloaded copies are not revoked and keep working until expiry.
func (s *ManagedKubernetesService) DeleteKubeconfig(ctx context.Context, clusterID, kubeconfigID string) error {
	path, err := s.childPath(clusterID, "kubeconfigs", "kubeconfigID", kubeconfigID)
	if err != nil {
		return err
	}

	_, err = deleteRequestAllowEmptyResponse(ctx, s.client, path)
	return err
}
