# workflow-plugin-compute-service

Public service and node-service runtime adapter plugin for Workflow Compute.

This initial RTE-3 slice exposes `service-run` adapters for service and
node-service OCI runtimes. `service-session` lifecycle helpers remain host-owned
until the follow-up session phase can move them without leaving a dual
implementation behind.
