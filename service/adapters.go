package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	computecontainer "github.com/GoCodeAlone/workflow-plugin-compute-container/container"
	core "github.com/GoCodeAlone/workflow-plugin-compute-core/protocol"
)

const (
	ServiceSandboxedContainerProviderName     = "service-sandboxed-container"
	NodeServiceSandboxedContainerProviderName = "node-service-sandboxed-container"
	SandboxedServiceOperationRun              = "run-sandboxed-service"
)

type ServiceRunResult = core.RuntimeServiceResult

type SandboxedServiceRuntimeInvocation struct {
	Request         core.RuntimeExecutionRequest
	Image           string
	Command         []string
	RuntimeScope    computecontainer.ContainerRuntimeScope
	Workspace       string
	Network         string
	DataMounts      []computecontainer.SandboxMount
	Timeout         time.Duration
	TimeoutLimitHit string
}

type SandboxedServiceInvocationOptions struct {
	TaskID          string
	LeaseID         string
	Image           string
	Command         []string
	RuntimeScope    computecontainer.ContainerRuntimeScope
	Workspace       string
	Network         string
	DataMounts      []computecontainer.SandboxMount
	Timeout         time.Duration
	TimeoutLimitHit string
	Workload        core.WorkloadSpec
	ResolvedEnv     map[string]string
	Limits          core.ResourceLimits
}

type SandboxedServiceRuntime interface {
	RunSandboxedService(context.Context, SandboxedServiceRuntimeInvocation) (ServiceRunResult, error)
}

type SandboxRuntimeServiceAdapter struct {
	Runtime computecontainer.SandboxRuntime
}

type RuntimeAdapterCatalogDocument struct {
	Version                   string                       `json:"version"`
	ProtocolVersion           string                       `json:"protocol_version"`
	Adapters                  []RuntimeAdapterCatalogEntry `json:"adapters"`
	HostOwnedResponsibilities []string                     `json:"host_owned_responsibilities"`
}

func (d RuntimeAdapterCatalogDocument) Validate() error {
	var errs []error
	if d.Version == "" {
		errs = append(errs, errors.New("version is required"))
	}
	if d.ProtocolVersion != core.Version {
		errs = append(errs, fmt.Errorf("protocol_version = %q, want %q", d.ProtocolVersion, core.Version))
	}
	if len(d.Adapters) == 0 {
		errs = append(errs, errors.New("at least one adapter is required"))
	}
	for i, adapter := range d.Adapters {
		if err := adapter.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("adapters[%d]: %w", i, err))
		}
	}
	if len(d.HostOwnedResponsibilities) == 0 {
		errs = append(errs, errors.New("host_owned_responsibilities is required"))
	}
	return errors.Join(errs...)
}

type RuntimeAdapterCatalogEntry struct {
	AdapterID           string                      `json:"adapter_id"`
	Operation           string                      `json:"operation"`
	Kinds               []core.RuntimeAdapterKind   `json:"kinds"`
	WorkloadKinds       []core.WorkloadKind         `json:"workload_kinds"`
	RuntimeProfiles     []core.RuntimeProfile       `json:"runtime_profiles"`
	WorkspacePolicy     core.RuntimeWorkspacePolicy `json:"workspace_policy"`
	ConformanceProfiles []string                    `json:"conformance_profiles"`
}

func (e RuntimeAdapterCatalogEntry) Validate() error {
	var errs []error
	if e.AdapterID == "" {
		errs = append(errs, errors.New("adapter_id is required"))
	}
	if e.Operation == "" {
		errs = append(errs, errors.New("operation is required"))
	}
	if len(e.Kinds) == 0 {
		errs = append(errs, errors.New("kinds is required"))
	}
	if len(e.WorkloadKinds) == 0 {
		errs = append(errs, errors.New("workload_kinds is required"))
	}
	if len(e.RuntimeProfiles) == 0 {
		errs = append(errs, errors.New("runtime_profiles is required"))
	}
	if e.WorkspacePolicy == "" {
		errs = append(errs, errors.New("workspace_policy is required"))
	}
	if len(e.ConformanceProfiles) == 0 {
		errs = append(errs, errors.New("conformance_profiles is required"))
	}
	return errors.Join(errs...)
}

