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

package utils

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/distribution/reference"
	. "github.com/onsi/ginkgo/v2" // nolint:revive,staticcheck
)

const (
	prometheusOperatorVersion = "v0.87.0"
	prometheusOperatorURL     = "https://github.com/prometheus-operator/prometheus-operator/" +
		"releases/download/%s/bundle.yaml"

	certmanagerVersion = "v1.16.3"
	certmanagerURLTmpl = "https://github.com/cert-manager/cert-manager/releases/download/%s/cert-manager.yaml"

	kindDefaultName = "kind"
)

func warnError(err error) {
	_, _ = fmt.Fprintf(GinkgoWriter, "warning: %v\n", err)
}

// Run executes the provided command within this context
func Run(cmd *exec.Cmd) (string, error) {
	dir, _ := GetProjectDir()
	cmd.Dir = dir

	if err := os.Chdir(cmd.Dir); err != nil {
		_, _ = fmt.Fprintf(GinkgoWriter, "chdir dir: %q\n", err)
	}

	cmd.Env = append(os.Environ(), "GO111MODULE=on")
	command := strings.Join(cmd.Args, " ")
	// Ignore more detailed logging unless needed
	// _, _ = fmt.Fprintf(GinkgoWriter, "running: %q\n", command)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("%q failed with error %q: %w", command, string(output), err)
	}

	return string(output), nil
}

// InstallPrometheusOperator installs the prometheus Operator to be used to export the enabled metrics.
func InstallPrometheusOperator() error {
	url := fmt.Sprintf(prometheusOperatorURL, prometheusOperatorVersion)
	cmd := exec.Command("kubectl", "create", "-f", url)
	if _, err := Run(cmd); err != nil {
		return err
	}

	// deploy local prometheus CR
	path := "config/test/prometheus/prometheus.yaml"
	cmd = exec.Command("kubectl", "apply", "-f", path)
	_, err := Run(cmd)

	return err
}

// UninstallPrometheusOperator uninstalls the prometheus
func UninstallPrometheusOperator() {
	// uninstall prometheus CR
	path := "config/test/prometheus/prometheus.yaml"
	cmd := exec.Command("kubectl", "delete", "-f", path)
	if _, err := Run(cmd); err != nil {
		warnError(err)
	}

	url := fmt.Sprintf(prometheusOperatorURL, prometheusOperatorVersion)
	cmd = exec.Command("kubectl", "delete", "-f", url)
	if _, err := Run(cmd); err != nil {
		warnError(err)
	}
}

// IsPrometheusCRDsInstalled checks if any Prometheus CRDs are installed
// by verifying the existence of key CRDs related to Prometheus.
func IsPrometheusCRDsInstalled() bool {
	// List of common Prometheus CRDs
	prometheusCRDs := []string{
		"prometheuses.monitoring.coreos.com",
		"prometheusrules.monitoring.coreos.com",
		"prometheusagents.monitoring.coreos.com",
	}

	cmd := exec.Command("kubectl", "get", "crds", "-o", "custom-columns=NAME:.metadata.name")
	output, err := Run(cmd)
	if err != nil {
		return false
	}
	crdList := GetNonEmptyLines(output)
	for _, crd := range prometheusCRDs {
		for _, line := range crdList {
			if strings.Contains(line, crd) {
				return true
			}
		}
	}

	return false
}

// UninstallCertManager uninstalls the cert manager
func UninstallCertManager() {
	url := fmt.Sprintf(certmanagerURLTmpl, certmanagerVersion)
	cmd := exec.Command("kubectl", "delete", "-f", url)
	if _, err := Run(cmd); err != nil {
		warnError(err)
	}
}

// InstallCertManager installs the cert manager bundle.
func InstallCertManager() error {
	url := fmt.Sprintf(certmanagerURLTmpl, certmanagerVersion)
	cmd := exec.Command("kubectl", "apply", "-f", url)
	if _, err := Run(cmd); err != nil {
		return err
	}

	// Wait for all cert-manager deployments to be ready. The cainjector must be
	// available before the webhook can start serving (it injects the CA bundle).
	for _, deploy := range []string{"cert-manager", "cert-manager-cainjector", "cert-manager-webhook"} {
		cmd = exec.Command("kubectl", "wait", "deployment.apps/"+deploy,
			"--for", "condition=Available",
			"--namespace", "cert-manager",
			"--timeout", "5m",
		)
		if _, err := Run(cmd); err != nil {
			return err
		}
	}

	return waitForCertManagerWebhook()
}

