# VERSION defines the project version for the bundle.
# Update this value when you upgrade the version of your project.
# To re-generate a bundle for another specific version without changing the standard setup, you can:
# - use the VERSION as arg of the bundle target (e.g make bundle VERSION=0.0.2)
# - use environment variables to overwrite this value (e.g export VERSION=0.0.2)
VERSION ?= 0.0.1

# CHANNELS define the bundle channels used in the bundle.
# Add a new line here if you would like to change its default config. (E.g CHANNELS = "candidate,fast,stable")
# To re-generate a bundle for other specific channels without changing the standard setup, you can:
# - use the CHANNELS as arg of the bundle target (e.g make bundle CHANNELS=candidate,fast,stable)
# - use environment variables to overwrite this value (e.g export CHANNELS="candidate,fast,stable")
ifneq ($(origin CHANNELS), undefined)
BUNDLE_CHANNELS := --channels=$(CHANNELS)
endif

# DEFAULT_CHANNEL defines the default channel used in the bundle.
# Add a new line here if you would like to change its default config. (E.g DEFAULT_CHANNEL = "stable")
# To re-generate a bundle for any other default channel without changing the default setup, you can:
# - use the DEFAULT_CHANNEL as arg of the bundle target (e.g make bundle DEFAULT_CHANNEL=stable)
# - use environment variables to overwrite this value (e.g export DEFAULT_CHANNEL="stable")
ifneq ($(origin DEFAULT_CHANNEL), undefined)
BUNDLE_DEFAULT_CHANNEL := --default-channel=$(DEFAULT_CHANNEL)
endif
BUNDLE_METADATA_OPTS ?= $(BUNDLE_CHANNELS) $(BUNDLE_DEFAULT_CHANNEL)

# IMAGE_TAG_BASE defines the ghcr.io namespace and part of the image name for remote images.
# This variable is used to construct full image tags for bundle and catalog images.
IMAGE_TAG_BASE ?= ghcr.io/intel/intel-gpu-base-operator

# BUNDLE_IMG defines the image:tag used for the bundle.
# You can use it as an arg. (E.g make bundle-build BUNDLE_IMG=<some-registry>/<project-name-bundle>:<tag>)
BUNDLE_IMG ?= $(IMAGE_TAG_BASE)-bundle:$(VERSION)

# BUNDLE_GEN_FLAGS are the flags passed to the operator-sdk generate bundle command
# --extra-service-accounts turns the module loader's privileged-SCC Role
# (config/rbac/module_loader_scc_role.yaml) into a CSV permissions entry, which OLM creates
# in the install namespace together with the ServiceAccount.
BUNDLE_GEN_FLAGS ?= -q --overwrite --version $(VERSION) $(BUNDLE_METADATA_OPTS) \
	--extra-service-accounts intel-gpu-base-operator-module-loader

# USE_IMAGE_DIGESTS=true makes `make bundle` pin the operator image (IMG) by digest and fail
# unless every image in the CSV is digest-pinned.
USE_IMAGE_DIGESTS ?= false

# Set the Operator SDK version to use. By default, what is installed on the system is used.
# This is useful for CI or a project to utilize a specific version of the operator-sdk toolkit.
OPERATOR_SDK_VERSION ?= v1.41.1

# NOTE: This is a source of truth for some of the workflows. Don't change the format!
TAG ?= devel

# IMAGE_REGISTRY is the registry and namespace the images are built for and pushed to.
# CI sets it to ${REGISTRY}/${PROJECT} from the repository variables (internal vs. public).
IMAGE_REGISTRY ?= ghcr.io/intel

# Image URL to use all building/pushing image targets
IMG ?= $(IMAGE_REGISTRY)/intel-gpu-base-operator:$(TAG)
# The image name kustomize matches in config/manager/kustomization.yaml. It is a fixed
# placeholder, independent of IMAGE_REGISTRY: kustomize rewrites it to IMG.
OPERATOR_IMAGE_NAME ?= ghcr.io/intel/intel-gpu-base-operator

