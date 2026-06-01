package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	computecontainer "github.com/GoCodeAlone/workflow-plugin-compute-container/container"
	core "github.com/GoCodeAlone/workflow-plugin-compute-core/protocol"
)

func TestNewSandboxedServiceInvocationBuildsStrictRuntimeRequest(t *testing.T) {
	workload := core.WorkloadSpec{
		Kind: core.WorkloadService,
		Service: &core.ServiceWorkload{
			ImageRef: "ghcr.io/gocodealone/service@sha256:" + strings.Repeat("a", 64),
			Command:  []string{"serve", "--port", "8080"},
			Ports:    []core.ServicePort{{Name: "http", Port: 8080, Protocol: "http"}},
			HealthCheck: core.HealthCheck{
				Kind:            "command",
				Command:         []string{"curl", "-fsS", "http://127.0.0.1:8080/healthz"},
				IntervalSeconds: 5,
				TimeoutSeconds:  2,
			},
			Ingress: core.IngressPolicy{Mode: "private", AuthRequired: true},
			Env:     []core.EnvRef{{Name: "PORT", ValueRef: "config://service/port"}},
			Files: []core.WorkloadFileRef{{
				Path:      "secret.txt",
				SecretRef: "secret://service/secret",
			}},
		},
	}
	invocation, err := NewSandboxedServiceInvocation(SandboxedServiceInvocationOptions{
		TaskID:          "task-1",
		LeaseID:         "lease-1",
		Image:           "local/service:runtime",
		Command:         []string{"serve", "--port", "8080"},
		RuntimeScope:    computecontainer.ContainerRuntimeScope{Args: []string{"--namespace", "wfcompute"}},
		Workspace:       "/tmp/work",
		Network:         "none",
		DataMounts:      []computecontainer.SandboxMount{{HostPath: "/tmp/data", ContainerPath: "/data", RequiredPrefix: "/tmp"}},
		Timeout:         2 * time.Second,
		TimeoutLimitHit: "runtime",
		Workload:        workload,
		ResolvedEnv:     map[string]string{"PORT": "8080"},
		Limits:          core.ResourceLimits{RuntimeSeconds: 2, OutputBytes: 4096},
	})
	if err != nil {
		t.Fatalf("new invocation: %v", err)
	}
	if invocation.Request.ProtocolVersion != core.Version || invocation.Request.TaskID != "task-1" || invocation.Request.LeaseID != "lease-1" {
		t.Fatalf("request identity = %+v", invocation.Request)
	}
	if invocation.Request.WorkloadKind != core.WorkloadService || invocation.Request.Operation != SandboxedServiceOperationRun {
		t.Fatalf("request kind/operation = %q/%q", invocation.Request.WorkloadKind, invocation.Request.Operation)
	}
	if invocation.Request.Env["PORT"] != "8080" || invocation.Request.Limits.OutputBytes != 4096 {
		t.Fatalf("env/limits not propagated: %+v", invocation.Request)
	}
	var decoded core.WorkloadSpec
	if err := json.Unmarshal(invocation.Request.Input, &decoded); err != nil {
		t.Fatalf("decode input: %v", err)
	}
	if decoded.Kind != core.WorkloadService || decoded.Service == nil || decoded.Service.ImageRef != "local/service:runtime" {
		t.Fatalf("runtime input = %+v", decoded)
	}
	if len(decoded.Service.Env) != 0 || len(decoded.Service.Files) != 0 {
		t.Fatalf("runtime input leaked unresolved refs: %+v", decoded.Service)
	}
	if decoded.Service.Ingress.Mode != "" || decoded.Service.ComponentRef != "" || decoded.Service.DataDirRef != "" {
		t.Fatalf("runtime input leaked host-owned service fields: %+v", decoded.Service)
	}
	if !slices.Equal(invocation.Command, []string{"serve", "--port", "8080"}) {
		t.Fatalf("command = %+v", invocation.Command)
	}
	invocation.Command[0] = "mutated"
	if workload.Service.Command[0] != "serve" {
		t.Fatalf("invocation leaked command slice into workload: %+v", workload.Service.Command)
	}
}