// waitForCertManagerWebhook polls until the cert-manager admission webhook is
// actively serving requests by performing a server-side dry-run of a simple
// Issuer resource. This is necessary because the webhook pod may be Running
// while cert-manager-cainjector is still injecting the CA bundle.
func waitForCertManagerWebhook() error {
	const selfSignedIssuerYAML = `apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: webhook-readiness-check
  namespace: default
spec:
  selfSigned: {}`

	tmpFile, err := os.CreateTemp("", "cert-manager-issuer-*.yaml")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}

	// nolint:errcheck
	defer os.Remove(tmpFile.Name())

	if _, err = tmpFile.WriteString(selfSignedIssuerYAML); err != nil {
		return fmt.Errorf("failed to write temp file: %w", err)
	}

	if err = tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		cmd := exec.Command("kubectl", "apply", "--dry-run=server", "-f", tmpFile.Name())
		if _, err = Run(cmd); err == nil {
			return nil
		}
		time.Sleep(5 * time.Second)
	}

	return fmt.Errorf("timed out waiting for cert-manager webhook to be ready")
}

func lookupClusterName() string {
	cluster := kindDefaultName
	if v, ok := os.LookupEnv("KIND_CLUSTER"); ok {
		cluster = v
	}

	return cluster
}

// IsCertManagerCRDsInstalled checks if any Cert Manager CRDs are installed
// by verifying the existence of key CRDs related to Cert Manager.
func IsCertManagerCRDsInstalled() bool {
	// List of common Cert Manager CRDs
	certManagerCRDs := []string{
		"certificates.cert-manager.io",
		"issuers.cert-manager.io",
		"clusterissuers.cert-manager.io",
		"certificaterequests.cert-manager.io",
		"orders.acme.cert-manager.io",
		"challenges.acme.cert-manager.io",
	}

	// Execute the kubectl command to get all CRDs
	cmd := exec.Command("kubectl", "get", "crds")
	output, err := Run(cmd)
	if err != nil {
		return false
	}

	// Check if any of the Cert Manager CRDs are present
	crdList := GetNonEmptyLines(output)
	for _, crd := range certManagerCRDs {
		for _, line := range crdList {
			if strings.Contains(line, crd) {
				return true
			}
		}
	}

	return false
}

func CheckInstalledToolsOnHost() error {
	requiredTools := []string{"kubectl", "jq", "kind", "kustomize"}

	for _, tool := range requiredTools {
		_, err := exec.LookPath(tool)
		if err != nil {
			return fmt.Errorf("required tool %q is not installed or not found in PATH", tool)
		}
	}

	return nil
}

// LoadImageToKindClusterWithName loads a local docker image to the kind cluster
func LoadImageToKindClusterWithName(name string) error {
	cluster := lookupClusterName()

	kindOptions := []string{"load", "docker-image", name, "--name", cluster}
	cmd := exec.Command("kind", kindOptions...)
	_, err := Run(cmd)
	return err
}

// PullImageInKindNode pulls the image with containerd inside the Kind node.
func PullImageInKindNode(node, image string) error {
	dockerOptions := []string{"exec", node, "ctr", "-n", "k8s.io", "images", "pull",
		"--hosts-dir", "/etc/containerd/certs.d", image}
	cmd := exec.Command("docker", dockerOptions...)
	_, err := Run(cmd)

	return err
}

// LoadOperatorImageToKindCluster makes the operator image available in the Kind cluster.
// An image found in the local docker image store (e.g. one built with 'make docker-build')
// is loaded with 'kind load'. Digest references and images missing locally are pulled
// inside the Kind node instead, as 'kind load docker-image' stores digest references
// under a different name and Pods would then fail to find them.
func LoadOperatorImageToKindCluster(image string) error {
	if !strings.Contains(image, "@") && imageInHostDocker(image) {
		return LoadImageToKindClusterWithName(image)
	}

	return PullImageInKindNode(lookupClusterName()+"-control-plane", image)
}