FWFILES_IMG ?= $(IMAGE_REGISTRY)/gpu-firmware-update-files:$(TAG)
FWUPDATER_IMG ?= $(IMAGE_REGISTRY)/gpu-fwupdater:$(TAG)
FWUPDATER_MOCK_IMG ?= $(IMAGE_REGISTRY)/gpu-fwupdater-mock:$(TAG)
FWFILES_E2E_IMG ?= $(IMAGE_REGISTRY)/gpu-firmware-update-files-e2e:$(TAG)
GPU_HANG_IMG ?= $(IMAGE_REGISTRY)/gpu-hang-e2e:$(TAG)

# Get the currently used golang install path (in GOPATH/bin, unless GOBIN is set)
ifeq (,$(shell go env GOBIN))
GOBIN=$(shell go env GOPATH)/bin
else
GOBIN=$(shell go env GOBIN)
endif

# CONTAINER_TOOL defines the container tool to be used for building images.
# Be aware that the target commands are only tested with Docker which is
# scaffolded by default. However, you might want to replace it to use other
# tools. (i.e. podman)
CONTAINER_TOOL ?= docker

# Setting SHELL to bash allows bash commands to be executed by recipes.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

.PHONY: all
all: build

##@ General

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk command is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development

.PHONY: manifests
manifests: controller-gen ## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
	$(CONTROLLER_GEN) rbac:roleName=manager-role crd webhook paths="./..." output:crd:artifacts:config=config/crd/bases

.PHONY: generate
generate: controller-gen ## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations.
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./..."

.PHONY: fmt
fmt: ## Run go fmt against code.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

.PHONY: test
## The exclusion list drops the e2e suite (needs a cluster and real GPUs), the manager package
## (cmd, no tests — but cmd/kubectl-gpurecovery has them, hence the anchored '/cmd$$'), and the
## test/sample helpers.
test: manifests generate fmt vet setup-envtest ## Run tests.
	chmod -R u+w $(LOCALBIN)/k8s || true ## by default binaries are not writable and cannot be removed
	KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(LOCALBIN) -p path)" go test $$(go list ./... | grep -v -e /e2e -e '/cmd$$' -e /test -e /samples) -coverprofile cover.out

# TODO(user): To use a different vendor for e2e tests, modify the setup under 'tests/e2e'.
# The default setup assumes Kind is pre-installed and builds/loads the Manager Docker image locally.
# CertManager is installed by default; skip with:
# - CERT_MANAGER_INSTALL_SKIP=true
KIND_CLUSTER ?= intel-gpu-base-operator-test-e2e

.PHONY: setup-test-e2e
setup-test-e2e: ## Set up a Kind cluster for e2e tests if it does not exist
	@command -v $(KIND) >/dev/null 2>&1 || { \
		echo "Kind is not installed. Please install Kind manually, or run \"make kind\""; \
		exit 1; \
	}
	@command -v $(HELM) >/dev/null 2>&1 || { \
		echo "Helm is not installed. Please install Helm manually, or run \"make helm\""; \
		exit 1; \
	}
	@case "$$($(KIND) get clusters)" in \
		*"$(KIND_CLUSTER)"*) \
			echo "Kind cluster '$(KIND_CLUSTER)' already exists. Skipping creation." ;; \
		*) \
			echo "Creating Kind cluster '$(KIND_CLUSTER)'..."; \
			$(KIND) create cluster --name $(KIND_CLUSTER) --image kindest/node:$(KIND_K8S_VERSION) --config test/e2e/kind-config.yaml ;; \
	esac

 ## Run the e2e tests. Expected an isolated environment using Kind.
.PHONY: test-e2e
test-e2e: setup-test-e2e manifests generate fmt vet
	KIND_CLUSTER=$(KIND_CLUSTER) go test ./test/e2e/ -v -ginkgo.v --ginkgo.label-filter "clusterpolicy && !long" -timeout 12m
	$(MAKE) cleanup-test-e2e

