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

package e2e

import (
	"fmt"
	"os"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/intel/gpu-base-operator/test/utils"
)

var (
	// Optional Environment Variables:
	// - CERT_MANAGER_INSTALL_SKIP=true: Skips CertManager installation during test setup.
	// These variables are useful if CertManager is already installed, avoiding
	// re-installation and conflicts.
	skipCertManagerInstall = false
	// skipCertManagerInstall = os.Getenv("CERT_MANAGER_INSTALL_SKIP") == "true"
	// isCertManagerAlreadyInstalled will be set true when CertManager CRDs be found on the cluster
	isCertManagerAlreadyInstalled = false

	// operatorImageOverride is the operator image given with E2E_OPERATOR_IMAGE, e.g.
	// E2E_OPERATOR_IMAGE=registry.local/my-operator:test. When set, the image is loaded
	// into Kind and both the kustomize (config/default) and Helm deployments use it
	// instead of the image they reference by default.
	operatorImageOverride = os.Getenv(operatorImageEnv)

	// prepullMode selects how the images a spec needs are made available in Kind before the
	// spec starts, given with E2E_PREPULL:
	// - none: nothing is pre-pulled, the kubelet pulls images as Pods start.
	// - host (default): images are pulled with the host's docker, unless the host already has
	//   them, and loaded into Kind. Digest references are pulled inside the Kind nodes.
	// - kind: images are pulled with containerd inside the Kind nodes.
	prepullMode utils.PrepullMode

	// projectImage is the name of the image which will be build and loaded
	// with the code source changes to be tested.
	projectImage = defaultProjectImage
)

const (
	operatorImageEnv    = "E2E_OPERATOR_IMAGE"
	prepullEnv          = "E2E_PREPULL"
	defaultProjectImage = "ghcr.io/intel/intel-gpu-base-operator:devel"
)

func init() {
	if operatorImageOverride != "" {
		projectImage = operatorImageOverride
	}
}

// TestE2E runs the end-to-end (e2e) test suite for the project. These tests execute in an isolated,
// temporary environment to validate project changes with the purposed to be used in CI jobs.
// The default setup requires Kind, builds/loads the Manager Docker image locally, and installs
// CertManager.
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	logf("Starting intel-gpu-base-operator integration test suite")
	RunSpecs(t, "e2e suite")
}

var _ = BeforeSuite(func() {
	By("verify that collateral tools are installed")
	err := utils.CheckInstalledToolsOnHost()
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Not all required tools are installed")

	prepullMode, err = utils.ParsePrepullMode(os.Getenv(prepullEnv))
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Invalid "+prepullEnv)
	_, _ = fmt.Fprintf(GinkgoWriter, "image pre-pull mode: %s\n", prepullMode)

	By("loading the manager(Operator) image " + projectImage + " on Kind")
	err = utils.LoadOperatorImageToKindCluster(projectImage)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Failed to load the manager(Operator) image into Kind")

	By("Setup kubeconfig for the cluster")
	err = utils.SetupKubeConfigForCluster()
	Expect(err).NotTo(HaveOccurred(), "Failed to setup kubeconfig for the Kind cluster")

	// The tests-e2e are intended to run on a temporary cluster that is created and destroyed for testing.
	// To prevent errors when tests run in environments with CertManager already installed,
	// we check for its presence before execution.
	// Setup CertManager before the suite if not skipped and if not already installed
	if !skipCertManagerInstall {
		By("checking if cert manager is installed already")
		isCertManagerAlreadyInstalled = utils.IsCertManagerCRDsInstalled()
		if !isCertManagerAlreadyInstalled {
			logf("Installing CertManager...")
			Expect(utils.InstallCertManager()).To(Succeed(), "Failed to install CertManager")
		} else {
			logf("WARNING: CertManager is already installed. Skipping installation...")
		}
	}
})

// Pull the images a spec needs, as determined by its labels, before the spec starts. Pulling
// inside the spec would eat into its Eventually timeouts, and a failed pull is reported as such
// instead of as a Pod that never became ready.
var _ = BeforeEach(func() {
	ensureImages(imagesForLabels(CurrentSpecReport().Labels())...)
})

var _ = AfterSuite(func() {
	// Teardown CertManager after the suite if not skipped and if it was not already installed
	// if !skipCertManagerInstall && !isCertManagerAlreadyInstalled {
	// 	logf("Uninstalling CertManager...")
	// 	utils.UninstallCertManager()
	// }
})