// PrepullMode selects how EnsureImages makes images available in the Kind cluster.
type PrepullMode string

const (
	// PrepullNone doesn't pre-pull anything; the kubelet pulls images when Pods start.
	PrepullNone PrepullMode = "none"
	// PrepullHost pulls images with the host's docker, unless the host already has them, and
	// loads them into the Kind nodes. Digest references are pulled inside the nodes.
	PrepullHost PrepullMode = "host"
	// PrepullKind pulls every image with containerd inside the Kind nodes.
	PrepullKind PrepullMode = "kind"
)

// ParsePrepullMode parses a PrepullMode, an empty value meaning PrepullHost.
func ParsePrepullMode(value string) (PrepullMode, error) {
	switch mode := PrepullMode(strings.ToLower(strings.TrimSpace(value))); mode {
	case "":
		return PrepullHost, nil
	case PrepullNone, PrepullHost, PrepullKind:
		return mode, nil
	default:
		return "", fmt.Errorf("unknown pre-pull mode %q, expected one of %q, %q or %q",
			value, PrepullNone, PrepullHost, PrepullKind)
	}
}

// ensuredImages records the images EnsureImages has already made available, so that
// asking for the same image again from another spec costs nothing.
var ensuredImages = map[string]struct{}{}

// EnsureImages makes the images available in every node of the Kind cluster as selected by
// mode, handling only the ones a node doesn't already have. Images imported beforehand, e.g.
// with 'scripts/e2e-airgap-images.sh load-kind', are left as they are. PrepullNone does nothing.
func EnsureImages(mode PrepullMode, images ...string) error {
	if mode == PrepullNone {
		return nil
	}

	cluster := lookupClusterName()

	output, err := Run(exec.Command("kind", "get", "nodes", "--name", cluster))
	if err != nil {
		return err
	}

	nodes := GetNonEmptyLines(output)
	if len(nodes) == 0 {
		return fmt.Errorf("no nodes found in Kind cluster %q", cluster)
	}

	for _, image := range images {
		if _, ok := ensuredImages[image]; ok {
			continue
		}

		if err := ensureImage(mode, nodes, image); err != nil {
			return err
		}

		ensuredImages[image] = struct{}{}
	}

	return nil
}

func ensureImage(mode PrepullMode, nodes []string, image string) error {
	var missing []string

	for _, node := range nodes {
		if !imageInKindNode(node, image) {
			missing = append(missing, node)
		}
	}

	if len(missing) == 0 {
		_, _ = fmt.Fprintf(GinkgoWriter, "image %s already present in Kind\n", image)
		return nil
	}

	// If the image reference includes a digest (@), it needs to be pulled from inside the Kind node.
	// 'kind load docker-image <image>' stores the image under a different name and Pods will fail to
	// run later in the tests.
	if mode == PrepullKind || strings.Contains(image, "@") {
		By("pulling image " + image + " inside kind nodes")

		return pullImageInKindNodes(missing, image)
	}

	By("pulling image " + image + " with host docker and loading it to kind")

	// Use the host's copy of the image when there is one, and pull it only when it's missing.
	if imageInHostDocker(image) {
		_, _ = fmt.Fprintf(GinkgoWriter, "image %s found in host docker, not pulling\n", image)
	} else if _, err := Run(exec.Command("docker", "pull", image)); err != nil {
		return err
	}

	return loadHostImageToKindNodes(missing, image)
}

// pullImageInKindNodes pulls the image with containerd in the given Kind nodes. ctr, unlike
// the kubelet, doesn't normalize references, so short names like "ubuntu:24.04" are expanded
// to "docker.io/library/ubuntu:24.04" first.
func pullImageInKindNodes(nodes []string, image string) error {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return fmt.Errorf("parsing image reference %q: %w", image, err)
	}

	fullRef := reference.TagNameOnly(named).String()

	for _, node := range nodes {
		if err := PullImageInKindNode(node, fullRef); err != nil {
			return err
		}
	}

	return nil
}