.PHONY: test-e2e-extended
test-e2e-extended: setup-test-e2e manifests generate fmt vet
	KIND_CLUSTER=$(KIND_CLUSTER) go test ./test/e2e/ -v -ginkgo.v --ginkgo.label-filter "clusterpolicy" -timeout 15m
	$(MAKE) cleanup-test-e2e

.PHONY: test-e2e-fwupdate
test-e2e-fwupdate: docker-build-e2e setup-test-e2e manifests generate fmt vet
	KIND_CLUSTER=$(KIND_CLUSTER) go test ./test/e2e/ -v -ginkgo.v --ginkgo.label-filter "fwupdate" -timeout 5m
	$(MAKE) cleanup-test-e2e

.PHONY: test-e2e-recovery
test-e2e-recovery: docker-build-e2e setup-test-e2e manifests generate fmt vet
	KIND_CLUSTER=$(KIND_CLUSTER) go test ./test/e2e/ -v -ginkgo.v --ginkgo.label-filter "recovery" -timeout 12m
	$(MAKE) cleanup-test-e2e

.PHONY: test-e2e-binding
test-e2e-binding: docker-build-e2e setup-test-e2e manifests generate fmt vet
	KIND_CLUSTER=$(KIND_CLUSTER) go test ./test/e2e/ -v -ginkgo.v --ginkgo.label-filter "binding" -timeout 15m
	$(MAKE) cleanup-test-e2e

.PHONY: cleanup-test-e2e
cleanup-test-e2e: ## Tear down the Kind cluster used for e2e tests
	@$(KIND) delete cluster --name $(KIND_CLUSTER)

.PHONY: lint
lint: golangci-lint ## Run golangci-lint linter
	$(GOLANGCI_LINT) run

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint linter and perform fixes
	$(GOLANGCI_LINT) run --fix

.PHONY: lint-config
lint-config: golangci-lint ## Verify golangci-lint linter configuration
	$(GOLANGCI_LINT) config verify

##@ Build

.PHONY: build
build: manifests generate fmt vet ## Build manager binary.
	go build -o bin/manager cmd/main.go

.PHONY: build-kubectl-plugin
build-kubectl-plugin: fmt vet ## Build kubectl-gpurecovery plugin binary to bin/kubectl-gpurecovery.
	go build -o bin/kubectl-gpurecovery ./cmd/kubectl-gpurecovery/...

.PHONY: install-kubectl-plugin
install-kubectl-plugin: build-kubectl-plugin ## Install kubectl-gpurecovery plugin to ~/.local/bin (must be on PATH).
	install -m 0755 bin/kubectl-gpurecovery ~/.local/bin/kubectl-gpurecovery
	@echo "Installed kubectl-gpurecovery to ~/.local/bin/kubectl-gpurecovery"
	@echo ""
	@echo "To enable tab completion for both 'kubectl-gpurecovery <tab>' and 'kubectl gpurecovery <tab>',"
	@echo "add the following to your ~/.bashrc (or ~/.zshrc for zsh):"
	@echo ""
	@echo "  # kubectl plugin completion"
	@echo "  source <(kubectl completion bash)"
	@echo "  source <(kubectl-gpurecovery completion bash)"
	@echo ""
	@echo "Then reload your shell: source ~/.bashrc"

.PHONY: run
run: manifests generate fmt vet ## Run a controller from your host.
	go run ./cmd/main.go

PKG = github.com/intel/gpu-base-operator
GIT_INFO = $(shell git describe --tags --always HEAD)
BUILD_DATE = $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
# UBI=1 builds the operator image on Red Hat UBI (needed for Red Hat certification /
# preflight) instead of distroless.
UBI ?=
UBI_BASE_IMAGE ?= registry.access.redhat.com/ubi9/ubi-micro:latest
ifeq ($(UBI),1)
BASE_IMAGE ?= $(UBI_BASE_IMAGE)
else
BASE_IMAGE ?= gcr.io/distroless/static:nonroot
endif

