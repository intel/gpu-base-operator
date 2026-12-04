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
	"fmt"
	"slices"

	adreg "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"

	resv1 "k8s.io/api/resource/v1"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	v1alpha "github.com/intel/gpu-base-operator/api/v1alpha1"
	"github.com/intel/gpu-base-operator/config/deployments"
	"github.com/intel/gpu-base-operator/internal/controller/common"
)

type DRAReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Opts   common.ControllerOpts
}

const (
	draValue           = "intel-gpu-resource-driver-kubelet-plugin"
	healthCheckPort    = 51516
	vfioGpuDeviceClass = "gpu-vfio.intel.com"

	draStaticCDIVolume  = "cdi"
	draDynamicCDIVolume = "varruncdi"

	draResourcePart = "gpu-dra"
)

func (r *DRAReconciler) createDependencyComponentsIfMissing(ctx context.Context, cp *v1alpha.ClusterPolicy) error {
	objects := make([]client.Object, 0, 7)

	objName := fmt.Sprintf("%s-gpu-dra", cp.Name)

	// Service account
	sa := deployments.DynamicResourceAllocationServiceAccount()
	sa.Name = objName
	sa.Namespace = r.Opts.Namespace
	objects = append(objects, sa)

	// Cluster role
	cr := deployments.DynamicResourceAllocationClusterRole()
	cr.Name = objName
	objects = append(objects, cr)

	// Cluster role binding
	crb := deployments.DynamicResourceAllocationClusterRoleBinding()
	crb.Name = objName
	crb.Namespace = r.Opts.Namespace

	for i := range crb.Subjects {
		crb.Subjects[i].Namespace = r.Opts.Namespace
		crb.Subjects[i].Name = objName
	}
	crb.RoleRef.Name = objName
	objects = append(objects, crb)

	// Device classes are configured via ManageBinding setting in the CR.
	mb := cp.Spec.DynamicResourceAllocationSpec.ManageBinding

	// DRM device class
	objects = append(objects, deployments.DynamicResourceAllocationDeviceClass(!mb))

	// VFIO device class
	objects = append(objects, deployments.DynamicResourceAllocationDeviceClassVfio(!mb))

	// Validating admission policy
	ap := deployments.DynamicResourceAllocationValidatingAdmissionPolicy()
	ap.Name = objName
	ap.Spec.MatchConditions[0].Expression = fmt.Sprintf("request.userInfo.username == \"system:serviceaccount:%s:%s\"", r.Opts.Namespace, objName)
	objects = append(objects, ap)

	// Validating admission policy binding
	apb := deployments.DynamicResourceAllocationValidatingAdmissionPolicyBinding()
	apb.Name = objName
	apb.Spec.PolicyName = apb.Name
	objects = append(objects, apb)

	for _, o := range objects {
		if err := r.Create(ctx, o); err != nil {
			if errors.IsAlreadyExists(err) {
				klog.V(4).Infof("object already exists: %s (%+v)", o.GetName(), o.GetObjectKind().GroupVersionKind())

				continue
			}

			klog.Error(err, "unable to create object", "object", o)

			return err
		}
	}

	return nil
}

func (r *DRAReconciler) ensureDrmDeviceClass(ctx context.Context, manageBinding bool) {
	desired := deployments.DynamicResourceAllocationDeviceClass(!manageBinding)

	selectors := desired.Spec.Selectors

	if ret, err := controllerutil.CreateOrPatch(ctx, r.Client, desired, func() error {
		desired.Spec.Selectors = selectors

		return nil
	}); err != nil {
		klog.Error(err, "unable to create or patch DRM device class")
	} else {
		klog.V(4).Infof("DRM device class %s %s", desired.Name, ret)
	}
}