// loadHostImageToKindNodes copies an image from the host's docker image store to the Kind nodes.
//
// 'kind load docker-image' imports with 'ctr images import --all-platforms'. With docker's
// containerd image store, 'docker save' exports the image's whole multi-platform index while
// the host only has its own platform's content, and the import fails with
// 'ctr: content digest ... not found'. In that case only the host platform is saved and imported.
func loadHostImageToKindNodes(nodes []string, image string) error {
	kindErr := LoadImageToKindClusterWithName(image)
	if kindErr == nil {
		return nil
	}

	platform := "linux/" + runtime.GOARCH

	_, _ = fmt.Fprintf(GinkgoWriter, "kind load of %s failed, importing only %s: %v\n", image, platform, kindErr)

	for _, node := range nodes {
		cmd := exec.Command("bash", "-o", "pipefail", "-c",
			`docker save --platform "$1" "$2" | `+
				`docker exec -i "$3" ctr -n k8s.io images import --digests --snapshotter=overlayfs -`,
			"_", platform, image, node)
		if _, err := Run(cmd); err != nil {
			return fmt.Errorf("%w; platform-specific import also failed: %w", kindErr, err)
		}
	}

	return nil
}

// imageInHostDocker reports whether the host's docker image store has the image.
func imageInHostDocker(image string) bool {
	_, err := Run(exec.Command("docker", "image", "inspect", image))

	return err == nil
}

// imageInKindNode reports whether the container runtime of the Kind node has the image. The
// lookup goes through CRI like the kubelet's, so short names such as "ubuntu:24.04" are
// normalized the same way as in Pod specs.
func imageInKindNode(node, image string) bool {
	cmd := exec.Command("docker", "exec", node, "crictl", "inspecti", "-q", image)
	_, err := Run(cmd)

	return err == nil
}

// Setup kubeconfig for kind cluster
func SetupKubeConfigForCluster() error {
	cluster := lookupClusterName()

	kindOptions := []string{"cluster-info", "--context", "kind-" + cluster}
	cmd := exec.Command("kubectl", kindOptions...)
	_, err := Run(cmd)

	return err
}

// GetNonEmptyLines converts given command output string into individual objects
// according to line breakers, and ignores the empty elements in it.
func GetNonEmptyLines(output string) []string {
	var res []string
	elements := strings.Split(output, "\n")
	for _, element := range elements {
		if element != "" {
			res = append(res, element)
		}
	}

	return res
}

// GetProjectDir will return the directory where the project is
func GetProjectDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return wd, fmt.Errorf("failed to get current working directory: %w", err)
	}
	wd = strings.ReplaceAll(wd, "/test/e2e", "")
	return wd, nil
}

// UncommentCode searches for target in the file and remove the comment prefix
// of the target content. The target content may span multiple lines.
func UncommentCode(filename, target, prefix string) error {
	// false positive
	// nolint:gosec
	content, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", filename, err)
	}
	strContent := string(content)

	idx := strings.Index(strContent, target)
	if idx < 0 {
		return fmt.Errorf("unable to find the code %q to be uncomment", target)
	}

	out := new(bytes.Buffer)
	_, err = out.Write(content[:idx])
	if err != nil {
		return fmt.Errorf("failed to write to output: %w", err)
	}

	scanner := bufio.NewScanner(bytes.NewBufferString(target))
	if !scanner.Scan() {
		return nil
	}
	for {
		if _, err = out.WriteString(strings.TrimPrefix(scanner.Text(), prefix)); err != nil {
			return fmt.Errorf("failed to write to output: %w", err)
		}
		// Avoid writing a newline in case the previous line was the last in target.
		if !scanner.Scan() {
			break
		}
		if _, err = out.WriteString("\n"); err != nil {
			return fmt.Errorf("failed to write to output: %w", err)
		}
	}

	if _, err = out.Write(content[idx+len(target):]); err != nil {
		return fmt.Errorf("failed to write to output: %w", err)
	}

	// false positive
	// nolint:gosec
	if err = os.WriteFile(filename, out.Bytes(), 0644); err != nil {
		return fmt.Errorf("failed to write file %q: %w", filename, err)
	}

	return nil
}