DOCKER_BUILD_ARGS = --build-arg PKGNAME=${PKG} --build-arg GITINFO=${GIT_INFO} --build-arg=BUILDDATE=${BUILD_DATE} --build-arg BASE_IMAGE=${BASE_IMAGE} --build-arg VERSION=${TAG}

# If you wish to build the manager image targeting other platforms you can use the --platform flag.
# (i.e. docker build --platform linux/arm64). However, you must enable docker buildKit for it.
# More info: https://docs.docker.com/develop/develop-images/build_enhancements/
.PHONY: docker-build
docker-build: operator-build fwfiles-build fwupdater-build

.PHONY: operator-build
operator-build: ## Build docker image with the manager.
	$(CONTAINER_TOOL) build --pull ${DOCKER_BUILD_ARGS} -t ${IMG} -f build/operator/Dockerfile .

.PHONY: operator-push
operator-push: ## Push docker image with the manager.
	$(CONTAINER_TOOL) push ${IMG}

.PHONY: fwfiles-build
fwfiles-build:
	$(CONTAINER_TOOL) build --pull -t ${FWFILES_IMG} -f build/fwfiles/Dockerfile .

.PHONY: fwupdater-build
fwupdater-build:
	$(CONTAINER_TOOL) build --pull -t ${FWUPDATER_IMG} -f build/fwupdater/Dockerfile .

.PHONY: fwupdater-mock-build
fwupdater-mock-build:
	$(CONTAINER_TOOL) build --pull -t ${FWUPDATER_MOCK_IMG} -f build/fwupdater-mock/Dockerfile .

.PHONY: fwfiles-e2e-build
fwfiles-e2e-build: ## Build the firmware content image the e2e suite flashes, from dummy files.
	$(CONTAINER_TOOL) build --pull --build-arg FWFILES_DIR=test/e2e/testdata/fwfiles -t ${FWFILES_E2E_IMG} -f build/fwfiles/Dockerfile .

.PHONY: gpu-hang-build
gpu-hang-build: ## Build the image the recovery e2e tests use to wedge an xe GPU.
	$(CONTAINER_TOOL) build --pull -t ${GPU_HANG_IMG} -f build/gpu-hang/Dockerfile .

.PHONY: docker-build-e2e
docker-build-e2e: fwupdater-mock-build fwfiles-e2e-build gpu-hang-build ## Build every image the e2e suite loads.

# PLATFORMS defines the target platforms for the manager image be built to provide support to multiple
# architectures. (i.e. make docker-buildx IMG=myregistry/mypoperator:0.0.1). To use this option you need to:
# - be able to use docker buildx. More info: https://docs.docker.com/build/buildx/
# - have enabled BuildKit. More info: https://docs.docker.com/develop/develop-images/build_enhancements/
# - be able to push the image to your registry (i.e. if you do not set a valid value via IMG=<myregistry/image:<tag>> then the export will fail)
# To adequately provide solutions that are compatible with multiple platforms, you should consider using this option.
PLATFORMS ?= linux/arm64,linux/amd64,linux/s390x,linux/ppc64le
.PHONY: docker-buildx
docker-buildx: ## Build and push docker image for the manager for cross-platform support
	# copy existing Dockerfile and insert --platform=${BUILDPLATFORM} into Dockerfile.cross, and preserve the original Dockerfile
	sed -e '1 s/\(^FROM\)/FROM --platform=\$$\{BUILDPLATFORM\}/; t' -e ' 1,// s//FROM --platform=\$$\{BUILDPLATFORM\}/' Dockerfile > Dockerfile.cross
	- $(CONTAINER_TOOL) buildx create --name intel-gpu-base-operator-builder
	$(CONTAINER_TOOL) buildx use intel-gpu-base-operator-builder
	- $(CONTAINER_TOOL) buildx build --push --platform=$(PLATFORMS) --tag ${IMG} -f Dockerfile.cross .
	- $(CONTAINER_TOOL) buildx rm intel-gpu-base-operator-builder
	rm Dockerfile.cross

