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

package e2e

import (
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	samples "github.com/intel/gpu-base-operator/config/samples"
	"github.com/intel/gpu-base-operator/test/utils"
)

// Images the specs use besides the operator's own components. scripts/e2e-airgap-images.sh
// reads the '<name>Image = "<ref>"' lines below, so keep them in that form.
const (
	// Test workload in config/test/base/pod.yaml, and the workloads the firmware update,
	// recovery and binding specs drain or bind GPUs from.
	workloadImage = "ubuntu:24.04"
	nmapImage     = "instrumentisto/nmap"
	testsslImage  = "drwetter/testssl.sh:3.2"
	// Crashlog writer pod of the OTLP crashlog spec.
	busyboxImage = "busybox:1.37"
	// In-cluster registry the firmware update and recovery specs push their images to.
	registryImage = "registry:2"

	// Hardcoded for now: they follow the NFD and Kueue chart versions in
	// charts/gpu-base-operator/Chart.yaml (NFD also config/nfd), prometheusOperatorVersion
	// in test/utils/utils.go and config/test/prometheus/prometheus.yaml.
	nfdImage                      = "registry.k8s.io/nfd/node-feature-discovery:v0.19.0"
	kueueImage                    = "registry.k8s.io/kueue/kueue:v0.19.10"
	prometheusOperatorImage       = "quay.io/prometheus-operator/prometheus-operator:v0.87.0"
	prometheusConfigReloaderImage = "quay.io/prometheus-operator/prometheus-config-reloader:v0.87.0"
	prometheusImage               = "quay.io/prometheus/prometheus:v3.8.0"
)

// imagesByLabel maps spec labels to the images the specs carrying them need. The functions
// are only called for labels of specs that run.
var imagesByLabel = map[string]func() []string{
	"deviceplugin": func() []string { return []string{samples.DevicePluginImage(), workloadImage} },
	"dra":          func() []string { return []string{samples.DRAImage(), workloadImage} },
	"xpum":         func() []string { return []string{samples.XpuManagerImage()} },
	"nfd":          func() []string { return []string{nfdImage} },
	"kueue":        func() []string { return []string{kueueImage} },
	"prometheus": func() []string {
		return []string{prometheusOperatorImage, prometheusConfigReloaderImage, prometheusImage}
	},
	"tls":      func() []string { return []string{testsslImage} },
	"ports":    func() []string { return []string{nmapImage} },
	"crashlog": func() []string { return []string{busyboxImage} },
}

// The firmware update, recovery and KubeVirt specs aren't in imagesByLabel: their BeforeAll or
// spec skips without the env variables naming a GPU, and the suite's BeforeEach runs before
// BeforeAll, so pulling by label would pull for specs that then skip. They call ensureImages
// after the skip checks instead. The images built with 'make docker-build-e2e'
// (fwUpdaterMockImage, gpuHangImage) only exist in the host's docker and are always loaded from
// there, whatever E2E_PREPULL is.

// imagesForLabels returns the images needed by a spec with the given labels, without duplicates.
func imagesForLabels(labels []string) []string {
	var images []string

	for _, label := range labels {
		if f, ok := imagesByLabel[label]; ok {
			images = append(images, f()...)
		}
	}

	slices.Sort(images)

	return slices.Compact(images)
}

// ensureImages makes the images available in Kind as E2E_PREPULL selects, doing nothing when it
// is "none".
func ensureImages(images ...string) {
	GinkgoHelper()

	if len(images) == 0 || prepullMode == utils.PrepullNone {
		return
	}

	By("ensuring images " + strings.Join(images, ", "))
	Expect(utils.EnsureImages(prepullMode, images...)).To(Succeed(), "Failed to make images available in Kind")
}