func (e RuntimeAdapterCatalogEntry) Contract(descriptor core.RuntimeDescriptor) core.RuntimeAdapterContract {
	if descriptor.Name == "" {
		descriptor.Name = e.AdapterID
	}
	return core.RuntimeAdapterContract{
		ProtocolVersion:     core.Version,
		AdapterID:           e.AdapterID,
		Descriptor:          descriptor,
		Kinds:               slices.Clone(e.Kinds),
		WorkloadKinds:       slices.Clone(e.WorkloadKinds),
		RuntimeProfiles:     slices.Clone(e.RuntimeProfiles),
		WorkspacePolicy:     e.WorkspacePolicy,
		ConformanceProfiles: slices.Clone(e.ConformanceProfiles),
	}
}

func NewSandboxedServiceInvocation(opts SandboxedServiceInvocationOptions) (SandboxedServiceRuntimeInvocation, error) {
	switch opts.Workload.Kind {
	case core.WorkloadService, core.WorkloadNodeService:
	default:
		return SandboxedServiceRuntimeInvocation{}, fmt.Errorf("workload kind %q is not supported by sandboxed-service runtime", opts.Workload.Kind)
	}
	if strings.TrimSpace(opts.Image) == "" {
		return SandboxedServiceRuntimeInvocation{}, errors.New("image is required")
	}
	if err := opts.Workload.Validate(); err != nil {
		return SandboxedServiceRuntimeInvocation{}, err
	}
	payload := serviceRuntimePayload(opts.Workload, opts.Image, opts.Command)
	input, err := json.Marshal(payload)
	if err != nil {
		return SandboxedServiceRuntimeInvocation{}, fmt.Errorf("marshal sandboxed-service runtime input: %w", err)
	}
	runtimeReq := core.RuntimeExecutionRequest{
		ProtocolVersion: core.Version,
		TaskID:          opts.TaskID,
		LeaseID:         opts.LeaseID,
		WorkloadKind:    opts.Workload.Kind,
		Operation:       SandboxedServiceOperationRun,
		Input:           input,
		Env:             cloneStringMap(opts.ResolvedEnv),
		Limits:          opts.Limits,
	}
	if err := runtimeReq.Validate(); err != nil {
		return SandboxedServiceRuntimeInvocation{}, err
	}
	return SandboxedServiceRuntimeInvocation{
		Request:         runtimeReq,
		Image:           opts.Image,
		Command:         slices.Clone(opts.Command),
		RuntimeScope:    cloneContainerRuntimeScope(opts.RuntimeScope),
		Workspace:       opts.Workspace,
		Network:         firstNonEmpty(opts.Network, computecontainer.SandboxNetworkNone),
		DataMounts:      slices.Clone(opts.DataMounts),
		Timeout:         defaultDuration(opts.Timeout, time.Minute),
		TimeoutLimitHit: firstNonEmpty(opts.TimeoutLimitHit, "timeout"),
	}, nil
}