.PHONY: build-installer
build-installer: manifests generate kustomize ## Generate a consolidated YAML with CRDs and deployment.
	mkdir -p dist
	cd config/manager && $(KUSTOMIZE) edit set image $(OPERATOR_IMAGE_NAME)=$(IMG)
	$(KUSTOMIZE) build config/default > dist/install.yaml

##@ Deployment

ifndef ignore-not-found
  ignore-not-found = false
endif

.PHONY: install
install: manifests kustomize ## Install CRDs into the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build config/crd | $(KUBECTL) apply -f -

.PHONY: uninstall
uninstall: manifests kustomize ## Uninstall CRDs from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build config/crd | $(KUBECTL) delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: deploy
deploy: manifests kustomize ## Deploy controller to the K8s cluster specified in ~/.kube/config.
	cd config/manager && $(KUSTOMIZE) edit set image $(OPERATOR_IMAGE_NAME)=$(IMG)
	$(KUSTOMIZE) build config/default | $(KUBECTL) apply -f -

.PHONY: undeploy
undeploy: kustomize ## Undeploy controller from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build config/default | $(KUBECTL) delete --ignore-not-found=$(ignore-not-found) -f -

##@ Dependencies

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN)

## Tool Binaries
KUBECTL ?= kubectl
KIND ?= $(LOCALBIN)/kind
HELM ?= $(LOCALBIN)/helm
KUSTOMIZE ?= $(LOCALBIN)/kustomize
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
GOLANGCI_LINT = $(LOCALBIN)/golangci-lint
CRANE ?= $(LOCALBIN)/crane

## Tool Versions
KUSTOMIZE_VERSION ?= v5.6.0
CONTROLLER_TOOLS_VERSION ?= v0.18.0
#ENVTEST_VERSION is the version of controller-runtime release branch to fetch the envtest setup script (i.e. release-0.20)
ENVTEST_VERSION ?= $(shell go list -m -f "{{ .Version }}" sigs.k8s.io/controller-runtime | awk -F'[v.]' '{printf "release-%d.%d", $$2, $$3}')
#ENVTEST_K8S_VERSION is the version of Kubernetes to use for setting up ENVTEST binaries (i.e. 1.31)
ENVTEST_K8S_VERSION ?= $(shell go list -m -f "{{ .Version }}" k8s.io/api | awk -F'[v.]' '{printf "1.%d", $$3}')
GOLANGCI_LINT_VERSION ?= v2.15.0
# golangci-lint refuses to lint code targeting a newer Go than it was built with.
GOLANGCI_LINT_TOOLCHAIN ?= go$(shell go list -m -f "{{ .GoVersion }}")
KIND_VERSION ?= v0.30.0
KIND_K8S_VERSION ?= v1.35.0
HELM_VERSION ?= v3.19.2
CRANE_VERSION ?= $(shell go list -m -f "{{ .Version }}" github.com/google/go-containerregistry)

.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: kind
kind: $(KIND) ## Download kind locally if necessary.
$(KIND): $(LOCALBIN)
	$(call go-install-tool,$(KIND),sigs.k8s.io/kind,$(KIND_VERSION))

.PHONY: helm
helm: $(HELM) ## Download helm locally if necessary.
$(HELM): $(LOCALBIN)
	curl -fsSL -o $(LOCALBIN)/get_helm.sh https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-4
	chmod 700 $(LOCALBIN)/get_helm.sh
	USE_SUDO=false HELM_INSTALL_DIR=$(LOCALBIN) $(LOCALBIN)/get_helm.sh

