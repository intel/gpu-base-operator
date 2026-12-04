/*
Copyright 2026 Intel Corporation. All Rights Reserved.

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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha "github.com/intel/gpu-base-operator/api/v1alpha1"
	"github.com/intel/gpu-base-operator/config/deployments"
	"github.com/intel/gpu-base-operator/internal/controller/common"
)

const staleVolume = "stale-from-old-operator"

func volumeNameSet(spec *v1.PodSpec) []string {
	names := []string{}
	for _, v := range spec.Volumes {
		names = append(names, v.Name)
	}

	return names
}

func mountNameSet(spec *v1.PodSpec) []string {
	names := []string{}
	for _, m := range spec.Containers[0].VolumeMounts {
		names = append(names, m.Name)
	}

	return names
}

var _ = Describe("DaemonSet volumes across operator upgrades", func() {
	const ns = "ds-volumes"

	cp := &v1alpha.ClusterPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "ds-volumes"},
		Spec: v1alpha.ClusterPolicySpec{
			ResourceMonitoring: true,
			DevicePluginSpec:   v1alpha.DevicePluginSpec{PluginImage: "intel/intel-gpu-plugin:test"},
			DynamicResourceAllocationSpec: v1alpha.DynamicResourceAllocationSpec{
				Image:          "intel/intel-gpu-dra:test",
				PodHealthCheck: true,
			},
			XpuManagerSpec: v1alpha.XpuManagerSpec{
				Image:    "intel/xpumanager:test",
				CrashLog: true,
				InfoLogs: true,
			},
		},
	}
	opts := common.ControllerOpts{Namespace: ns, ReqName: cp.Name}

	dp := &DevicePluginReconciler{Opts: opts}
	dra := &DRAReconciler{Opts: opts}
	xpum := &XpuManagerReconciler{Opts: opts}

	BeforeEach(func() {
		err := k8sClient.Create(context.Background(), &v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
		Expect(client.IgnoreAlreadyExists(err)).To(Succeed())
	})

	DescribeTable("drops volumes the manifest no longer has, restores its security context and is stable once updated",
		func(update func(*apps.DaemonSet), base *apps.DaemonSet, optional []string) {
			ctx := context.Background()

			By("creating a DaemonSet that carries a volume an older manifest had")
			ds := base.DeepCopy()
			update(ds)
			spec := &ds.Spec.Template.Spec
			spec.Volumes = append(spec.Volumes, v1.Volume{
				Name:         staleVolume,
				VolumeSource: v1.VolumeSource{HostPath: &v1.HostPathVolumeSource{Path: "/stale"}},
			})
			spec.Containers[0].VolumeMounts = append(spec.Containers[0].VolumeMounts,
				v1.VolumeMount{Name: staleVolume, MountPath: "/stale"})
			wantSecurityContext := spec.Containers[0].SecurityContext.DeepCopy()
			spec.Containers[0].SecurityContext = &v1.SecurityContext{ReadOnlyRootFilesystem: ptr.To(false)}
			Expect(k8sClient.Create(ctx, ds)).To(Succeed())
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, ds)).To(Succeed()) })

			By("applying the mutation to the live object, as CreateOrPatch does")
			update(ds)

			wantVolumes := append(volumeNameSet(&base.Spec.Template.Spec), optional...)
			wantMounts := append(mountNameSet(&base.Spec.Template.Spec), optional...)
			Expect(volumeNameSet(&ds.Spec.Template.Spec)).To(ConsistOf(wantVolumes))
			Expect(mountNameSet(&ds.Spec.Template.Spec)).To(ConsistOf(wantMounts))
			Expect(ds.Spec.Template.Spec.Containers[0].SecurityContext).To(Equal(wantSecurityContext))

			Expect(k8sClient.Update(ctx, ds)).To(Succeed())

			By("re-applying the mutation to the server-defaulted object")
			live := &apps.DaemonSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ds), live)).To(Succeed())
			mutated := live.DeepCopy()
			update(mutated)
			Expect(equality.Semantic.DeepEqual(live.Spec, mutated.Spec)).To(BeTrue(),
				"a second reconcile would patch the DaemonSet")
		},
		Entry("device plugin",
			func(ds *apps.DaemonSet) { dp.updateDaemonSetObject(ds, cp) },
			deployments.DevicePluginDaemonset(), []string{xpumdVolumeName}),
		Entry("DRA",
			func(ds *apps.DaemonSet) { dra.updateDaemonSetObject(ds, cp) },
			deployments.DynamicResourceAllocationDaemonset(), []string{}),
		Entry("XPU-Manager",
			func(ds *apps.DaemonSet) {
				xpum.updateDaemonSetObject(ds, cp, "", xpumdConfig{cmName: "otel-config", hash: "hash", healthCheck: true})
			},
			deployments.XpuManagerDaemonset(), []string{crashlogVolume, tracefsVolume}),
	)
})
