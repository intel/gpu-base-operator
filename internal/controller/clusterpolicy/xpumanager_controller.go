/*
Copyright 2025 Intel Corporation. All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package clusterpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"strings"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	v1alpha "github.com/intel/gpu-base-operator/api/v1alpha1"
	"github.com/intel/gpu-base-operator/config/deployments"
	"github.com/intel/gpu-base-operator/internal/controller/common"
)

const (
	xpuLabel = "app"
	xpuValue = "intel-xpumanager"

	xpumdContainerName = "xpumd"
	xpumdConfigVolume  = "config"

	crashlogVolume   = "crashlog"
	crashlogHostDir  = "/var/log/crashlog"
	crashlogReceiver = "intel_crashlog"
	tracefsVolume    = "tracefs"
	tracefsHostDir   = "/sys/kernel/tracing"

	monResourcePrefix = "gpu.intel.com"
	monClaim          = "monitor-claim"

	otelConfigMapKey    = "config.yaml"
	otelConfigMountDir  = "/etc/xpumd"
	otelConfigMountPath = otelConfigMountDir + "/otel-config.yaml"
	otelConfigHashKey   = "gpu.intel.com/xpum-otel-config-hash"

	xpumResourcePart = "xpu-manager"

	// The xpumd readiness probe hits the collector's health_check extension.
	healthCheckExtension = "health_check"
	xpumdHealthPortName  = "health"
	xpumdHealthPort      = 13133

	// Base capabilities for reading the GPU PMU, see xpumdBaseCapability.
	capPerfmon  core.Capability = "PERFMON"
	capSysAdmin core.Capability = "SYS_ADMIN"

	// Needed for the RAS error events, which xpumd reads via DRM netlink.
	netAdminCapability core.Capability = "NET_ADMIN"

	// draAdminAccessLabel must be "true" on a namespace for the API server to accept
	// ResourceClaims and ResourceClaimTemplates in it that request admin access.
	draAdminAccessLabel = "resource.kubernetes.io/admin-access"

	otlpHTTPExporter       = "otlp_http"
	otlpGRPCExporter       = "otlp_grpc"
	otlpHeaderEnvPrefix    = "OTLP_HEADER_"
	otlpCAVolume           = "otlp-ca"
	otlpCAMountDir         = "/etc/otlp/ca"
	otlpCAFile             = "ca.crt"
	otlpClientCertVolume   = "otlp-client-cert"
	otlpClientCertMountDir = "/etc/otlp/client"
)

// xpumdConfig identifies the ConfigMap with the xpumd config and what the
// DaemonSet needs to know about its content.
type xpumdConfig struct {
	cmName string
	hash   string
	// healthCheck is true when the config serves the health_check extension
	// on the pod IP and the health port, so the readiness probe can reach it.
	healthCheck bool
}

type XpuManagerReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Opts   common.ControllerOpts
}

func processXpumdConfigMapMount(ds *apps.DaemonSet, otelConfigMapName string) {
	cspec := &ds.Spec.Template.Spec

	// Reuse the existing xpumd config volume and remove any legacy otel-specific volume.
	vols := make([]core.Volume, 0, len(cspec.Volumes))

	configVolumeFound := false

	for _, v := range cspec.Volumes {
		switch v.Name {
		case xpumdConfigVolume:
			v.VolumeSource = core.VolumeSource{
				ConfigMap: &core.ConfigMapVolumeSource{
					LocalObjectReference: core.LocalObjectReference{Name: otelConfigMapName},
					DefaultMode:          ptr.To[int32](0420),
				},
			}
			configVolumeFound = true
		}

		vols = append(vols, v)
	}

	if !configVolumeFound {
		vols = append(vols, core.Volume{
			Name: xpumdConfigVolume,
			VolumeSource: core.VolumeSource{
				ConfigMap: &core.ConfigMapVolumeSource{
					LocalObjectReference: core.LocalObjectReference{Name: otelConfigMapName},
					DefaultMode:          ptr.To[int32](0420),
				},
			},
		})
	}

	cspec.Volumes = vols

	for c := range cspec.Containers {
		cont := &cspec.Containers[c]

		if cont.Name != xpumdContainerName {
			continue
		}

		mounts := make([]core.VolumeMount, 0, len(cont.VolumeMounts))
		configMountFound := false

		for _, m := range cont.VolumeMounts {
			switch m.Name {
			case xpumdConfigVolume:
				m.MountPath = otelConfigMountDir
				m.ReadOnly = true
				configMountFound = true
			}

			mounts = append(mounts, m)
		}

		if !configMountFound {
			mounts = append(mounts, core.VolumeMount{
				Name:      xpumdConfigVolume,
				MountPath: otelConfigMountDir,
				ReadOnly:  true,
			})
		}

		cont.VolumeMounts = mounts
	}
}

// setXpumdHostPathMount adds or removes a hostPath volume and its xpumd container mount.
func setXpumdHostPathMount(ds *apps.DaemonSet, enabled bool, name, path string, pathType core.HostPathType, readOnly bool) {
	var source *core.VolumeSource

	if enabled {
		source = &core.VolumeSource{
			HostPath: &core.HostPathVolumeSource{Path: path, Type: ptr.To(pathType)},
		}
	}

	setXpumdVolume(ds, name, source, path, readOnly)
}

// setXpumdVolume adds a volume and its xpumd container mount, or removes them when source is nil.
func setXpumdVolume(ds *apps.DaemonSet, name string, source *core.VolumeSource, path string, readOnly bool) {
	cspec := &ds.Spec.Template.Spec
	enabled := source != nil

	cspec.Volumes = slices.DeleteFunc(cspec.Volumes, func(v core.Volume) bool { return v.Name == name })

	if enabled {
		cspec.Volumes = append(cspec.Volumes, core.Volume{
			Name:         name,
			VolumeSource: *source,
		})
	}

	for c := range cspec.Containers {
		cont := &cspec.Containers[c]

		if cont.Name != xpumdContainerName {
			continue
		}

		cont.VolumeMounts = slices.DeleteFunc(cont.VolumeMounts, func(m core.VolumeMount) bool { return m.Name == name })

		if enabled {
			cont.VolumeMounts = append(cont.VolumeMounts, core.VolumeMount{
				Name:      name,
				MountPath: path,
				ReadOnly:  readOnly,
			})
		}
	}
}

// xpumdBaseCapability returns the capability xpumd gets for reading the GPU PMU.
func xpumdBaseCapability(cp *v1alpha.ClusterPolicy) core.Capability {
	if sc := cp.Spec.XpuManagerSpec.SecurityContext; sc != nil && sc.BaseCapability == string(capSysAdmin) {
		return capSysAdmin
	}

	return capPerfmon
}

// processXpumdSecurityContext sets the base capability of the xpumd container in place of
// the alternative one, followed by NET_ADMIN. The default AppArmor profile and SELinux
// type deny tracefs writes, so collecting the info logs runs xpumd unconfined by both.
func processXpumdSecurityContext(ds *apps.DaemonSet, spec *v1alpha.ClusterPolicy, openShift bool) {
	base := xpumdBaseCapability(spec)

	for c := range ds.Spec.Template.Spec.Containers {
		cont := &ds.Spec.Template.Spec.Containers[c]

		if cont.Name != xpumdContainerName {
			continue
		}

		if cont.SecurityContext == nil {
			cont.SecurityContext = &core.SecurityContext{}
		}

		if cont.SecurityContext.Capabilities == nil {
			cont.SecurityContext.Capabilities = &core.Capabilities{}
		}

		caps := cont.SecurityContext.Capabilities
		caps.Add = slices.DeleteFunc(caps.Add, func(c core.Capability) bool {
			return c == capPerfmon || c == capSysAdmin || c == netAdminCapability
		})
		// First, as in the embedded manifest, so that re-applying it does not reorder the list.
		caps.Add = slices.Insert(caps.Add, 0, base, netAdminCapability)

		cont.SecurityContext.AppArmorProfile = nil
		if spec.Spec.XpuManagerSpec.InfoLogs {
			cont.SecurityContext.AppArmorProfile = &core.AppArmorProfile{Type: core.AppArmorProfileTypeUnconfined}
		}

		// On OpenShift, container_t also cannot write to /run/xpumd or the sysfs GPU PMU
		// control files. spc_t is ignored on hosts without SELinux.
		cont.SecurityContext.SELinuxOptions = nil
		if spec.Spec.XpuManagerSpec.InfoLogs || openShift {
			cont.SecurityContext.SELinuxOptions = &core.SELinuxOptions{Type: "spc_t"}
		}
	}
}

// processXpumdReadinessProbe sets or clears the xpumd readiness probe. All
// fields the API server would default are set, to avoid a patch per reconcile.
func processXpumdReadinessProbe(ds *apps.DaemonSet, enabled bool) {
	var probe *core.Probe

	if enabled {
		probe = &core.Probe{
			ProbeHandler: core.ProbeHandler{
				HTTPGet: &core.HTTPGetAction{
					Path:   "/",
					Port:   intstr.FromString(xpumdHealthPortName),
					Scheme: core.URISchemeHTTP,
				},
			},
			PeriodSeconds:    5,
			TimeoutSeconds:   1,
			SuccessThreshold: 1,
			FailureThreshold: 3,
		}
	}

	for c := range ds.Spec.Template.Spec.Containers {
		if ds.Spec.Template.Spec.Containers[c].Name == xpumdContainerName {
			ds.Spec.Template.Spec.Containers[c].ReadinessProbe = probe
		}
	}
}

func processXpumdLogMounts(ds *apps.DaemonSet, spec *v1alpha.ClusterPolicy) {
	xspec := &spec.Spec.XpuManagerSpec

	setXpumdHostPathMount(ds, xspec.CrashLog, crashlogVolume, crashlogHostDir, core.HostPathDirectoryOrCreate, true)
	// Writable: enabling the collection creates a tracefs instance.
	setXpumdHostPathMount(ds, xspec.InfoLogs, tracefsVolume, tracefsHostDir, core.HostPathDirectory, false)
}

// otlpExporter returns the collector exporter name and the spec of the OTLP transport
// selected in the ClusterPolicy, or a nil spec when OTLP export is not configured.
func otlpExporter(xspec *v1alpha.XpuManagerSpec) (string, *v1alpha.OTLPExporterSpec) {
	switch {
	case xspec.OTLP == nil:
		return "", nil
	case xspec.OTLP.HTTP != nil:
		return otlpHTTPExporter, xspec.OTLP.HTTP
	case xspec.OTLP.GRPC != nil:
		return otlpGRPCExporter, xspec.OTLP.GRPC
	}

	return "", nil
}

func otlpHeaderEnvName(idx int) string {
	return fmt.Sprintf("%s%d", otlpHeaderEnvPrefix, idx)
}

// processXpumdOTLP passes the OTLP header Secrets to the xpumd container as environment
// variables and mounts the TLS CA and client certificate referenced in the ClusterPolicy.
func processXpumdOTLP(ds *apps.DaemonSet, spec *v1alpha.ClusterPolicy) {
	_, exp := otlpExporter(&spec.Spec.XpuManagerSpec)

	var env []core.EnvVar
	var caSource, clientCertSource *core.VolumeSource

	if exp != nil {
		for i, h := range exp.Headers {
			env = append(env, core.EnvVar{
				Name:      otlpHeaderEnvName(i),
				ValueFrom: &core.EnvVarSource{SecretKeyRef: h.ValueFrom.DeepCopy()},
			})
		}

		if tls := exp.TLS; tls != nil {
			if tls.CA != nil {
				caSource = &core.VolumeSource{
					ConfigMap: &core.ConfigMapVolumeSource{
						LocalObjectReference: tls.CA.LocalObjectReference,
						Items:                []core.KeyToPath{{Key: tls.CA.Key, Path: otlpCAFile}},
						DefaultMode:          ptr.To[int32](0o444),
					},
				}
			}

			if tls.ClientCertSecret != nil {
				clientCertSource = &core.VolumeSource{
					Secret: &core.SecretVolumeSource{
						SecretName: tls.ClientCertSecret.Name,
						Items: []core.KeyToPath{
							{Key: core.TLSCertKey, Path: core.TLSCertKey},
							{Key: core.TLSPrivateKeyKey, Path: core.TLSPrivateKeyKey},
						},
						DefaultMode: ptr.To[int32](0o400),
					},
				}
			}
		}
	}

	setXpumdVolume(ds, otlpCAVolume, caSource, otlpCAMountDir, true)
	setXpumdVolume(ds, otlpClientCertVolume, clientCertSource, otlpClientCertMountDir, true)

	for c := range ds.Spec.Template.Spec.Containers {
		cont := &ds.Spec.Template.Spec.Containers[c]

		if cont.Name != xpumdContainerName {
			continue
		}

		cont.Env = slices.DeleteFunc(cont.Env, func(e core.EnvVar) bool {
			return strings.HasPrefix(e.Name, otlpHeaderEnvPrefix)
		})
		cont.Env = append(cont.Env, env...)

		if len(cont.Env) == 0 {
			cont.Env = nil
		}
	}
}

// buildOTLPExporterConfig converts the ClusterPolicy OTLP spec into the collector exporter
// configuration, referring to the files and environment set up by processXpumdOTLP.
func buildOTLPExporterConfig(exp *v1alpha.OTLPExporterSpec) *deployments.OTLPExporter {
	cfg := &deployments.OTLPExporter{Endpoint: exp.Endpoint}

	if len(exp.Headers) > 0 {
		cfg.Headers = make(map[string]string, len(exp.Headers))

		for i, h := range exp.Headers {
			// Expanded by the collector from the container environment, which keeps
			// the Secret value out of the ConfigMap.
			cfg.Headers[h.Name] = fmt.Sprintf("${env:%s}", otlpHeaderEnvName(i))
		}
	}

	switch {
	case strings.HasPrefix(exp.Endpoint, "http://"):
		// The gRPC exporter attempts TLS regardless of the scheme unless told otherwise.
		cfg.TLS = &deployments.OTLPExporterTLS{Insecure: true}
	case exp.TLS != nil:
		tls := deployments.OTLPExporterTLS{
			InsecureSkipVerify: exp.TLS.InsecureSkipVerify,
			ServerNameOverride: exp.TLS.ServerName,
		}

		if exp.TLS.CA != nil {
			tls.CAFile = otlpCAMountDir + "/" + otlpCAFile
		}

		if exp.TLS.ClientCertSecret != nil {
			tls.CertFile = otlpClientCertMountDir + "/" + core.TLSCertKey
			tls.KeyFile = otlpClientCertMountDir + "/" + core.TLSPrivateKeyKey
		}

		if tls != (deployments.OTLPExporterTLS{}) {
			cfg.TLS = &tls
		}
	}

	return cfg
}

func processContainerResources(ds *apps.DaemonSet, spec *v1alpha.ClusterPolicy, draClaim string) {
	xspec := &spec.Spec.XpuManagerSpec

	removePrevMonitoring := func(list core.ResourceList) {
		for res := range list {
			if strings.HasPrefix(string(res), monResourcePrefix) && strings.HasSuffix(string(res), "monitoring") {
				delete(list, res)
			}
		}
	}

	// Set resource claim for monitoring.
	if draClaim != "" {
		ds.Spec.Template.Spec.ResourceClaims = []core.PodResourceClaim{
			{Name: monClaim, ResourceClaimTemplateName: &draClaim},
		}
	} else {
		ds.Spec.Template.Spec.ResourceClaims = nil
	}

	for c := range ds.Spec.Template.Spec.Containers {
		cont := &ds.Spec.Template.Spec.Containers[c]

		cont.Image = xspec.Image

		if cont.Name == xpumdContainerName {
			removePrevMonitoring(cont.Resources.Limits)
			removePrevMonitoring(cont.Resources.Requests)

			if draClaim == "" {
				selectedResource := "monitoring"
				if xspec.MonitoringResource != "" {
					selectedResource = xspec.MonitoringResource
				}

				resName := core.ResourceName(fmt.Sprintf("%s/%s", monResourcePrefix, selectedResource))

				if cont.Resources.Limits == nil {
					cont.Resources.Limits = core.ResourceList{
						resName: resource.MustParse("1"),
					}
				} else {
					cont.Resources.Limits[resName] = resource.MustParse("1")
				}
				if cont.Resources.Requests == nil {
					cont.Resources.Requests = core.ResourceList{
						resName: resource.MustParse("1"),
					}
				} else {
					cont.Resources.Requests[resName] = resource.MustParse("1")
				}

				cont.Resources.Claims = nil
			} else {
				cont.Resources.Claims = []core.ResourceClaim{
					{Name: monClaim},
				}
			}
		}
	}
}

// buildOTelConfigData constructs the otel-config.yaml content with thresholds
// from the ClusterPolicy health spec applied to the default embedded config.
func (r *XpuManagerReconciler) buildOTelConfigData(cp *v1alpha.ClusterPolicy) (string, error) {
	cfg := deployments.XpuManagerOTelConfig()

	cfg.Service.Telemetry.Logs.Level = logLevelForXpum(cp)

	xspec := &cp.Spec.XpuManagerSpec

	if cfg.Receivers.IntelXPU.InfoLogs != nil {
		cfg.Receivers.IntelXPU.InfoLogs.Enabled = xspec.InfoLogs
	}

	if xspec.CrashLog && cfg.Receivers.IntelCrashlog != nil && cfg.Service.Pipelines.Logs != nil {
		logs := cfg.Service.Pipelines.Logs
		if !slices.Contains(logs.Receivers, crashlogReceiver) {
			logs.Receivers = append(logs.Receivers, crashlogReceiver)
		}
	} else {
		// The receiver is only valid with its host directory mounted, drop it altogether.
		cfg.Receivers.IntelCrashlog = nil
	}

	if name, exp := otlpExporter(xspec); exp != nil {
		otlp := buildOTLPExporterConfig(exp)

		if name == otlpHTTPExporter {
			cfg.Exporters.OTLPHTTP = otlp
		} else {
			cfg.Exporters.OTLPGRPC = otlp
		}

		metrics := &cfg.Service.Pipelines.Metrics
		if !slices.Contains(metrics.Exporters, name) {
			metrics.Exporters = append(metrics.Exporters, name)
		}

		if logs := cfg.Service.Pipelines.Logs; logs != nil && !slices.Contains(logs.Exporters, name) {
			logs.Exporters = append(logs.Exporters, name)
		}
	}

	if health := cp.Spec.HealthinessSpec; health != nil {
		cfg.Receivers.IntelXPU.CollectionInterval = fmt.Sprintf("%ds", health.CheckIntervalSeconds)

		for i := range cfg.Processors.IntelXPUStatus.Rules {
			rule := &cfg.Processors.IntelXPUStatus.Rules[i]

			switch rule.SourceMetric {
			case "hw.temperature":
				for _, filter := range rule.ComponentFilters {
					for _, loc := range filter.Values {
						switch loc {
						case "gpu":
							setCriticalThreshold(rule, float64(health.CoreTemperatureThreshold))
						case "memory":
							setCriticalThreshold(rule, float64(health.MemoryTemperatureThreshold))
						}
					}
				}
			}
		}
	}

	out, err := yaml.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("failed to marshal otel config: %w", err)
	}

	return string(out), nil
}

// setCriticalThreshold updates the condition values on the "critical" state of a rule.
// All conditions are set to the same threshold, overriding any device-specific defaults.
func setCriticalThreshold(rule *deployments.StatusRule, threshold float64) {
	for i := range rule.States {
		if rule.States[i].StateName == "critical" {
			for j := range rule.States[i].Conditions {
				rule.States[i].Conditions[j].Value = threshold
			}

			return
		}
	}
}

// otelHealthCheckReachable reports whether cfg enables the health_check
// extension on an address the kubelet can probe through the pod IP.
func otelHealthCheckReachable(cfg *deployments.OTelConfig) bool {
	if !slices.Contains(cfg.Service.Extensions, healthCheckExtension) {
		return false
	}

	ext, ok := cfg.Extensions[healthCheckExtension].(map[string]interface{})
	if !ok {
		return false
	}

	// The collector defaults to localhost, which the kubelet can't reach.
	endpoint, _ := ext["endpoint"].(string)

	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return false
	}

	return port == fmt.Sprint(xpumdHealthPort) && (host == "" || host == "0.0.0.0" || host == "::")
}

func otelConfigHash(data string) string {
	hash := sha256.Sum256([]byte(data))

	return hex.EncodeToString(hash[:])
}

func (r *XpuManagerReconciler) generateXpumdConfigEntries(ctx context.Context, cp *v1alpha.ClusterPolicy) (xpumdConfig, error) {
	if cp.Spec.XpuManagerSpec.ConfigMapOverride == "" {
		cmName := cp.Name + "-xpumanager-otel-config"

		configHash, err := r.createOrUpdateOTelConfigMap(ctx, cp, cmName)
		if err != nil {
			return xpumdConfig{}, fmt.Errorf("unable to create or update otel ConfigMap: %w", err)
		}

		// buildOTelConfigData leaves the extensions of the embedded config as they are.
		return xpumdConfig{
			cmName:      cmName,
			hash:        configHash,
			healthCheck: otelHealthCheckReachable(deployments.XpuManagerOTelConfig()),
		}, nil
	}

	cmName := cp.Spec.XpuManagerSpec.ConfigMapOverride

	cfg, err := r.fetchConfigFromConfigMap(ctx, cmName)
	if err != nil {
		return xpumdConfig{}, fmt.Errorf("unable to fetch otel ConfigMap: %w", err)
	}

	return cfg, nil
}

// createOrUpdateOTelConfigMap ensures the otel ConfigMap exists and is up to date.
// It returns true if the ConfigMap was created or updated, false otherwise.
func (r *XpuManagerReconciler) createOrUpdateOTelConfigMap(ctx context.Context, cp *v1alpha.ClusterPolicy, cmName string) (string, error) {
	data, err := r.buildOTelConfigData(cp)
	if err != nil {
		return "", err
	}

	configHash := otelConfigHash(data)

	existing := &core.ConfigMap{}
	if err := r.Get(ctx, client.ObjectKey{Name: cmName, Namespace: r.Opts.Namespace}, existing); err != nil {
		if !errors.IsNotFound(err) {
			return "", err
		}

		cm := &core.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cmName,
				Namespace: r.Opts.Namespace,
				Labels:    map[string]string{xpuLabel: xpuValue},
			},
			Data: map[string]string{otelConfigMapKey: data},
		}

		if setErr := ctrl.SetControllerReference(cp, cm, r.Scheme); setErr != nil {
			return "", setErr
		}

		if createErr := r.Create(ctx, cm); createErr != nil {
			return "", createErr
		}

		klog.V(2).Infof("Created OTel ConfigMap: %s", cmName)

		return configHash, nil
	}

	if existing.Data[otelConfigMapKey] != data {
		existing.Data[otelConfigMapKey] = data

		if updateErr := r.Update(ctx, existing); updateErr != nil {
			return "", updateErr
		}

		klog.V(2).Infof("Updated OTel ConfigMap: %s", cmName)

		return configHash, nil
	}

	return configHash, nil
}

// checkAdminAccessLabel returns an error if the operator namespace lacks the
// draAdminAccessLabel. The monitoring ResourceClaimTemplate requests admin access to the
// GPUs, which the API server only allows in namespaces with that label. Checking first gives
// an error that names the fix instead of the API server's rejection of the template.
func (r *XpuManagerReconciler) checkAdminAccessLabel(ctx context.Context) error {
	ns := &core.Namespace{}

	if err := r.Get(ctx, client.ObjectKey{Name: r.Opts.Namespace}, ns); err != nil {
		return fmt.Errorf("unable to read operator namespace %s: %w", r.Opts.Namespace, err)
	}

	if ns.Labels[draAdminAccessLabel] != "true" {
		return fmt.Errorf("namespace %s is missing the label %s=true that XPU Manager's DRA monitoring claim needs; "+
			"add it with: kubectl label namespace %s %s=true",
			r.Opts.Namespace, draAdminAccessLabel, r.Opts.Namespace, draAdminAccessLabel)
	}

	return nil
}

func (r *XpuManagerReconciler) createMonitoringResourceClaim(ctx context.Context, obj client.Object, claimName string) error {
	// Create ResourceClaimTemplate for monitoring.
	mct := deployments.DynamicResourceAllocationMonitorClaimTemplate()
	mct.Name = claimName
	mct.Namespace = r.Opts.Namespace

	klog.V(2).Infof("Creating claim: %s", claimName)

	if err := ctrl.SetControllerReference(obj, mct, r.Scheme); err != nil {
		klog.Error(err, "unable to set controller reference")

		return err
	}

	if err := r.Create(ctx, mct); err != nil {
		if errors.IsAlreadyExists(err) {
			klog.V(4).Info(err, "ResourceClaimTemplate already exists")

			return nil
		}

		klog.Error(err, "unable to create ResourceClaimTemplate")

		return err
	}

	return nil
}

func (r *XpuManagerReconciler) fetchConfigFromConfigMap(ctx context.Context, cmName string) (xpumdConfig, error) {
	overrideCm := &core.ConfigMap{}

	err := r.Get(ctx, client.ObjectKey{Name: cmName, Namespace: r.Opts.Namespace}, overrideCm)
	if err != nil {
		klog.Error(err, "unable to get override ConfigMap")

		return xpumdConfig{}, err
	}

	if _, ok := overrideCm.Data[otelConfigMapKey]; !ok {
		err := fmt.Errorf("override ConfigMap %s does not contain key %s", cmName, otelConfigMapKey)
		klog.Error(err)

		return xpumdConfig{}, err
	}

	xpxumConfig := deployments.OTelConfig{}

	if err := yaml.Unmarshal([]byte(overrideCm.Data[otelConfigMapKey]), &xpxumConfig); err != nil {
		err := fmt.Errorf("failed to parse OTel config from override ConfigMap: %w", err)
		klog.Error(err)

		return xpumdConfig{}, err
	}

	healthCheck := otelHealthCheckReachable(&xpxumConfig)
	if !healthCheck {
		klog.Infof("override ConfigMap %s does not serve the %s extension on 0.0.0.0:%d, not adding the xpumd readiness probe",
			cmName, healthCheckExtension, xpumdHealthPort)
	}

	return xpumdConfig{
		cmName:      cmName,
		hash:        otelConfigHash(overrideCm.Data[otelConfigMapKey]),
		healthCheck: healthCheck,
	}, nil
}

func (r *XpuManagerReconciler) buildDaemonSetName(cpName string) string {
	return fmt.Sprintf("%s-xpu-manager", cpName)
}

func (r *XpuManagerReconciler) updateDaemonSetObject(ds *apps.DaemonSet, spec *v1alpha.ClusterPolicy, draClaim string, cfg xpumdConfig) {
	name := r.buildDaemonSetName(spec.Name)

	ds.Name = name
	ds.Namespace = r.Opts.Namespace
	ds.Labels = map[string]string{
		xpuLabel: xpuValue,
		ownerKey: spec.Name,
	}

	ds.Spec.Template.Annotations = map[string]string{
		otelConfigHashKey: cfg.hash,
	}

	// Volumes, mounts, ports and security context always come from the embedded
	// manifest, so that manifest changes reach DaemonSets created by older
	// operator versions. The process* helpers below add the optional parts on top.
	resetFromManifest(&ds.Spec.Template.Spec, &deployments.XpuManagerDaemonset().Spec.Template.Spec)

	processContainerResources(ds, spec, draClaim)
	processXpumdConfigMapMount(ds, cfg.cmName)
	processXpumdSecurityContext(ds, spec, r.Opts.OpenShift)
	processXpumdReadinessProbe(ds, cfg.healthCheck)
	processXpumdLogMounts(ds, spec)
	processXpumdOTLP(ds, spec)
	ds.Spec.Template.Spec.NodeSelector = generateNodeSelector(spec, r.Opts)
	ds.Spec.Template.Spec.Tolerations = generateTolerations(spec)
	ds.Spec.Template.Spec.Affinity = generateAffinity(spec.Spec.XpuManagerSpec.Affinity)

	cspec := &ds.Spec.Template.Spec

	secrets := []core.LocalObjectReference{}
	if r.Opts.SecretName != "" {
		secrets = append(secrets, core.LocalObjectReference{Name: r.Opts.SecretName})
	}
	if spec.Spec.PullSecret != nil {
		secrets = append(secrets, *spec.Spec.PullSecret)
	}

	if len(secrets) > 0 {
		cspec.ImagePullSecrets = secrets
	} else {
		cspec.ImagePullSecrets = nil
	}

	if r.Opts.OpenShift {
		_, _, _, saName := common.BuildOpenShiftNames(spec.Name, xpumResourcePart)
		cspec.ServiceAccountName = saName
	}
}

func (r *XpuManagerReconciler) createOpenShiftResourcesIfNotExists(ctx context.Context, cp *v1alpha.ClusterPolicy) error {
	sccName, roleName, bindingName, saName := common.BuildOpenShiftNames(cp.Name, xpumResourcePart)

	if err := common.CreateServiceAccount(ctx, r.Client, saName, r.Opts.Namespace); err != nil {
		return fmt.Errorf("failed to ensure XPUM ServiceAccount: %w", err)
	}

	if err := common.EnsureSCC(ctx, r.Client, buildXpuManagerSCC(sccName, xpumdBaseCapability(cp))); err != nil {
		return fmt.Errorf("failed to ensure XPUM SCC: %w", err)
	}

	if err := common.CreateSCCRole(ctx, r.Client, roleName, sccName); err != nil {
		return fmt.Errorf("failed to ensure XPUM SCC ClusterRole: %w", err)
	}

	if err := common.CreateSCCRoleBinding(ctx, r.Client, bindingName, roleName, saName, r.Opts.Namespace); err != nil {
		return fmt.Errorf("failed to ensure XPUM SCC ClusterRoleBinding: %w", err)
	}

	return nil
}

func (r *XpuManagerReconciler) cleanupOpenShiftResources(ctx context.Context, cpName string) {
	sccName, roleName, bindingName, saName := common.BuildOpenShiftNames(cpName, xpumResourcePart)

	common.DeleteOpenShiftSCCResources(ctx, r.Client, sccName, roleName, bindingName, saName, r.Opts.Namespace)
}

func (r *XpuManagerReconciler) buildDaemonSet(cp *v1alpha.ClusterPolicy, draClaim string, cfg xpumdConfig) *apps.DaemonSet {
	ds := deployments.XpuManagerDaemonset()

	r.updateDaemonSetObject(ds, cp, draClaim, cfg)

	return ds
}

func (r *XpuManagerReconciler) removeDeploymentIfExists(ctx context.Context, cp *v1alpha.ClusterPolicy) (ctrl.Result, error) {
	if r.Opts.OpenShift {
		r.cleanupOpenShiftResources(ctx, r.Opts.ReqName)
	}

	ds := &apps.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      r.buildDaemonSetName(r.Opts.ReqName),
			Namespace: r.Opts.Namespace,
		},
	}

	if err := r.Delete(ctx, ds); client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}

	if cp != nil {
		cp.Status.XPUManagerStatus = notAvailableStatus
	}

	klog.Info("XPU Manager deployment removed")

	return ctrl.Result{}, nil
}

func (r *XpuManagerReconciler) updateStatus(ctx context.Context, cp *v1alpha.ClusterPolicy) error {
	ds := &apps.DaemonSet{}
	if err := r.Get(ctx, client.ObjectKey{Name: r.buildDaemonSetName(cp.Name), Namespace: r.Opts.Namespace}, ds); err != nil {
		if errors.IsNotFound(err) {
			cp.Status.XPUManagerStatus = notAvailableStatus

			return nil
		}

		klog.Error(err, "unable to get XPU Manager DaemonSet to update status")

		return err
	}

	cp.Status.XPUManagerStatus = fmt.Sprintf("%d/%d",
		ds.Status.NumberReady, ds.Status.DesiredNumberScheduled)

	return nil
}

func (r *XpuManagerReconciler) Reconcile(ctx context.Context, cp *v1alpha.ClusterPolicy) (ctrl.Result, error) {
	_ = logf.FromContext(ctx)

	if shouldRemoveXpumd(cp) {
		return r.removeDeploymentIfExists(ctx, cp)
	}

	if r.Opts.OpenShift {
		if err := r.createOpenShiftResourcesIfNotExists(ctx, cp); err != nil {
			klog.Error(err, "unable to ensure OpenShift resources for XPU Manager")

			return ctrl.Result{}, err
		}
	}

	useDra := r.Opts.DRAEnable && cp.Spec.ResourceRegistration == resourceModeDRA
	var draClaim string

	if useDra {
		draClaim = cp.Name + "-monitor-claim"

		if err := r.checkAdminAccessLabel(ctx); err != nil {
			klog.Error(err)

			return ctrl.Result{}, err
		}

		// Ensure the claim exists
		if err := r.createMonitoringResourceClaim(ctx, cp, draClaim); err != nil {
			klog.Error(err, "unable to create ResourceClaimTemplate")

			return ctrl.Result{}, err
		}
	}

	cfg, err := r.generateXpumdConfigEntries(ctx, cp)
	if err != nil {
		klog.Error(err, "unable to create or fetch Xpumd config")

		return ctrl.Result{}, err
	}

	ds := r.buildDaemonSet(cp, draClaim, cfg)

	if _, err := controllerutil.CreateOrPatch(ctx, r.Client, ds, func() error {
		r.updateDaemonSetObject(ds, cp, draClaim, cfg)

		return nil
	}); err != nil {
		klog.Error(err, "unable to create or patch XPU Manager DaemonSet")

		return ctrl.Result{}, err
	}

	return ctrl.Result{}, r.updateStatus(ctx, cp)
}
