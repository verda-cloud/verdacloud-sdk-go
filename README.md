# Verda Cloud Go SDK

[![CI](https://github.com/verda-cloud/verdacloud-sdk-go/actions/workflows/ci.yml/badge.svg)](https://github.com/verda-cloud/verdacloud-sdk-go/actions/workflows/ci.yml)
[![Security](https://github.com/verda-cloud/verdacloud-sdk-go/actions/workflows/security.yml/badge.svg)](https://github.com/verda-cloud/verdacloud-sdk-go/actions/workflows/security.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/verda-cloud/verdacloud-sdk-go)](https://goreportcard.com/report/github.com/verda-cloud/verdacloud-sdk-go)
[![Go Reference](https://pkg.go.dev/badge/github.com/verda-cloud/verdacloud-sdk-go.svg)](https://pkg.go.dev/github.com/verda-cloud/verdacloud-sdk-go)

> **Note**: Previously known as DataCrunch Go SDK. We're transitioning to Verda.com. Same functionality, new name.

Go SDK for the Verda cloud platform. Manage GPU instances, serverless containers, serverless jobs, volumes, private networks, managed Kubernetes, and more.

## Quick Start

**Requirements**: Go 1.26 or higher

```bash
go get github.com/verda-cloud/verdacloud-sdk-go
```

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/verda-cloud/verdacloud-sdk-go/pkg/verda"
)

func main() {
    client, err := verda.NewClient(
        verda.WithClientID(os.Getenv("VERDA_CLIENT_ID")),
        verda.WithClientSecret(os.Getenv("VERDA_CLIENT_SECRET")),
    )
    if err != nil {
        log.Fatal(err)
    }

    ctx := context.Background()
    instances, err := client.Instances.List(ctx, nil)
    if err != nil {
        log.Fatal(err)
    }

    fmt.Printf("Found %d instances\n", len(instances))
}
```

Set your credentials:
```bash
export VERDA_CLIENT_ID="your_client_id"
export VERDA_CLIENT_SECRET="your_client_secret"
```

## Architecture

### Type-Safe Request Functions

All API calls go through generic request functions that enforce type safety at compile time:

```go
func getRequest[T any](ctx context.Context, client *Client, url string) (T, *Response, error)
func postRequest[T any](ctx context.Context, client *Client, url string, reqBody any) (T, *Response, error)
func deleteRequest[T any](ctx context.Context, client *Client, url string) (T, *Response, error)
```

Service methods like `client.Instances.List()` and `client.SSHKeys.Create()` use these internally. This means:
- Compile-time type checking
- Consistent middleware application (auth, logging, and retries when enabled)
- Thread-safe request isolation
- Easy to extend for new endpoints

### Middleware System

Add custom behavior to all requests:

```go
client, _ := verda.NewClient(
    verda.WithClientID("your_client_id"),
    verda.WithClientSecret("your_client_secret"),
)

// Log all requests
client.Middleware.AddRequestMiddleware(func(next verda.RequestHandler) verda.RequestHandler {
    return func(ctx *verda.RequestContext) error {
        log.Printf("Request: %s %s", ctx.Method, ctx.Path)
        return next(ctx)
    }
})
```

Default middleware includes: authentication, JSON content-type, user agent, error handling, and logging when a logger is set. Retries are not on by default; see [Retries](#retries). Before you write your own, read [Custom Request Middleware](#custom-request-middleware).

## Usage

### Instances

```go
ctx := context.Background()

// List all instances
instances, err := client.Instances.List(ctx, nil)

// List running instances carrying every given tag; a filter without Value matches any value
instances, err = client.Instances.List(ctx, &verda.ListInstancesOptions{
    Status: verda.StatusRunning,
    Tags: []verda.TagFilter{
        {Key: "environment", Value: "production"},
        {Key: "benchmark"},
    },
})

// Get specific instance
instance, err := client.Instances.GetByID(ctx, "instance_id")

// Create instance
newInstance, err := client.Instances.Create(ctx, verda.CreateInstanceRequest{
    InstanceType: "1V100.6V",
    Image:        "ubuntu-24.04-cuda-12.8-open-docker",
    Hostname:     "my-gpu-box",
    SSHKeyIDs:    []string{"ssh_key_id"},
    LocationCode: verda.LocationFIN03,
})

// Confidential-computing instance with launch inputs (AMD SEV-SNP here; TDX types take MRConfigID, MROwner, MROwnerConfig)
hostData, _ := hex.DecodeString("d0122c80dbed63cd79a04dd9f6d07f66fa158b596c12ec33d1e54ac642649565")
ccInstance, err := client.Instances.Create(ctx, verda.CreateInstanceRequest{
    InstanceType:   "8B300.240V.CC.AMD",
    Image:          "26.04.cuda13.4.cc",
    Hostname:       "sealed-inference",
    SSHKeyIDs:      []string{"ssh_key_id"},
    LocationCode:   verda.LocationFIN03,
    LaunchSecurity: &verda.LaunchSecurity{HostData: hostData},
})

// Control instances
err = client.Instances.Shutdown(ctx, "instance_id")

// nil selects each instance's OS volume for deletion and detaches its other volumes.
// false moves selected volumes to trash instead of deleting them permanently.
err = client.Instances.Delete(ctx, []string{"instance_id"}, nil, false)

// Check availability
available, err := client.InstanceAvailability.GetInstanceTypeAvailability(ctx, "1V100.6V", false, "")
```

### Managed Instance Groups

> **Experimental**: Instance group support is experimental. The API and the SDK types for it
> may change in backwards-incompatible ways.

Instance groups hold shape, placement, template defaults and capacity intent for an externally
controlled group. Creating a group does not create instances, and `EXTERNAL` is the only supported
management mode.

```go
minSize, maxSize := 0, 2
minSizePointer, maxSizePointer := &minSize, &maxSize
group, err := client.InstanceGroups.Create(ctx, verda.CreateInstanceGroupRequest{
    Name:         "worker-pool",
    LocationCode: verda.LocationFIN03,
    InstanceType: "8V100.80S",
    Template: verda.InstanceGroupTemplateRequest{
        Image:    "ubuntu-24.04",
        OSVolume: &verda.InstanceGroupOSVolume{Size: 200},
    },
    Capacity: &verda.InstanceGroupCapacityRequest{
        MinSize: &minSizePointer,
        MaxSize: &maxSizePointer,
    },
    // Instances created in the group, and their OS volumes, inherit these tags
    Tags: []verda.TagRequest{{Key: "environment", Value: "production"}},
})

groups, err := client.InstanceGroups.List(ctx, nil)
groups, err = client.InstanceGroups.List(ctx, &verda.ListInstanceGroupsOptions{
    Tags: []verda.TagFilter{{Key: "environment", Value: "production"}},
})
group, err = client.InstanceGroups.GetByID(ctx, group.ID)

newName := "worker-pool-updated"
maxSize = 4
group, err = client.InstanceGroups.Update(ctx, group.ID, verda.UpdateInstanceGroupRequest{
    Name:     &newName,
    Capacity: &verda.InstanceGroupCapacityRequest{MaxSize: &maxSizePointer},
    Tags:     &[]verda.TagRequest{}, // replaces the full tag set; empty removes all tags
})

err = client.InstanceGroups.Delete(ctx, group.ID)
```

An instance can join a group through `InstanceGroupID`. Type and location may be omitted to use the
group's values; its template supplies defaults when image, SSH keys or startup script are omitted. Additional and
existing volumes are not supported for group members.

```go
member, err := client.Instances.Create(ctx, verda.CreateInstanceRequest{
    InstanceGroupID: group.ID,
    Hostname:        "worker-1",
    // Image, SSHKeyIDs and StartupScriptID may optionally override template defaults.
})
```

`UpdateInstanceGroupTemplateRequest` can change `Image`, `SSHKeyIDs` and `StartupScriptID`.
`Capacity` and update `Template` objects must contain at least one field when provided. PATCH request
fields left nil are unchanged. In update requests, a non-nil outer pointer to a nil
string or integer sends `null` for `Description`, `Template.StartupScriptID`, `Capacity.MinSize` or
`Capacity.MaxSize`; a pointer to an empty
`SSHKeyIDs` slice clears the default keys. Capacity and placement failures are returned as
`*verda.APIError` values.

### SSH Keys

```go
// List keys
keys, err := client.SSHKeys.Get(ctx)

// Create key
newKey, err := client.SSHKeys.Create(ctx, verda.CreateSSHKeyRequest{
    Name:      "my-key",
    PublicKey: "ssh-rsa AAAAB3NzaC1yc2E...",
})

// Delete key
err = client.SSHKeys.Delete(ctx, "key_id")
```

### Volumes

```go
// List volumes
volumes, err := client.Volumes.Get(ctx)

// Get specific volume
volume, err := client.Volumes.GetByID(ctx, "volume_id")
```

### Tags

Instances, volumes, clusters and instance groups can carry up to 10 key-value tags each. Keys are lowercased by the
API, and a tag with no value is a "freeform" tag.

```go
// Tag a resource at creation time
instance, err := client.Instances.Create(ctx, verda.CreateInstanceRequest{
    InstanceType: "1V100.6V",
    Image:        "ubuntu-24.04-cuda-12.8-open-docker",
    Hostname:     "my-instance",
    Description:  "Tagged instance",
    Tags: []verda.TagRequest{
        {Key: "environment", Value: "production"},
        {Key: "benchmark"}, // freeform tag, no value
    },
    // Volumes created with the instance take their own tags
    OSVolume: &verda.OSVolumeCreateRequest{
        Name: "my-instance-os",
        Size: 100,
        Tags: []verda.TagRequest{{Key: "environment", Value: "production"}},
    },
    Volumes: []verda.VolumeCreateRequest{{
        Name: "my-instance-data",
        Size: 500,
        Type: verda.VolumeTypeNVMe,
        Tags: []verda.TagRequest{{Key: "role", Value: "data"}},
    }},
})

// Add a tag to an existing resource
tag, err := client.Instances.AddTag(ctx, instance.ID, verda.TagRequest{
    Key:   "team",
    Value: "platform",
})

// The same methods exist on volumes, clusters and instance groups
_, err = client.Volumes.AddTag(ctx, volumeID, verda.TagRequest{Key: "environment", Value: "test"})
_, err = client.Clusters.AddTag(ctx, clusterID, verda.TagRequest{Key: "environment", Value: "test"})
_, err = client.InstanceGroups.AddTag(ctx, groupID, verda.TagRequest{Key: "environment", Value: "test"})

// Remove a tag by key
err = client.Instances.DeleteTag(ctx, instance.ID, "team")
```

Tags are returned on the resource itself:

```go
instance, err := client.Instances.GetByID(ctx, instanceID)
for _, tag := range instance.Tags {
    fmt.Printf("%s=%s (%s)\n", tag.Key, tag.Value, tag.ID)
}
```

There is no update endpoint. Adding a key that already exists returns a `*verda.APIError` with
`StatusCode` 409, so changing a value means deleting the tag first:

```go
if _, err := client.Instances.AddTag(ctx, instanceID, tagReq); err != nil {
    var apiErr *verda.APIError
    if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
        if err := client.Instances.DeleteTag(ctx, instanceID, tagReq.Key); err != nil {
            return err
        }
        _, err = client.Instances.AddTag(ctx, instanceID, tagReq)
    }
    return err
}
```

### Serverless Containers

```go
ctx := context.Background()

// List all deployments
deployments, err := client.ContainerDeployments.GetDeployments(ctx)

// Create a deployment
deployment, err := client.ContainerDeployments.CreateDeployment(ctx, &verda.CreateDeploymentRequest{
    Name:    "my-api",
    IsSpot:  true,
    Compute: verda.ContainerCompute{Name: "1V100.6V", Size: 1},
    Scaling: verda.ContainerScalingOptions{
        MinReplicaCount:              0,
        MaxReplicaCount:              3,
        ConcurrentRequestsPerReplica: 1,
        ScaleDownPolicy:              &verda.ScalingPolicy{DelaySeconds: 120},
        ScaleUpPolicy:                &verda.ScalingPolicy{DelaySeconds: 15},
    },
    Containers: []verda.CreateDeploymentContainer{{
        Image:       "registry.example.com/my-api:v1.2.0",
        ExposedPort: 8080,
    }},
})

// Use Inferno images
deployment, err = client.ContainerDeployments.CreateDeployment(ctx, &verda.CreateDeploymentRequest{
    Name:      "my-inferno-api",
    IsInferno: true,
    // ...
})

// Get deployment details
deployment, err = client.ContainerDeployments.GetDeploymentByName(ctx, "my-api")

// Lifecycle actions
err = client.ContainerDeployments.PauseDeployment(ctx, "my-api")
err = client.ContainerDeployments.ResumeDeployment(ctx, "my-api")
err = client.ContainerDeployments.RestartDeployment(ctx, "my-api")
err = client.ContainerDeployments.DeleteDeployment(ctx, "my-api", -1) // -1 = API default timeout

// Scaling
scaling, err := client.ContainerDeployments.GetDeploymentScaling(ctx, "my-api")
maxReplicas := 5
scaling, err = client.ContainerDeployments.UpdateDeploymentScaling(ctx, "my-api", &verda.UpdateScalingOptionsRequest{
    MaxReplicaCount: &maxReplicas,
})

// Environment variables
err = client.ContainerDeployments.AddEnvironmentVariables(ctx, "my-api", &verda.ContainerEnvVarsRequest{
    ContainerName: "my-api",
    Env: []verda.ContainerEnvVar{
        {Type: "plain", Name: "LOG_LEVEL", ValueOrReferenceToSecret: "debug"},
    },
})

// Secrets
err = client.ContainerDeployments.CreateSecret(ctx, &verda.CreateSecretRequest{
    Name:  "api-key",
    Value: "secret-value",
})

// Registry credentials (for private container registries)
err = client.ContainerDeployments.CreateRegistryCredentials(ctx, &verda.CreateRegistryCredentialsRequest{
    Name:        "my-registry",
    Type:        "dockerhub",
    Username:    "user",
    AccessToken: "token",
})

// Compute resources
resources, err := client.ContainerDeployments.GetServerlessComputeResources(ctx)
```

### Serverless Jobs

```go
ctx := context.Background()

// List all job deployments
jobs, err := client.ServerlessJobs.GetJobDeployments(ctx)

// Create a job deployment
job, err := client.ServerlessJobs.CreateJobDeployment(ctx, &verda.CreateJobDeploymentRequest{
    Name:    "batch-processor",
    Compute: &verda.ContainerCompute{Name: "1V100.6V", Size: 1},
    Scaling: &verda.JobScalingOptions{
        MaxReplicaCount:        5,
        QueueMessageTTLSeconds: 3600,
        DeadlineSeconds:        600,
    },
    Containers: []verda.CreateDeploymentContainer{{
        Image:       "registry.example.com/batch:v2.0.0",
        ExposedPort: 8080,
    }},
})

// Get job details
job, err = client.ServerlessJobs.GetJobDeploymentByName(ctx, "batch-processor")

// Lifecycle actions
err = client.ServerlessJobs.PauseJobDeployment(ctx, "batch-processor")
err = client.ServerlessJobs.ResumeJobDeployment(ctx, "batch-processor")
err = client.ServerlessJobs.PurgeJobDeploymentQueue(ctx, "batch-processor")
err = client.ServerlessJobs.DeleteJobDeployment(ctx, "batch-processor", -1)

// Check status
status, err := client.ServerlessJobs.GetJobDeploymentStatus(ctx, "batch-processor")
```

### Private Networks

> **Experimental**: Private network support is experimental. The API and the SDK types for it
> may change in backwards-incompatible ways.

```go
ctx := context.Background()

// Create a network, then a subnet in a location
network, err := client.PrivateNetworks.Create(ctx, verda.CreatePrivateNetworkRequest{
    Name: "prod-net",
    Mode: verda.NetworkModeCustom, // or verda.NetworkModeAuto: subnets per location on first use
})
isDefault := true // nil lets the API decide; false keeps the subnet non-default
subnet, err := client.PrivateNetworks.CreateSubnet(ctx, network.ID, verda.CreateSubnetRequest{
    LocationCode: "FIN-01",
    Name:         "workers",
    CIDR:         "10.0.0.0/24",
    IsDefault:    &isDefault,
})

// Route the subnet's internet traffic through an instance (must have a public IP)
route, err := client.PrivateNetworks.CreateRoute(ctx, network.ID, subnet.ID, verda.CreateRouteRequest{
    Destination: "0.0.0.0/0",
    InstanceID:  instanceID,
})

// List the instances on the network, or on one subnet
workloads, err := client.PrivateNetworks.GetWorkloads(ctx, network.ID)
subnetWorkloads, err := client.PrivateNetworks.GetSubnetWorkloads(ctx, network.ID, subnet.ID)

// Deploy an instance onto the network
private, public := verda.IPAllocAuto, verda.IPAllocAuto
instance, err := client.Instances.Create(ctx, verda.CreateInstanceRequest{
    InstanceType: "CPU.4V.16G",
    Image:        "ubuntu-24.04",
    Hostname:     "vpc-worker",
    Description:  "worker on prod-net",
    LocationCode: "FIN-01",
    Network:      network.ID, // or Subnet: subnet.ID
    PrivateIP:    &private,   // IPAllocAuto, IPAllocNone, or verda.IPAllocIPv4("10.0.0.5")
    PublicIP:     &public,    // must be set together with PrivateIP
})
```

`private_ip` and `public_ip` must be set together: `auto` allocates an address, `none` means
none (a public `none` requires a private address). A literal IPv4 is also accepted: for
`private_ip`, an address in the subnet; for `public_ip`, an address your project reserved,
and only together with a private address. Omitting both fields gives the platform default.
Instance responses expose `PrivateIP`, `PrivateNetworkID` and `SubnetID` (nil for classic instances).

When `private_ip` is `none`, `public_ip` must be `auto`. In a datacenter that supports only private
networks, the API attaches every instance to a private network, also for `private_ip: none`.

### Managed Kubernetes

> **Experimental**: Managed Kubernetes support is experimental. The API and the SDK types for it
> may change in backwards-incompatible ways.

```go
ctx := context.Background()

// Locations where the project may create clusters
locations, err := client.ManagedKubernetes.GetEnabledLocations(ctx)

// Create a cluster on an existing private network and subnet (see Private Networks)
cluster, err := client.ManagedKubernetes.Create(ctx, verda.CreateManagedKubernetesClusterRequest{
    Name:              "my-cluster", // DNS-1123 label, max 30 characters
    KubernetesVersion: "1.36.4",
    Location:          "FIN-03",
    NetworkID:         network.ID,
    SubnetID:          subnet.ID,
    PodCIDR:           "10.100.0.0/16", // /21 or larger
    ServiceCIDR:       "10.200.0.0/16", // must not overlap PodCIDR
})

// Add workers
replicas := 3
pool, err := client.ManagedKubernetes.CreateNodePool(ctx, "FIN-03", "my-cluster", verda.CreateManagedKubernetesNodePoolRequest{
    Name:         "cpu-workers", // DNS-1123 label, max 30 characters
    Replicas:     &replicas,
    InstanceType: "CPU.4V.16G",
    SSHKeyIDs:    []string{sshKeyID},
})

// Issue a kubeconfig; it is created pending, so poll until it is ready
kc, err := client.ManagedKubernetes.CreateKubeconfig(ctx, "FIN-03", "my-cluster", verda.CreateManagedKubernetesKubeconfigRequest{
    CommonName: "alice",
    Groups:     []string{"system:masters"}, // cluster-admin
    Duration:   "720h",
})
if err != nil {
    return err
}
pollCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
defer cancel()
for kc.Status != verda.ManagedKubernetesKubeconfigStatusReady {
    select {
    case <-pollCtx.Done():
        return pollCtx.Err()
    case <-time.After(5 * time.Second):
    }
    if kc, err = client.ManagedKubernetes.GetKubeconfig(pollCtx, "FIN-03", "my-cluster", kc.ID); err != nil {
        return err
    }
}

// The kubeconfig holds a private key: create the file owner-only, never reuse an existing one
f, err := os.OpenFile("kubeconfig.yaml", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
if err != nil {
    return err
}
if _, err := f.WriteString(kc.Kubeconfig); err != nil {
    f.Close()
    return err
}
if err := f.Close(); err != nil {
    return err
}

// Deletion is asynchronous: poll Get until it returns an *APIError with StatusCode 404
err = client.ManagedKubernetes.Delete(ctx, "FIN-03", "my-cluster")
```

`Kubeconfig` holds a client private key. The SDK redacts it when a kubeconfig is printed with a valid
`fmt` verb (malformed directives such as `%w` outside `fmt.Errorf` bypass this; `go vet` reports them)
and in debug logs. Deleting a kubeconfig does not revoke copies already
downloaded; they work until the certificate expires.

### Inference

Verda Inference serves models through an OpenAI-compatible API. The SDK manages the project side:
the model catalog, subscriptions, usage and rate limits. Routes other than `ListTiers` answer 404
while inference is not enabled for the project.

```go
models, err := client.Inference.ListModels(ctx)
// models[i].EndpointModel is the `model` value for inference requests

sub, err := client.Inference.Subscribe(ctx, "kimi-k3", verda.InferenceServiceTierStandard)

usage, err := client.Inference.GetUsage(ctx, &verda.GetInferenceUsageOptions{
    Start: time.Now().AddDate(0, 0, -7),
})

limits, err := client.Inference.GetRateLimits(ctx)

// API keys for inference requests (Authorization: Bearer <key>)
key, err := client.Inference.CreateAPIKey(ctx, verda.CreateInferenceAPIKeyRequest{Label: "my-agent"})
// key.Key is the only copy of the plaintext; store it now
keys, err := client.Inference.ListAPIKeys(ctx) // masked
err = client.Inference.DeleteAPIKey(ctx, key.ID)
```

`CreatedInferenceAPIKey` redacts `Key` when printed with `fmt`, and debug logging redacts it in
`/inference/api-keys` bodies. JSON encoding keeps the key.

### Other Services

```go
// Account balance
balance, err := client.Balance.Get(ctx)

// Locations
locations, err := client.Locations.Get(ctx)

// Startup scripts
scripts, err := client.StartupScripts.Get(ctx)
script, err := client.StartupScripts.Create(ctx, verda.CreateStartupScriptRequest{
    Name:   "setup",
    Script: "#!/bin/bash\necho 'Hello'",
})

// Instance types & availability
types, err := client.InstanceTypes.Get(ctx, "USD")
available, err := client.InstanceAvailability.GetInstanceTypeAvailability(ctx, "1V100.6V", false, "")

// Container types (serverless compute pricing)
containerTypes, err := client.ContainerTypes.Get(ctx, "USD")

// Images
images, err := client.Images.Get(ctx)

// Clusters
clusters, err := client.Clusters.Get(ctx)

// Long-term reservation periods
periods, err := client.LongTerm.GetPeriods(ctx)
```

### Error Handling

```go
instances, err := client.Instances.List(ctx, nil)
if err != nil {
    var apiErr *verda.APIError
    if errors.As(err, &apiErr) {
        fmt.Printf("API error %d (%s): %s\n", apiErr.StatusCode, apiErr.Code, apiErr.Message)
    } else {
        fmt.Printf("Request failed: %v\n", err)
    }
}
```

JSON error bodies are decoded into `Code`, `Message` and `Details`. `Code` is empty when the API sends none. A non-JSON body, such as a proxy error page, becomes `Message`.

## Configuration

### Client Options

```go
client, err := verda.NewClient(
    verda.WithClientID("your_client_id"),
    verda.WithClientSecret("your_client_secret"),
    verda.WithBaseURL("https://api.verda.com/v1"),    // optional
    verda.WithAuthBearerToken("token"),               // optional, skip OAuth
    verda.WithDebugLogging(true),                     // optional, enable logging
    verda.WithLogger(customLogger),                   // optional, custom logger
)
```

### Timeouts and Cancellation

Every service method takes a `context.Context`. Its deadline or cancellation also bounds the OAuth token request made on the way, the wait for another goroutine's token request, and retry backoff:

```go
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()

instances, err := client.Instances.List(ctx, nil)
if errors.Is(err, context.DeadlineExceeded) {
    // the call, including authentication, took longer than 30s
}

// To fetch a token directly, use the Context variants
bearer, err := client.Auth.GetBearerTokenContext(ctx)
```

`Authenticate`, `RefreshToken`, `GetValidToken` and `GetBearerToken` are deprecated: they use `context.Background()` and are never canceled. Use `AuthenticateContext`, `RefreshTokenContext`, `GetValidTokenContext` and `GetBearerTokenContext` instead. Custom middleware can read the request's context with `ctx.Context()` on `*verda.RequestContext`.

### Retries

Retries are off by default. Enable them by adding the retry middleware:

```go
client.AddRequestMiddleware(verda.ExponentialBackoffRetryMiddleware(3, 500*time.Millisecond, client.Logger))
```

The middleware retries with exponential backoff (up to 20 seconds, ±50% jitter). Which requests it retries depends on the HTTP method:

| Method | Retried on |
|--------|------------|
| GET, HEAD, OPTIONS | 408, 429, any 5xx, and any transport error (including a connection that drops or a response body that is cut short) |
| POST, PUT, PATCH, DELETE | Only when the request provably did not take effect: a 429 that answers the request as sent, or a dial or DNS failure before anything was written |

Writes are never retried on a 5xx, a 408, a timeout after the request was written, or after a redirect. The API uses PUT for actions such as attaching or resizing a volume, and POST creates resources with server-generated IDs, so a repeat of a request that already succeeded could act twice. For a 429 on a write to be retried, a custom `http.RoundTripper` must set `Response.Request`; without it the SDK cannot tell the 429 answers the original request, so it does not retry.

Other behavior to know:

- A wait never exceeds 30 seconds. A `Retry-After` header (seconds or an HTTP date) on a 429 or 503 raises the wait up to that ceiling, so the cap can be shorter than what the server asked for.
- Retrying stops when the request's context is done. The total time of a call can reach `(retries+1) × HTTPClient.Timeout` plus the waits, so set a context deadline if you need a bound.
- A request with a body is retried only if the body can be sent again (`http.Request.GetBody` is set; `NewRequest` does this for `bytes.Reader`, `strings.Reader` and similar) and it has no trailers.
- Every attempt starts from the request and headers as the retry middleware received them, and middleware added after it runs again for each attempt. A middleware added before it that transforms the body must also update `GetBody` and `ContentLength`, or a retry sends the original bytes.
- GET retries include permanent transport failures such as an untrusted TLS certificate, so a misconfigured base URL fails only after the retries are used up. A redirect that the redirect policy refuses (10 hops, or an error from your `CheckRedirect`) is not retried.
- Retrying a write after a dial failure assumes a transport that fires `httptrace` callbacks and does not retry writes itself, as `net/http.Transport` does. With another transport, set `Response.Request` and avoid retrying writes inside it, or do not rely on write retries.
- If your `http.Client` has a transport that also retries, a failure is retried by both.
- Calls that bypass the middleware chain are not retried: instance create and actions, volume create and clone, SSH key and startup script create, the instance type availability check, and the OAuth token requests.

### Custom Request Middleware

A request middleware wraps the real HTTP call. This also holds when you do not use the retry middleware:

- Every call to `next(ctx)` sends a request, and code after it runs once the response is back. It can no longer change or stop that request. Older SDK versions sent the request only after all middleware had returned, so move header changes and checks before `next(ctx)`.
- For a non-2xx status `next(ctx)` returns an error that wraps the `*APIError`: match it with `errors.As`, not with a type assertion. Wrapping that error does not change what `Do` returns: you still get the response and the `*APIError` itself.
- If a middleware returns its own error after the server answered, `Do` returns the response together with an error that names the status, for example `request middleware failed after the server answered 201`. Service methods return only the error; for a non-2xx answer `errors.As` still finds the `*APIError` in it. The write may have taken effect, so check the server before you repeat it. A value the API shows only once, such as a new inference API key, is lost in that case.
- Set and delete headers with `ctx.Headers.Set` and `ctx.Headers.Del`. If you assign a new map to `ctx.Headers`, the caller's own headers are still sent, but headers set by earlier middleware are lost, including the bearer token.
- Return only after `next(ctx)` has returned. To limit the time of a call, set a deadline on the request's context instead of running `next` in a goroutine.
- If you replace `ctx.Request`, the new request is the one that is sent, including the bearer token.

### Debug Logging

**Optional and disabled by default.** There are two ways to enable detailed debug logging:

#### Option 1: Programmatic (Recommended)

```go
client, _ := verda.NewClient(
    verda.WithDebugLogging(true),
    verda.WithClientID("your_client_id"),
    verda.WithClientSecret("your_client_secret"),
)

// Add detailed debug logging for all requests/responses
verda.AddDetailedDebugLogging(client)
```

#### Option 2: Environment Variable

```bash
export VERDA_DEBUG=true
go run main.go
```

Both methods log request methods, paths, query parameters, headers, JSON bodies, response status codes, and API error details. Known sensitive fields and authentication headers are redacted; non-JSON bodies and non-replayable request bodies are omitted. Query parameters and error details are logged as provided, including non-JSON error content, except on paths that carry secrets (`/token`, `/kubeconfigs`, `/secrets`, `/file-secrets`, `/container-registry-credentials`, `/inference/api-keys` and `/environment-variables`), where error bodies, error text and error codes are omitted and only the status is logged. Errors of other calls that may contain a secret, such as creating a container deployment with environment values, are logged. `WithDebugLogging(true)` also enables basic request timing logs.

Useful for debugging API issues. In production, leave it off.

### Environment Variables

```bash
# Production (default)
export VERDA_CLIENT_ID="your_client_id"
export VERDA_CLIENT_SECRET="your_client_secret"

# API URL (optional, defaults to production)
export VERDA_BASE_URL="https://api.verda.com/v1"

# Debug mode
export VERDA_DEBUG=true
```

### Custom Logger

Implement the `Logger` interface to use your own logging library:

```go
type Logger interface {
    Debug(msg string, args ...interface{})
    Info(msg string, args ...interface{})
    Warn(msg string, args ...interface{})
    Error(msg string, args ...interface{})
}
```

Built-in options:
- `NoOpLogger` (default) - no logging, zero overhead
- `StdLogger` - uses Go's standard library
- `SlogLogger` - structured logging support

```go
slogLogger := verda.NewSlogLogger(true)
client, _ := verda.NewClient(
    verda.WithClientID("your_client_id"),
    verda.WithClientSecret("your_client_secret"),
    verda.WithLogger(slogLogger),
)
```

## Testing

### Unit Tests

No credentials needed, uses mocks:

```bash
make test

# With coverage report
make coverage
open build/coverage.html
```

### Integration Tests

**Warning**: Runs against real API, may incur costs.

```bash
export VERDA_CLIENT_ID="your_client_id"
export VERDA_CLIENT_SECRET="your_client_secret"

make test-integration
```

### Development Commands

```bash
# Setup
make setup            # Install tools and configure hooks

# Testing
make test             # Run unit tests
make test-integration # Run integration tests
make test-smoke       # Run smoke tests (quick CRUD lifecycle)

# Code Quality
make ci               # Run format, lint, and tests
make lint             # Static analysis with golangci-lint
make fmt              # Format code

# Maintenance
make clean            # Clean build artifacts
make mod-tidy         # Clean up dependencies
```

## Contributing

### Setup

```bash
git clone https://github.com/your-username/verdacloud-sdk-go.git
cd verdacloud-sdk-go
make setup
```

This installs `golangci-lint` and sets up pre-commit hooks. If you don't have `pre-commit`, install it:
- macOS: `brew install pre-commit`
- Linux/Windows: `pip install pre-commit`

### Pre-commit Hooks

Pre-commit hooks run automatically before each commit to ensure code quality. **By default, hooks run locally** (no Docker required).

```bash
# Normal commit - runs checks locally
git commit -m "your message"

# Use Docker for checks (if needed)
PRE_COMMIT_USE_DOCKER=1 git commit -m "your message"

# Skip hooks temporarily (not recommended)
git commit --no-verify -m "your message"
```

The hooks check:
- Code formatting (gofmt, goimports)
- Linting (golangci-lint)
- Security checks (gosec, govulncheck)
- Unit tests

### Making Changes

```bash
git checkout -b feature/your-feature
# make changes
git commit -m "feat: add feature"
git push origin feature/your-feature
```

Pre-commit hooks automatically:
- Format code with `gofmt` and `goimports`
- Run `golangci-lint`
- Run unit tests
- Tidy `go.mod`

### Guidelines

- Add tests for new features (maintain >80% coverage)
- Update docs as needed
- Use conventional commits (`feat:`, `fix:`, `docs:`)
- All PRs must pass CI checks

See [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md) for details.

## Examples

Check the [example/](example/) directory for a complete example.

## AI-Assisted Development

This repository includes AI-readable documentation to help any AI assistant quickly understand the codebase:

| File | Purpose |
|------|---------|
| [`AGENTS.md`](AGENTS.md) | Entry point for AI agents — key files, conventions, quick reference |
| [`.ai/SKILL.md`](.ai/SKILL.md) | Full codebase guide — directory structure, architecture, patterns |
| [`.ai/architecture.md`](.ai/architecture.md) | Deep dive — request flow, struct layouts, middleware, auth, errors |

Works with Cursor, Copilot, Codex, Claude Code, and any tool that reads repository context files.

## License

Apache License 2.0 - see [LICENSE](LICENSE) for details.

## Links

- **Website**: [verda.com](https://verda.com)
- **API Docs**: [api.verda.com/v1/docs](https://api.verda.com/v1/docs)
- **Support**: [support@verda.com](mailto:support@verda.com)

---

Previously known as DataCrunch. Same team, same service, new name.