func (r *DRAReconciler) ensureVfioDeviceClass(ctx context.Context, manageBinding bool) {
	desired := deployments.DynamicResourceAllocationDeviceClassVfio(!manageBinding)

	selectors := desired.Spec.Selectors

	if ret, err := controllerutil.CreateOrPatch(ctx, r.Client, desired, func() error {
		desired.Spec.Selectors = selectors

		return nil
	}); err != nil {
		klog.Error(err, "unable to create or patch VFIO device class")
	} else {
		klog.V(4).Infof("VFIO device class %s %s", desired.Name, ret)
	}
}

func (r *DRAReconciler) deleteAll(ctx context.Context, crName string) error {
	klog.Info("Deleting all DRA related objects")

	objName := fmt.Sprintf("%s-gpu-dra", crName)

	objects := []client.Object{
		&core.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      objName,
				Namespace: r.Opts.Namespace,
			},
		},
		&rbac.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{
				Name: objName,
			},
		},
		&rbac.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:      objName,
				Namespace: r.Opts.Namespace,
			},
		},
		&resv1.DeviceClass{
			ObjectMeta: metav1.ObjectMeta{
				Name: common.GPUDeviceClass,
			},
		},
		&resv1.DeviceClass{
			ObjectMeta: metav1.ObjectMeta{
				Name: vfioGpuDeviceClass,
			},
		},
		&adreg.ValidatingAdmissionPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name: objName,
			},
		},
		&adreg.ValidatingAdmissionPolicyBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name: objName,
			},
		},
		&apps.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      objName,
				Namespace: r.Opts.Namespace,
			},
		},
	}

	if r.Opts.OpenShift {
		sccName, roleName, bindingName, _ := common.BuildOpenShiftNames(crName, draResourcePart)

		scc := &unstructured.Unstructured{}
		scc.SetAPIVersion(common.SCCAPIVersion)
		scc.SetKind(common.SCCKind)
		scc.SetName(sccName)

		objects = append(objects,
			scc,
			&rbac.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: roleName}},
			&rbac.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: bindingName}},
		)
	}

	for _, o := range objects {
		if err := r.Delete(ctx, o); err != nil {
			if errors.IsNotFound(err) {
				klog.V(4).Infof("unable to delete object, not found: %+v (%+v)", err, o)

				continue
			}

			klog.Error(err, "unable to delete object", "object", o)

			return err
		}
	}

	klog.Info("Objects deleted")

	return nil
}

func (r *DRAReconciler) createOpenShiftResourcesIfNotExists(ctx context.Context, crName string) error {
	sccName, roleName, bindingName, _ := common.BuildOpenShiftNames(crName, draResourcePart)
	// Use the same service account name as the DaemonSet, which is based on the CR name.
	saName := fmt.Sprintf("%s-gpu-dra", crName)

	if err := common.EnsureSCC(ctx, r.Client, buildDRASCC(sccName)); err != nil {
		klog.Error(err, "unable to ensure DRA SCC")

		return err
	}

	if err := common.CreateSCCRole(ctx, r.Client, roleName, sccName); err != nil {
		klog.Error(err, "unable to ensure DRA SCC ClusterRole")

		return err
	}

	if err := common.CreateSCCRoleBinding(ctx, r.Client, bindingName, roleName, saName, r.Opts.Namespace); err != nil {
		klog.Error(err, "unable to ensure DRA SCC ClusterRoleBinding")

		return err
	}

	return nil
}

func addHealthCheckIfMissing(container *core.Container, port int32) {
	for _, p := range container.Ports {
		if p.ContainerPort == port {
			// If port is already there, we assume the health check is already set up.
			return
		}
	}

	service := "liveness"

	container.Ports = append(container.Ports, core.ContainerPort{
		Name:          "healthcheck",
		ContainerPort: port,
		Protocol:      core.ProtocolTCP,
	})

	container.StartupProbe = &core.Probe{
		SuccessThreshold: 1,
		FailureThreshold: 60,
		PeriodSeconds:    10,
		TimeoutSeconds:   10,
		ProbeHandler: core.ProbeHandler{
			GRPC: &core.GRPCAction{
				Port:    port,
				Service: &service,
			},
		},
	}

	container.LivenessProbe = &core.Probe{
		SuccessThreshold: 1,
		FailureThreshold: 3,
		PeriodSeconds:    30,
		TimeoutSeconds:   10,
		ProbeHandler: core.ProbeHandler{
			GRPC: &core.GRPCAction{
				Port:    port,
				Service: &service,
			},
		},
	}
}