func (a SandboxRuntimeServiceAdapter) RunSandboxedService(ctx context.Context, invocation SandboxedServiceRuntimeInvocation) (ServiceRunResult, error) {
	if a.Runtime == nil {
		return ServiceRunResult{}, errors.New("sandbox runtime is required")
	}
	if err := invocation.Request.Validate(); err != nil {
		return ServiceRunResult{}, err
	}
	switch invocation.Request.WorkloadKind {
	case core.WorkloadService, core.WorkloadNodeService:
	default:
		return ServiceRunResult{}, fmt.Errorf("workload kind %q is not supported by sandboxed-service runtime", invocation.Request.WorkloadKind)
	}
	if invocation.Request.Operation != SandboxedServiceOperationRun {
		return ServiceRunResult{}, fmt.Errorf("operation %q is not supported by sandboxed-service runtime", invocation.Request.Operation)
	}
	if strings.TrimSpace(invocation.Image) == "" {
		return ServiceRunResult{}, errors.New("image is required")
	}
	if len(invocation.Request.Input) == 0 {
		return ServiceRunResult{}, errors.New("sandboxed-service runtime input is required")
	}
	var workload core.WorkloadSpec
	if err := json.Unmarshal(invocation.Request.Input, &workload); err != nil {
		return ServiceRunResult{}, fmt.Errorf("decode sandboxed-service runtime input: %w", err)
	}
	if workload.Kind != invocation.Request.WorkloadKind {
		return ServiceRunResult{}, fmt.Errorf("runtime input kind %q does not match request kind %q", workload.Kind, invocation.Request.WorkloadKind)
	}
	if err := validateRuntimePayload(workload, invocation.Image, invocation.Command); err != nil {
		return ServiceRunResult{}, err
	}
	if err := a.Runtime.Available(ctx); err != nil {
		return ServiceRunResult{}, fmt.Errorf("sandbox runtime unavailable: %w", err)
	}
	timeout := defaultDuration(invocation.Timeout, time.Minute)
	timeoutLimitHit := firstNonEmpty(invocation.TimeoutLimitHit, "timeout")
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	started := time.Now().UTC()
	sandboxReq := computecontainer.SandboxRunRequest{
		Image:        invocation.Image,
		Command:      slices.Clone(invocation.Command),
		RuntimeScope: cloneContainerRuntimeScope(invocation.RuntimeScope),
		Workspace:    invocation.Workspace,
		WorkingDir:   ".",
		Env:          cloneStringMap(invocation.Request.Env),
		Network:      firstNonEmpty(invocation.Network, computecontainer.SandboxNetworkNone),
		DataMounts:   slices.Clone(invocation.DataMounts),
		Timeout:      timeout,
		Limits:       invocation.Request.Limits,
	}
	result, err := a.Runtime.Run(runCtx, sandboxReq)
	finished := time.Now().UTC()
	out := ServiceRunResult{
		StartedAt:   started,
		FinishedAt:  finished,
		RequestHash: serviceRequestHash(invocation, sandboxReq),
		ResponseHash: core.CanonicalHash(struct {
			ExitCode       int
			Stdout, Stderr []byte
		}{ExitCode: result.ExitCode, Stdout: result.Stdout, Stderr: result.Stderr}),
		ResourceUsage: result.ResourceUsage,
		SLOEvidence: core.SLOEvidence{
			LatencyMillis: maxInt64(1, finished.Sub(started).Milliseconds()),
			StatusCode:    200,
			DeadlineMS:    timeout.Milliseconds(),
			Healthy:       true,
		},
	}
	if out.ResourceUsage.WorkspaceBytes == 0 && invocation.Workspace != "" {
		out.ResourceUsage.WorkspaceBytes = computecontainer.DirectorySize(invocation.Workspace)
	}
	if runCtx.Err() != nil {
		out.SLOEvidence.StatusCode = 504
		out.SLOEvidence.Healthy = false
		out.ResourceUsage.LimitHit = timeoutLimitHit
		return out, fmt.Errorf("sandboxed service timed out after %s: %w", timeout, runCtx.Err())
	}
	if err != nil {
		out.SLOEvidence.StatusCode = 500
		out.SLOEvidence.Healthy = false
		return out, err
	}
	return out, nil
}

func ServiceSandboxedContainerContract(descriptor core.RuntimeDescriptor) core.RuntimeAdapterContract {
	if descriptor.Name == "" {
		descriptor.Name = ServiceSandboxedContainerProviderName
	}
	return core.RuntimeAdapterContract{
		ProtocolVersion:     core.Version,
		AdapterID:           ServiceSandboxedContainerProviderName,
		Descriptor:          descriptor,
		Kinds:               []core.RuntimeAdapterKind{core.RuntimeAdapterServiceRun},
		WorkloadKinds:       []core.WorkloadKind{core.WorkloadService},
		RuntimeProfiles:     []core.RuntimeProfile{core.RuntimeProfileServiceOCI},
		WorkspacePolicy:     core.RuntimeWorkspaceOptional,
		ConformanceProfiles: []string{"service-oci-v1"},
	}
}

func NodeServiceSandboxedContainerContract(descriptor core.RuntimeDescriptor) core.RuntimeAdapterContract {
	if descriptor.Name == "" {
		descriptor.Name = NodeServiceSandboxedContainerProviderName
	}
	return core.RuntimeAdapterContract{
		ProtocolVersion:     core.Version,
		AdapterID:           NodeServiceSandboxedContainerProviderName,
		Descriptor:          descriptor,
		Kinds:               []core.RuntimeAdapterKind{core.RuntimeAdapterServiceRun},
		WorkloadKinds:       []core.WorkloadKind{core.WorkloadNodeService},
		RuntimeProfiles:     []core.RuntimeProfile{core.RuntimeProfileServiceOCI},
		WorkspacePolicy:     core.RuntimeWorkspaceOptional,
		ConformanceProfiles: []string{"node-service-oci-v1"},
	}
}

