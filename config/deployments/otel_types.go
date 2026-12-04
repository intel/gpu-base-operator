// Copyright 2026 Intel Corporation. All Rights Reserved.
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

package deployments

// OTelConfig represents the OpenTelemetry Collector configuration for XPU Manager.
type OTelConfig struct {
	Receivers  OTelReceivers          `json:"receivers"`
	Processors OTelProcessors         `json:"processors"`
	Exporters  OTelExporters          `json:"exporters"`
	Extensions map[string]interface{} `json:"extensions,omitempty"`
	Service    OTelService            `json:"service"`
}

// OTelReceivers holds receiver configurations.
type OTelReceivers struct {
	IntelXPU      IntelXPUReceiver       `json:"intel_xpu"`
	IntelCrashlog *IntelCrashlogReceiver `json:"intel_crashlog,omitempty"`
}

// IntelXPUReceiver is the configuration for the intel_xpu receiver.
type IntelXPUReceiver struct {
	CollectionInterval string                 `json:"collection_interval"`
	InitialDelay       string                 `json:"initial_delay"`
	Timeout            int                    `json:"timeout"`
	SamplingInterval   string                 `json:"sampling_interval"`
	FailOnSysmanInit   bool                   `json:"fail_on_sysman_init_error"`
	InfoLogs           *InfoLogsConfig        `json:"info_logs,omitempty"`
	Metrics            map[string]interface{} `json:"metrics,omitempty"`
}

// InfoLogsConfig configures the collection of the GPU info logs (CPER records).
type InfoLogsConfig struct {
	Enabled      bool   `json:"enabled"`
	InstanceName string `json:"instance_name,omitempty"`
}

// IntelCrashlogReceiver is the configuration for the intel_crashlog receiver.
type IntelCrashlogReceiver struct {
	Directory       string            `json:"directory"`
	Globs           []string          `json:"globs"`
	IgnoreOlderThan string            `json:"ignore_older_than,omitempty"`
	AddAttributes   map[string]string `json:"add_attributes,omitempty"`
}

// OTelProcessors holds processor configurations.
type OTelProcessors struct {
	IntelXPUStatus IntelXPUStatusProcessor `json:"intel_xpu_status"`
}

// IntelXPUStatusProcessor is the configuration for the intel_xpu_status processor.
type IntelXPUStatusProcessor struct {
	Rules []StatusRule `json:"rules"`
}

// StatusRule defines a single health evaluation rule.
type StatusRule struct {
	Name               string            `json:"name"`
	SourceMetric       string            `json:"source_metric"`
	ParentMetric       string            `json:"parent_metric"`
	ParentRefAttribute string            `json:"parent_ref_attribute"`
	ParentFilters      []KeyValues       `json:"parent_filters"`
	ComponentFilters   []KeyValues       `json:"component_filters"`
	CopyAttributes     []string          `json:"copy_attributes"`
	AddAttributes      map[string]string `json:"add_attributes"`
	States             []StatusState     `json:"states"`
}

// KeyValues is a key with a list of matching values used for metric filtering.
type KeyValues struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
}

// StatusState defines a named health state, optionally gated by conditions.
type StatusState struct {
	StateName  string           `json:"state_name"`
	Conditions []StateCondition `json:"conditions,omitempty"`
}

// StateCondition is a threshold condition for a health state, with optional device filters.
type StateCondition struct {
	Value         float64     `json:"value"`
	ParentFilters []KeyValues `json:"parent_filters,omitempty"`
}

// OTelExporters holds exporter configurations.
type OTelExporters struct {
	IntelXPUInfo IntelXPUInfoExporter `json:"intel_xpu_info"`
	Prometheus   PrometheusExporter   `json:"prometheus"`
	OTLPHTTP     *OTLPExporter        `json:"otlp_http,omitempty"`
	OTLPGRPC     *OTLPExporter        `json:"otlp_grpc,omitempty"`
}

// OTLPExporter is the configuration shared by the otlp_http and otlp_grpc exporters.
type OTLPExporter struct {
	Endpoint string            `json:"endpoint"`
	Headers  map[string]string `json:"headers,omitempty"`
	TLS      *OTLPExporterTLS  `json:"tls,omitempty"`
}

// OTLPExporterTLS is the client TLS configuration of an OTLP exporter.
type OTLPExporterTLS struct {
	Insecure           bool   `json:"insecure,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
	CAFile             string `json:"ca_file,omitempty"`
	CertFile           string `json:"cert_file,omitempty"`
	KeyFile            string `json:"key_file,omitempty"`
	ServerNameOverride string `json:"server_name_override,omitempty"`
}

// IntelXPUInfoExporter exports health status over a unix domain socket.
type IntelXPUInfoExporter struct {
	Endpoint         string            `json:"endpoint,omitempty"`
	HWStatusMappings []HWStatusMapping `json:"hw_status_mappings,omitempty"`
}

// HWStatusMapping maps a health domain to state severity entries.
//
// The embedded otel-config.yaml is parsed into these types and re-marshalled into the
// ConfigMap, so a key missing here is silently dropped from what xpumd actually reads.
type HWStatusMapping struct {
	HealthDomain string                       `json:"health_domain"`
	Filters      []KeyValues                  `json:"filters,omitempty"`
	StateMapping map[string]HWSeverityMapping `json:"state_mapping"`
}

// HWSeverityMapping maps a health state name to a severity level and optional message.
type HWSeverityMapping struct {
	Severity string `json:"severity"`
	Message  string `json:"message,omitempty"`
}

// PrometheusExporter exposes metrics on a Prometheus-compatible HTTP endpoint.
type PrometheusExporter struct {
	Endpoint string `json:"endpoint"`
}

// OTelService is the top-level service configuration block.
type OTelService struct {
	Extensions []string      `json:"extensions,omitempty"`
	Telemetry  OTelTelemetry `json:"telemetry"`
	Pipelines  OTelPipelines `json:"pipelines"`
}

// OTelTelemetry configures the collector's own telemetry output.
type OTelTelemetry struct {
	Logs OTelLogs `json:"logs"`
}

// OTelLogs configures the log output of the collector itself.
type OTelLogs struct {
	Level             string `json:"level"`
	DisableStacktrace bool   `json:"disable_stacktrace,omitempty"`
}

// OTelPipelines defines the data pipelines in the collector.
type OTelPipelines struct {
	Metrics PipelineMetrics `json:"metrics"`
	Logs    *PipelineLogs   `json:"logs,omitempty"`
}

// PipelineMetrics lists the components forming the metrics pipeline.
type PipelineMetrics struct {
	Receivers  []string `json:"receivers"`
	Processors []string `json:"processors"`
	Exporters  []string `json:"exporters"`
}

// PipelineLogs lists the components forming the logs pipeline.
type PipelineLogs struct {
	Receivers  []string `json:"receivers"`
	Processors []string `json:"processors,omitempty"`
	Exporters  []string `json:"exporters"`
}