// removeHealthCheckIfExists drops the health check port and probes. The probes
// are cleared even without the port: resetFromManifest already removes the port,
// and the manifest itself has no probes.
func removeHealthCheckIfExists(container *core.Container) {
	container.Ports = slices.DeleteFunc(container.Ports, func(p core.ContainerPort) bool { return p.Name == "healthcheck" })
	container.StartupProbe = nil
	container.LivenessProbe = nil
}

func (r *DRAReconciler) buildDaemonSetName(crName string) string {
	return fmt.Sprintf("%s-gpu-dra", crName)
}

func (r *DRAReconciler) updateDaemonSetObject(ds *apps.DaemonSet, spec *v1alpha.ClusterPolicy) {
	name := r.buildDaemonSetName(spec.Name)

	ds.Name = name
	ds.Namespace = r.Opts.Namespace
	ds.Labels[ownerKey] = spec.Name

	ds.Spec.Template.Spec.ServiceAccountName = name

	dspec := spec.Spec.DynamicResourceAllocationSpec

	ds.Spec.Template.Spec.Containers[0].Image = dspec.Image
	ds.Spec.Template.Spec.Containers[0].Args = r.generateArgs(spec)
	ds.Spec.Template.Spec.NodeSelector = generateNodeSelector(spec, r.Opts)
	ds.Spec.Template.Spec.Tolerations = generateTolerations(spec)
	ds.Spec.Template.Spec.Affinity = generateAffinity(spec.Spec.DynamicResourceAllocationSpec.Affinity)

	cspec := &ds.Spec.Template.Spec

	// Volumes, mounts, ports and security context always come from the embedded
	// manifest, so that manifest changes reach DaemonSets created by older
	// operator versions. The health check and OpenShift settings are applied on top.
	resetFromManifest(cspec, &deployments.DynamicResourceAllocationDaemonset().Spec.Template.Spec)

	cdi := spec.Spec.CDI.WithDefaults()
	setHostPath(cspec.Volumes, draStaticCDIVolume, cdi.StaticHostPath)
	setHostPath(cspec.Volumes, draDynamicCDIVolume, cdi.DynamicHostPath)

	// Enable health check for the DRA Pod
	if spec.Spec.DynamicResourceAllocationSpec.PodHealthCheck {
		addHealthCheckIfMissing(&cspec.Containers[0], healthCheckPort)
	} else {
		removeHealthCheckIfExists(&cspec.Containers[0])
	}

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
		// On OpenShift, SELinux labels the container process as container_t which cannot
		// write to host directories (e.g. /etc/cdi labeled etc_t). spc_t bypasses SELinux
		// confinement for the container so it can write CDI specs to the host filesystem.
		if cspec.Containers[0].SecurityContext == nil {
			cspec.Containers[0].SecurityContext = &core.SecurityContext{}
		}

		cspec.Containers[0].SecurityContext.SELinuxOptions = &core.SELinuxOptions{
			Type: "spc_t",
		}
	}
}

func (r *DRAReconciler) buildDraDaemonset(spec *v1alpha.ClusterPolicy) *apps.DaemonSet {
	ds := deployments.DynamicResourceAllocationDaemonset()

	r.updateDaemonSetObject(ds, spec)

	return ds
}

func (r *DRAReconciler) updateStatus(ctx context.Context, cp *v1alpha.ClusterPolicy) error {
	ds := &apps.DaemonSet{}
	if err := r.Get(ctx, client.ObjectKey{Name: r.buildDaemonSetName(cp.Name), Namespace: r.Opts.Namespace}, ds); err != nil {
		if errors.IsNotFound(err) {
			cp.Status.DRAStatus = notAvailableStatus

			return nil
		}

		klog.Error(err, "unable to get DRA DaemonSet to update status")

		return err
	}

	cp.Status.DRAStatus = fmt.Sprintf("%d/%d",
		ds.Status.NumberReady, ds.Status.DesiredNumberScheduled)

	return nil
}