func serviceRuntimePayload(workload core.WorkloadSpec, image string, command []string) core.WorkloadSpec {
	out := workload
	if workload.Service != nil {
		service := *workload.Service
		service.ImageRef = image
		service.Command = slices.Clone(command)
		service.ComponentRef = ""
		service.ComponentDigest = ""
		service.Env = nil
		service.Files = nil
		service.Ingress = core.IngressPolicy{}
		service.DataDirRef = ""
		service.DataMountPath = ""
		out.Service = &service
	}
	if workload.NodeService != nil {
		node := *workload.NodeService
		node.ImageRef = image
		node.Command = slices.Clone(command)
		node.ComponentRef = ""
		node.ComponentDigest = ""
		node.Env = nil
		node.RPCSecretRef = ""
		node.PeerPolicy = core.PeerPolicy{}
		node.DataDirRef = ""
		node.ArtifactRefs = nil
		out.NodeService = &node
	}
	return out
}

func validateRuntimePayload(workload core.WorkloadSpec, image string, command []string) error {
	switch workload.Kind {
	case core.WorkloadService:
		if workload.Service == nil {
			return errors.New("service workload is required")
		}
		return validateRuntimeServicePayload(*workload.Service, image, command)
	case core.WorkloadNodeService:
		if workload.NodeService == nil {
			return errors.New("node_service workload is required")
		}
		return validateRuntimeNodeServicePayload(*workload.NodeService, image, command)
	default:
		return fmt.Errorf("workload kind %q is not supported by sandboxed-service runtime", workload.Kind)
	}
}

func validateRuntimeServicePayload(workload core.ServiceWorkload, image string, command []string) error {
	var errs []error
	if err := validateResolvedImage("service image_ref", workload.ImageRef); err != nil {
		errs = append(errs, err)
	}
	if workload.ImageRef != image {
		errs = append(errs, errors.New("service image_ref must match sandbox image"))
	}
	if !slices.Equal(workload.Command, command) {
		errs = append(errs, errors.New("service command must match sandbox command"))
	}
	if workload.ComponentRef != "" || workload.ComponentDigest != "" {
		errs = append(errs, errors.New("component refs must be resolved before runtime invocation"))
	}
	if len(workload.Env) != 0 || len(workload.Files) != 0 {
		errs = append(errs, errors.New("env and files refs must be resolved before runtime invocation"))
	}
	if !isZeroIngressPolicy(workload.Ingress) {
		errs = append(errs, errors.New("ingress policy must stay host-owned"))
	}
	if workload.DataDirRef != "" || workload.DataMountPath != "" {
		errs = append(errs, errors.New("data volume refs must be resolved before runtime invocation"))
	}
	for i, port := range workload.Ports {
		if err := port.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("ports[%d]: %w", i, err))
		}
	}
	if workload.HealthCheck.IsZero() {
		errs = append(errs, errors.New("health_check is required"))
	} else if err := workload.HealthCheck.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("health_check: %w", err))
	}
	if err := workload.StatusProbe.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("status_probe: %w", err))
	}
	return errors.Join(errs...)
}