.PHONY: setup-envtest
setup-envtest: envtest ## Download the binaries required for ENVTEST in the local bin directory.
	@echo "Setting up envtest binaries for Kubernetes version $(ENVTEST_K8S_VERSION)..."
	@$(ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(LOCALBIN) -p path || { \
		echo "Error: Failed to set up envtest binaries for version $(ENVTEST_K8S_VERSION)."; \
		exit 1; \
	}

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Download golangci-lint locally if necessary.
$(GOLANGCI_LINT): $(LOCALBIN) go.mod
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION),$(GOLANGCI_LINT_TOOLCHAIN))

.PHONY: crane
crane: $(CRANE) ## Download crane locally if necessary.
$(CRANE): $(LOCALBIN)
	$(call go-install-tool,$(CRANE),github.com/google/go-containerregistry/cmd/crane,$(CRANE_VERSION))

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
# $4 - optional Go toolchain to build with (e.g. go1.27.5), also added to the binary name
define go-install-tool
@[ -f "$(1)-$(3)$(if $(4),-$(4))" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f $(1) || true ;\
$(if $(4),GOTOOLCHAIN=$(4)) GOBIN=$(LOCALBIN) go install $${package} ;\
mv $(1) $(1)-$(3)$(if $(4),-$(4)) ;\
} ;\
ln -sf $(1)-$(3)$(if $(4),-$(4)) $(1)
endef

.PHONY: operator-sdk
OPERATOR_SDK ?= $(LOCALBIN)/operator-sdk
operator-sdk: ## Download operator-sdk locally if necessary.
ifeq (,$(wildcard $(OPERATOR_SDK)))
ifeq (, $(shell which operator-sdk 2>/dev/null))
	@{ \
	set -e ;\
	mkdir -p $(dir $(OPERATOR_SDK)) ;\
	OS=$(shell go env GOOS) && ARCH=$(shell go env GOARCH) && \
	curl -sSLo $(OPERATOR_SDK) https://github.com/operator-framework/operator-sdk/releases/download/$(OPERATOR_SDK_VERSION)/operator-sdk_$${OS}_$${ARCH} ;\
	chmod +x $(OPERATOR_SDK) ;\
	}
else
OPERATOR_SDK = $(shell which operator-sdk)
endif
endif

.PHONY: bundle
bundle: manifests kustomize operator-sdk $(if $(filter true,$(USE_IMAGE_DIGESTS)),crane) ## Generate bundle manifests and metadata, then validate generated files.
	$(OPERATOR_SDK) generate kustomize manifests -q
	@img="$(IMG)"; \
	if [ "$(USE_IMAGE_DIGESTS)" = true ] && ! echo "$$img" | grep -q '@sha256:'; then \
		digest=$$($(CRANE) digest "$$img") || { \
			echo "error: cannot resolve $$img to a digest; push it first or set USE_IMAGE_DIGESTS=false" >&2; \
			exit 1; \
		}; \
		img="$$img@$$digest"; \
	fi; \
	echo "Operator image: $$img"; \
	cd config/manager && $(KUSTOMIZE) edit set image $(OPERATOR_IMAGE_NAME)=$$img
	$(KUSTOMIZE) build config/manifests | $(OPERATOR_SDK) generate bundle $(BUNDLE_GEN_FLAGS)
	$(OPERATOR_SDK) bundle validate ./bundle
	@scripts/check-bundle-digests.sh bundle/manifests/intel-gpu-base-operator.clusterserviceversion.yaml || { \
		[ "$(USE_IMAGE_DIGESTS)" != true ] && \
		echo "warning: bundle is not usable for disconnected installs; rebuild with USE_IMAGE_DIGESTS=true" >&2; \
	}

.PHONY: bundle-build
bundle-build: ## Build the bundle image.
	$(CONTAINER_TOOL) build -f bundle.Dockerfile -t $(BUNDLE_IMG) .