func (r *DRAReconciler) removeDeploymentIfExists(ctx context.Context, cp *v1alpha.ClusterPolicy) (ctrl.Result, error) {
	// If there are any allocated ResourceClaims, removal of DRA will cause
	// the Pods using them to be stuck at Terminating.
	// Requeue and try again later.
	if anyAllocatedResourceClaims(ctx, r.Client, common.GPUDeviceClass) {
		return ctrl.Result{RequeueAfter: r.Opts.RequeueDelay}, common.RequeueReconcileErr{}
	}

	if err := r.deleteAll(ctx, r.Opts.ReqName); err != nil {
		return ctrl.Result{}, err
	}

	if cp != nil {
		cp.Status.DRAStatus = notAvailableStatus
	}

	klog.Info("DRA deployment removed")

	return ctrl.Result{}, nil
}

func (r *DRAReconciler) generateArgs(spec *v1alpha.ClusterPolicy) []string {
	targetLevel := int32(0)

	targetLevel = max(targetLevel, spec.Spec.DynamicResourceAllocationSpec.LogLevel)
	targetLevel = max(targetLevel, spec.Spec.LogLevel)

	args := []string{fmt.Sprintf("-v=%d", targetLevel)}

	if spec.Spec.ResourceMonitoring {
		args = append(args,
			"--health-monitoring=true",
			fmt.Sprintf("--xpumd-socket=%s", xpumdSocketPath))
	}

	if spec.Spec.DynamicResourceAllocationSpec.PodHealthCheck {
		args = append(args, fmt.Sprintf("--healthcheck-port=%d", healthCheckPort))
	} else {
		args = append(args, "--healthcheck-port=-1")
	}

	manageBinding := "false"
	if spec.Spec.DynamicResourceAllocationSpec.ManageBinding {
		manageBinding = "true"
	}

	args = append(args, fmt.Sprintf("--manage-binding=%s", manageBinding))

	return args
}

func (r *DRAReconciler) Reconcile(ctx context.Context, cp *v1alpha.ClusterPolicy) (ctrl.Result, error) {
	_ = logf.FromContext(ctx)

	// If DRA is not enable in the cluster, we shouldn't cause errors in trying to do things.
	if !r.Opts.DRAEnable {
		if cp != nil && cp.Spec.ResourceRegistration == resourceModeDRA {
			addIfMissing(&cp.Status.Errors, draNotEnabledMsg)
		}

		return ctrl.Result{}, nil
	}

	if shouldRemoveDRA(cp) {
		return r.removeDeploymentIfExists(ctx, cp)
	}

	if r.Opts.OpenShift {
		if err := r.createOpenShiftResourcesIfNotExists(ctx, cp.Name); err != nil {
			klog.Error(err, "unable to ensure OpenShift resources for DRA")

			return ctrl.Result{}, err
		}
	}

	if err := r.createDependencyComponentsIfMissing(ctx, cp); err != nil {
		klog.Error(err, "unable to create dependency components for DRA")

		return ctrl.Result{}, err
	}

	manageBinding := cp.Spec.DynamicResourceAllocationSpec.ManageBinding

	r.ensureDrmDeviceClass(ctx, manageBinding)
	r.ensureVfioDeviceClass(ctx, manageBinding)

	ds := r.buildDraDaemonset(cp)

	_, err := controllerutil.CreateOrPatch(ctx, r.Client, ds, func() error {
		r.updateDaemonSetObject(ds, cp)

		return nil
	})
	if err != nil {
		klog.Error(err, "unable to create or patch DRA DaemonSet")

		return ctrl.Result{}, err
	}

	return ctrl.Result{}, r.updateStatus(ctx, cp)
}