func validateRuntimeNodeServicePayload(workload core.NodeServiceWorkload, image string, command []string) error {
	var errs []error
	if err := validateResolvedImage("node_service image_ref", workload.ImageRef); err != nil {
		errs = append(errs, err)
	}
	if workload.ImageRef != image {
		errs = append(errs, errors.New("node_service image_ref must match sandbox image"))
	}
	if !slices.Equal(workload.Command, command) {
		errs = append(errs, errors.New("node_service command must match sandbox command"))
	}
	if strings.TrimSpace(workload.Chain) == "" {
		errs = append(errs, errors.New("chain is required"))
	}
	if strings.TrimSpace(workload.Network) == "" {
		errs = append(errs, errors.New("network is required"))
	}
	if workload.ComponentRef != "" || workload.ComponentDigest != "" {
		errs = append(errs, errors.New("component refs must be resolved before runtime invocation"))
	}
	if len(workload.Env) != 0 || workload.RPCSecretRef != "" {
		errs = append(errs, errors.New("secret refs must be resolved before runtime invocation"))
	}
	if !isZeroPeerPolicy(workload.PeerPolicy) {
		errs = append(errs, errors.New("peer policy must stay host-owned"))
	}
	if workload.DataDirRef != "" || len(workload.ArtifactRefs) != 0 {
		errs = append(errs, errors.New("data and artifact refs must be resolved before runtime invocation"))
	}
	if workload.HealthCheck.IsZero() {
		errs = append(errs, errors.New("health_check is required"))
	} else if err := workload.HealthCheck.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("health_check: %w", err))
	}
	for i, arg := range workload.Command {
		if strings.TrimSpace(arg) == "" {
			errs = append(errs, fmt.Errorf("command[%d] is required", i))
		}
	}
	return errors.Join(errs...)
}

func validateResolvedImage(name, image string) error {
	if strings.TrimSpace(image) == "" {
		return fmt.Errorf("%s is required", name)
	}
	if strings.TrimSpace(image) != image || strings.ContainsAny(image, "\t\r\n \x00") {
		return fmt.Errorf("%s must not contain whitespace or NUL", name)
	}
	return nil
}

func isZeroIngressPolicy(policy core.IngressPolicy) bool {
	return policy.Mode == "" && len(policy.AllowedCIDRs) == 0 && !policy.AuthRequired
}

func isZeroPeerPolicy(policy core.PeerPolicy) bool {
	return policy.Mode == "" && len(policy.AllowedPeers) == 0 && len(policy.EgressAllowlist) == 0
}

func serviceRequestHash(invocation SandboxedServiceRuntimeInvocation, sandboxReq computecontainer.SandboxRunRequest) string {
	return core.CanonicalHash(struct {
		Request struct {
			ProtocolVersion string
			TaskID          string
			LeaseID         string
			WorkloadKind    core.WorkloadKind
			Operation       string
			Input           json.RawMessage
			EnvKeys         []string
			Limits          core.ResourceLimits
		}
		Sandbox struct {
			Image        string
			Command      []string
			RuntimeScope computecontainer.ContainerRuntimeScope
			Workspace    string
			WorkingDir   string
			Network      string
			DataMounts   []computecontainer.SandboxMount
			Timeout      time.Duration
		}
	}{
		Request: struct {
			ProtocolVersion string
			TaskID          string
			LeaseID         string
			WorkloadKind    core.WorkloadKind
			Operation       string
			Input           json.RawMessage
			EnvKeys         []string
			Limits          core.ResourceLimits
		}{
			ProtocolVersion: invocation.Request.ProtocolVersion,
			TaskID:          invocation.Request.TaskID,
			LeaseID:         invocation.Request.LeaseID,
			WorkloadKind:    invocation.Request.WorkloadKind,
			Operation:       invocation.Request.Operation,
			Input:           invocation.Request.Input,
			EnvKeys:         sortedStringMapKeys(invocation.Request.Env),
			Limits:          invocation.Request.Limits,
		},
		Sandbox: struct {
			Image        string
			Command      []string
			RuntimeScope computecontainer.ContainerRuntimeScope
			Workspace    string
			WorkingDir   string
			Network      string
			DataMounts   []computecontainer.SandboxMount
			Timeout      time.Duration
		}{
			Image:        sandboxReq.Image,
			Command:      slices.Clone(sandboxReq.Command),
			RuntimeScope: cloneContainerRuntimeScope(sandboxReq.RuntimeScope),
			Workspace:    sandboxReq.Workspace,
			WorkingDir:   sandboxReq.WorkingDir,
			Network:      sandboxReq.Network,
			DataMounts:   slices.Clone(sandboxReq.DataMounts),
			Timeout:      sandboxReq.Timeout,
		},
	})
}

func sortedStringMapKeys(values map[string]string) []string {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func cloneContainerRuntimeScope(scope computecontainer.ContainerRuntimeScope) computecontainer.ContainerRuntimeScope {
	return computecontainer.ContainerRuntimeScope{Args: slices.Clone(scope.Args)}
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func defaultDuration(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}