.PHONY: opm
OPM = $(LOCALBIN)/opm
opm: ## Download opm locally if necessary.
ifeq (,$(wildcard $(OPM)))
ifeq (,$(shell which opm 2>/dev/null))
	@{ \
	set -e ;\
	mkdir -p $(dir $(OPM)) ;\
	OS=$(shell go env GOOS) && ARCH=$(shell go env GOARCH) && \
	curl -sSLo $(OPM) https://github.com/operator-framework/operator-registry/releases/download/v1.55.0/$${OS}-$${ARCH}-opm ;\
	chmod +x $(OPM) ;\
	}
else
OPM = $(shell which opm)
endif
endif

# A comma-separated list of bundle images (e.g. make catalog-build BUNDLE_IMGS=example.com/operator-bundle:v0.1.0,example.com/operator-bundle:v0.2.0).
# These images MUST exist in a registry and be pull-able.
BUNDLE_IMGS ?= $(BUNDLE_IMG)

# The image tag given to the resulting catalog image (e.g. make catalog-build CATALOG_IMG=example.com/operator-catalog:v0.2.0).
CATALOG_IMG ?= $(IMAGE_TAG_BASE)-catalog:v$(VERSION)

# Set CATALOG_BASE_IMG to an existing catalog image tag to add $BUNDLE_IMGS to that image.
ifneq ($(origin CATALOG_BASE_IMG), undefined)
FROM_INDEX_OPT := --from-index $(CATALOG_BASE_IMG)
endif

.PHONY: crdsync
crdsync: generate manifests
	cp config/crd/bases/intel.com_clusterpolicies.yaml charts/gpu-base-operator/crds/clusterpolicies.yaml
	cp config/crd/bases/intel.com_gpufirmwareupdates.yaml charts/gpu-base-operator/crds/gpufirmwareupdates.yaml
	cp config/crd/bases/intel.com_gpurecoveryplans.yaml charts/gpu-base-operator/crds/gpurecoveryplans.yaml

.PHONY: check-generated-files
check-generated-files: crdsync
	@echo "Checking that generated files are up to date..."
	@git diff --exit-code || (echo "Generated files are not up to date." && exit 1)
	@echo "All generated files are up to date."

# Build a catalog image by adding bundle images to an empty catalog using the operator package manager tool, 'opm'.
# This recipe invokes 'opm' in 'semver' bundle add mode. For more information on add modes, see:
# https://github.com/operator-framework/community-operators/blob/7f1438c/docs/packaging-operator.md#updating-your-existing-operator
.PHONY: catalog-build
catalog-build: opm ## Build a catalog image.
	$(OPM) index add --container-tool $(CONTAINER_TOOL) --mode semver --tag $(CATALOG_IMG) --bundles $(BUNDLE_IMGS) $(FROM_INDEX_OPT)

# HELM functionality
.PHONY: helm-update-dependencies helm-package-chart helm-push-chart

helm-update-dependencies:
	@helm dependency update charts/gpu-base-operator

helm-package-chart: helm-update-dependencies
	chart_version=$$(yq .version charts/gpu-base-operator/Chart.yaml); \
	release_version=$$(yq .appVersion charts/gpu-base-operator/Chart.yaml); \
	rm -rf .charts; \
	echo "Packaging 'gpu-base-operator' chart with version $${chart_version} and application version $${release_version}"; \
	helm package charts/gpu-base-operator --destination .charts

helm-package-policy-chart: helm-update-dependencies
	chart_version=$$(yq .version charts/gpu-base-operator-policy/Chart.yaml); \
	release_version=$$(yq .appVersion charts/gpu-base-operator-policy/Chart.yaml); \
	rm -rf .charts; \
	echo "Packaging 'gpu-base-operator-policy' chart with version $${chart_version} and application version $${release_version}"; \
	helm package charts/gpu-base-operator-policy --destination .charts

# RELEASE_REGISTRY is defined in the workflow file
helm-push-chart: helm-package-chart
	helm push .charts/intel-gpu-base-operator-*.tgz oci://${RELEASE_REGISTRY}

helm-push-policy-chart: helm-package-policy-chart
	helm push .charts/intel-gpu-base-operator-policy-*.tgz oci://${RELEASE_REGISTRY}