func TestSandboxRuntimeServiceAdapterRunsSandboxedService(t *testing.T) {
	runtime := &recordingSandboxRuntime{
		result: computecontainer.SandboxRunResult{
			ExitCode: 0,
			Stdout:   []byte("ok"),
			ResourceUsage: core.ResourceUsage{
				OutputBytes: 2,
			},
		},
	}
	invocation, err := NewSandboxedServiceInvocation(SandboxedServiceInvocationOptions{
		TaskID:    "task-1",
		LeaseID:   "lease-1",
		Image:     "local/service:runtime",
		Command:   []string{"serve"},
		Workspace: t.TempDir(),
		Network:   "none",
		Workload: core.WorkloadSpec{
			Kind: core.WorkloadService,
			Service: &core.ServiceWorkload{
				ImageRef: "ghcr.io/gocodealone/service@sha256:" + strings.Repeat("a", 64),
				Command:  []string{"serve"},
				HealthCheck: core.HealthCheck{
					Kind:            "command",
					Command:         []string{"service", "status"},
					IntervalSeconds: 5,
					TimeoutSeconds:  2,
				},
				Ingress: core.IngressPolicy{Mode: "none"},
			},
		},
		Limits: core.ResourceLimits{RuntimeSeconds: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := (SandboxRuntimeServiceAdapter{Runtime: runtime}).RunSandboxedService(context.Background(), invocation)
	if err != nil {
		t.Fatalf("run service: %v", err)
	}
	if !runtime.availableCalled || !runtime.called {
		t.Fatalf("runtime was not used: %+v", runtime)
	}
	if runtime.request.Image != "local/service:runtime" || runtime.request.WorkingDir != "." || runtime.request.Network != "none" {
		t.Fatalf("sandbox request = %+v", runtime.request)
	}
	if result.RequestHash == "" || result.ResponseHash == "" || !result.SLOEvidence.Healthy {
		t.Fatalf("service result missing evidence: %+v", result)
	}
}

func TestNewSandboxedServiceInvocationBuildsNodeServiceRequest(t *testing.T) {
	workload := validNodeServiceWorkload()
	invocation, err := NewSandboxedServiceInvocation(SandboxedServiceInvocationOptions{
		TaskID:      "task-node",
		LeaseID:     "lease-node",
		Image:       "local/node:runtime",
		Command:     []string{"node", "--network", "sepolia"},
		Workload:    workload,
		ResolvedEnv: map[string]string{"RPC_TOKEN": "secret-value"},
		Limits:      core.ResourceLimits{RuntimeSeconds: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	if invocation.Request.WorkloadKind != core.WorkloadNodeService {
		t.Fatalf("workload kind = %q", invocation.Request.WorkloadKind)
	}
	var decoded core.WorkloadSpec
	if err := json.Unmarshal(invocation.Request.Input, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.NodeService == nil || len(decoded.NodeService.Env) != 0 {
		t.Fatalf("node-service payload leaked unresolved env refs: %+v", decoded.NodeService)
	}
	if decoded.NodeService.RPCSecretRef != "" {
		t.Fatalf("node-service payload leaked rpc secret ref: %+v", decoded.NodeService)
	}
	if invocation.Request.Env["RPC_TOKEN"] != "secret-value" {
		t.Fatalf("resolved env not propagated: %+v", invocation.Request.Env)
	}
}

func TestSandboxRuntimeServiceAdapterRunsNodeServiceWithoutSecretRefs(t *testing.T) {
	runtime := &recordingSandboxRuntime{
		result: computecontainer.SandboxRunResult{ExitCode: 0, Stdout: []byte("node-ok")},
	}
	invocation, err := NewSandboxedServiceInvocation(SandboxedServiceInvocationOptions{
		TaskID:      "task-node",
		LeaseID:     "lease-node",
		Image:       "local/node:runtime",
		Command:     []string{"node", "--network", "sepolia"},
		Workspace:   t.TempDir(),
		Workload:    validNodeServiceWorkload(),
		ResolvedEnv: map[string]string{"RPC_TOKEN": "secret-value"},
		Limits:      core.ResourceLimits{RuntimeSeconds: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := (SandboxRuntimeServiceAdapter{Runtime: runtime}).RunSandboxedService(context.Background(), invocation)
	if err != nil {
		t.Fatalf("run node service: %v", err)
	}
	if runtime.request.Env["RPC_TOKEN"] != "secret-value" {
		t.Fatalf("resolved secret env not passed to runtime: %+v", runtime.request.Env)
	}
	if result.RequestHash == "" || result.ResponseHash == "" || !result.SLOEvidence.Healthy {
		t.Fatalf("node-service result missing evidence: %+v", result)
	}
}

func TestSandboxRuntimeServiceAdapterReportsTimeoutEvidence(t *testing.T) {
	invocation, err := NewSandboxedServiceInvocation(SandboxedServiceInvocationOptions{
		TaskID:      "task-timeout",
		LeaseID:     "lease-timeout",
		Image:       "local/service:runtime",
		Command:     []string{"serve"},
		Workspace:   t.TempDir(),
		Timeout:     time.Nanosecond,
		Workload:    validHeadlessServiceWorkload(),
		Limits:      core.ResourceLimits{RuntimeSeconds: 1},
		ResolvedEnv: map[string]string{"MODE": "timeout"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := (SandboxRuntimeServiceAdapter{Runtime: blockingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout not reported: %v", err)
	}
	if result.SLOEvidence.StatusCode != 504 || result.SLOEvidence.Healthy {
		t.Fatalf("timeout evidence = %+v", result.SLOEvidence)
	}
	if result.ResourceUsage.LimitHit != "timeout" {
		t.Fatalf("limit hit = %q", result.ResourceUsage.LimitHit)
	}
}

func TestSandboxRuntimeServiceAdapterRejectsWrongWorkloadKind(t *testing.T) {
	invocation := SandboxedServiceRuntimeInvocation{
		Request: core.RuntimeExecutionRequest{
			ProtocolVersion: core.Version,
			TaskID:          "task-1",
			LeaseID:         "lease-1",
			WorkloadKind:    core.WorkloadCommand,
			Operation:       SandboxedServiceOperationRun,
			Input:           json.RawMessage(`{"kind":"command"}`),
		},
		Workspace: t.TempDir(),
	}
	_, err := (SandboxRuntimeServiceAdapter{Runtime: &recordingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("wrong workload kind accepted: %v", err)
	}
}

func TestSandboxRuntimeServiceAdapterRejectsEmptyImage(t *testing.T) {
	workload := validHeadlessServiceWorkload()
	input, err := json.Marshal(workload)
	if err != nil {
		t.Fatal(err)
	}
	invocation := SandboxedServiceRuntimeInvocation{
		Request: core.RuntimeExecutionRequest{
			ProtocolVersion: core.Version,
			TaskID:          "task-1",
			LeaseID:         "lease-1",
			WorkloadKind:    core.WorkloadService,
			Operation:       SandboxedServiceOperationRun,
			Input:           input,
		},
		Workspace: t.TempDir(),
	}
	_, err = (SandboxRuntimeServiceAdapter{Runtime: &recordingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "image") {
		t.Fatalf("empty image accepted: %v", err)
	}
}

func TestSandboxRuntimeServiceAdapterRejectsDirtyDirectPayload(t *testing.T) {
	workload := validHeadlessServiceWorkload()
	workload.Service.ComponentRef = "provider://workflow-plugin-compute-service/service-runtime"
	workload.Service.ComponentDigest = "sha256:" + strings.Repeat("c", 64)
	workload.Service.Ingress = core.IngressPolicy{Mode: "private", AuthRequired: true}
	workload.Service.Env = []core.EnvRef{{Name: "PORT", ValueRef: "config://service/port"}}
	input, err := json.Marshal(workload)
	if err != nil {
		t.Fatal(err)
	}
	invocation := SandboxedServiceRuntimeInvocation{
		Request: core.RuntimeExecutionRequest{
			ProtocolVersion: core.Version,
			TaskID:          "task-1",
			LeaseID:         "lease-1",
			WorkloadKind:    core.WorkloadService,
			Operation:       SandboxedServiceOperationRun,
			Input:           input,
		},
		Image:     "local/service:runtime",
		Command:   []string{"serve"},
		Workspace: t.TempDir(),
	}
	_, err = (SandboxRuntimeServiceAdapter{Runtime: &recordingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "resolved before runtime invocation") {
		t.Fatalf("dirty direct payload accepted: %v", err)
	}
}

func TestSandboxRuntimeServiceAdapterRejectsPayloadSandboxMismatch(t *testing.T) {
	workload := validHeadlessServiceWorkload()
	input, err := json.Marshal(workload)
	if err != nil {
		t.Fatal(err)
	}
	invocation := SandboxedServiceRuntimeInvocation{
		Request: core.RuntimeExecutionRequest{
			ProtocolVersion: core.Version,
			TaskID:          "task-1",
			LeaseID:         "lease-1",
			WorkloadKind:    core.WorkloadService,
			Operation:       SandboxedServiceOperationRun,
			Input:           input,
		},
		Image:     "other/service:runtime",
		Command:   []string{"different"},
		Workspace: t.TempDir(),
	}
	_, err = (SandboxRuntimeServiceAdapter{Runtime: &recordingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "must match sandbox") {
		t.Fatalf("payload/sandbox mismatch accepted: %v", err)
	}
}

func TestSandboxRuntimeServiceAdapterRejectsSemanticallyIncompletePayload(t *testing.T) {
	workload := validNodeServiceWorkload()
	workload.NodeService.ImageRef = "local/node:runtime"
	workload.NodeService.Command = []string{"node"}
	workload.NodeService.Chain = ""
	workload.NodeService.Network = ""
	workload.NodeService.RPCSecretRef = ""
	workload.NodeService.PeerPolicy = core.PeerPolicy{}
	workload.NodeService.DataDirRef = ""
	input, err := json.Marshal(workload)
	if err != nil {
		t.Fatal(err)
	}
	invocation := SandboxedServiceRuntimeInvocation{
		Request: core.RuntimeExecutionRequest{
			ProtocolVersion: core.Version,
			TaskID:          "task-1",
			LeaseID:         "lease-1",
			WorkloadKind:    core.WorkloadNodeService,
			Operation:       SandboxedServiceOperationRun,
			Input:           input,
		},
		Image:     "local/node:runtime",
		Command:   []string{"node"},
		Workspace: t.TempDir(),
	}
	_, err = (SandboxRuntimeServiceAdapter{Runtime: &recordingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "chain is required") || !strings.Contains(err.Error(), "network is required") {
		t.Fatalf("semantically incomplete payload accepted: %v", err)
	}
}

func TestSandboxRuntimeServiceAdapterRejectsWrongOperation(t *testing.T) {
	workload := core.WorkloadSpec{
		Kind: core.WorkloadService,
		Service: &core.ServiceWorkload{
			ImageRef: "ghcr.io/gocodealone/service@sha256:" + strings.Repeat("a", 64),
			Command:  []string{"serve"},
			HealthCheck: core.HealthCheck{
				Kind:            "command",
				Command:         []string{"service", "status"},
				IntervalSeconds: 5,
				TimeoutSeconds:  2,
			},
			Ingress: core.IngressPolicy{Mode: "none"},
		},
	}
	input, err := json.Marshal(workload)
	if err != nil {
		t.Fatal(err)
	}
	invocation := SandboxedServiceRuntimeInvocation{
		Request: core.RuntimeExecutionRequest{
			ProtocolVersion: core.Version,
			TaskID:          "task-1",
			LeaseID:         "lease-1",
			WorkloadKind:    core.WorkloadService,
			Operation:       "other-operation",
			Input:           input,
		},
		Image:     "local/service:runtime",
		Command:   []string{"serve"},
		Workspace: t.TempDir(),
	}
	_, err = (SandboxRuntimeServiceAdapter{Runtime: &recordingSandboxRuntime{}}).RunSandboxedService(context.Background(), invocation)
	if err == nil || !strings.Contains(err.Error(), "operation") {
		t.Fatalf("wrong operation accepted: %v", err)
	}
}

func TestRuntimeAdapterContractsDescribeServiceAdapters(t *testing.T) {
	descriptor := core.RuntimeDescriptor{
		Name:                  ServiceSandboxedContainerProviderName,
		Version:               "v1.0.0",
		ExecutionSecurityTier: core.ExecutionSandboxedContainer,
		ProofTier:             core.ProofArtifactHash,
		ImageDigest:           "sha256:" + strings.Repeat("b", 64),
		RootFSDigest:          "sha256:" + strings.Repeat("c", 64),
	}
	service := ServiceSandboxedContainerContract(descriptor)
	if service.AdapterID != ServiceSandboxedContainerProviderName {
		t.Fatalf("service adapter id = %q", service.AdapterID)
	}
	if !slices.Equal(service.Kinds, []core.RuntimeAdapterKind{core.RuntimeAdapterServiceRun}) {
		t.Fatalf("service adapter kinds = %+v", service.Kinds)
	}
	if !slices.Equal(service.WorkloadKinds, []core.WorkloadKind{core.WorkloadService}) {
		t.Fatalf("service workload kinds = %+v", service.WorkloadKinds)
	}
	if !slices.Equal(service.RuntimeProfiles, []core.RuntimeProfile{core.RuntimeProfileServiceOCI}) {
		t.Fatalf("service runtime profiles = %+v", service.RuntimeProfiles)
	}
	if service.WorkspacePolicy != core.RuntimeWorkspaceOptional {
		t.Fatalf("service workspace policy = %q", service.WorkspacePolicy)
	}
	if err := service.Validate(); err != nil {
		t.Fatalf("service contract invalid: %v", err)
	}

	nodeDescriptor := descriptor
	nodeDescriptor.Name = NodeServiceSandboxedContainerProviderName
	node := NodeServiceSandboxedContainerContract(nodeDescriptor)
	if node.AdapterID != NodeServiceSandboxedContainerProviderName {
		t.Fatalf("node-service adapter id = %q", node.AdapterID)
	}
	if !slices.Equal(node.WorkloadKinds, []core.WorkloadKind{core.WorkloadNodeService}) {
		t.Fatalf("node-service workload kinds = %+v", node.WorkloadKinds)
	}
	if !slices.Equal(node.ConformanceProfiles, []string{"node-service-oci-v1"}) {
		t.Fatalf("node-service conformance profiles = %+v", node.ConformanceProfiles)
	}
	if err := node.Validate(); err != nil {
		t.Fatalf("node-service contract invalid: %v", err)
	}
}

func TestServiceRequestHashCoversExecutionShape(t *testing.T) {
	invocation, err := NewSandboxedServiceInvocation(SandboxedServiceInvocationOptions{
		TaskID:      "task-1",
		LeaseID:     "lease-1",
		Image:       "local/service:runtime",
		Command:     []string{"serve"},
		Workspace:   t.TempDir(),
		Workload:    validHeadlessServiceWorkload(),
		ResolvedEnv: map[string]string{"PORT": "8080"},
		Limits:      core.ResourceLimits{RuntimeSeconds: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	sandboxReq := computecontainer.SandboxRunRequest{
		Image:      invocation.Image,
		Command:    slices.Clone(invocation.Command),
		Workspace:  invocation.Workspace,
		WorkingDir: ".",
		Env:        invocation.Request.Env,
		Network:    invocation.Network,
		Timeout:    invocation.Timeout,
		Limits:     invocation.Request.Limits,
	}
	first := serviceRequestHash(invocation, sandboxReq)
	invocation.Command = []string{"serve", "--other"}
	sandboxReq.Command = slices.Clone(invocation.Command)
	second := serviceRequestHash(invocation, sandboxReq)
	if first == second {
		t.Fatal("request hash did not change when command changed")
	}
	invocation.Request.Env["SECRET_VALUE"] = "one"
	withSecretOne := serviceRequestHash(invocation, sandboxReq)
	invocation.Request.Env["SECRET_VALUE"] = "two"
	withSecretTwo := serviceRequestHash(invocation, sandboxReq)
	if withSecretOne != withSecretTwo {
		t.Fatal("request hash should cover env key presence without hashing secret values")
	}
}

type recordingSandboxRuntime struct {
	availableCalled bool
	called          bool
	request         computecontainer.SandboxRunRequest
	result          computecontainer.SandboxRunResult
}

type blockingSandboxRuntime struct{}

func (blockingSandboxRuntime) Available(context.Context) error {
	return nil
}

func (blockingSandboxRuntime) Run(ctx context.Context, _ computecontainer.SandboxRunRequest) (computecontainer.SandboxRunResult, error) {
	<-ctx.Done()
	return computecontainer.SandboxRunResult{}, ctx.Err()
}

func validHeadlessServiceWorkload() core.WorkloadSpec {
	return core.WorkloadSpec{
		Kind: core.WorkloadService,
		Service: &core.ServiceWorkload{
			ImageRef: "ghcr.io/gocodealone/service@sha256:" + strings.Repeat("a", 64),
			Command:  []string{"serve"},
			HealthCheck: core.HealthCheck{
				Kind:            "command",
				Command:         []string{"service", "status"},
				IntervalSeconds: 5,
				TimeoutSeconds:  2,
			},
			Ingress: core.IngressPolicy{Mode: "none"},
		},
	}
}

func validNodeServiceWorkload() core.WorkloadSpec {
	return core.WorkloadSpec{
		Kind: core.WorkloadNodeService,
		NodeService: &core.NodeServiceWorkload{
			ImageRef:     "ghcr.io/gocodealone/node@sha256:" + strings.Repeat("b", 64),
			Chain:        "ethereum",
			Network:      "sepolia",
			DataDirRef:   "volume://nodes/sepolia",
			RPCSecretRef: "secret://nodes/sepolia/rpc",
			PeerPolicy: core.PeerPolicy{
				Mode:            "allowlist",
				AllowedPeers:    []string{"node.example.invalid:30303"},
				EgressAllowlist: []string{"node.example.invalid:30303"},
			},
			HealthCheck: core.HealthCheck{
				Kind:            "command",
				Command:         []string{"node", "status"},
				IntervalSeconds: 10,
				TimeoutSeconds:  3,
			},
			Env: []core.EnvRef{{Name: "RPC_TOKEN", SecretRef: "secret://nodes/sepolia/rpc"}},
		},
	}
}

func (r *recordingSandboxRuntime) Available(context.Context) error {
	r.availableCalled = true
	return nil
}

func (r *recordingSandboxRuntime) Run(_ context.Context, req computecontainer.SandboxRunRequest) (computecontainer.SandboxRunResult, error) {
	r.called = true
	r.request = req
	return r.result, nil
}
