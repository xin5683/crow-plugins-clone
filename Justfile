# Variables
goos := env_var_or_default("GOOS", "linux")
goarch := env_var_or_default("GOARCH", "amd64")
targetos := env_var_or_default("TARGETOS", goos)
targetarch := env_var_or_default("TARGETARCH", goarch)
dev_image_repositories := env_var_or_default("DEV_IMAGE_REPOSITORIES", "codefloe.com/crow-plugins/clone,codeberg.org/crow-plugins/clone")
dev_image_platforms := env_var_or_default("DEV_IMAGE_PLATFORMS", "linux/amd64,linux/arm/v7,linux/arm64/v8,linux/ppc64le,linux/riscv64,linux/s390x")

# Binary suffix for Windows
bin_suffix := if targetos == "windows" { ".exe" } else { "" }

# Version handling
version := env_var_or_default("VERSION", "dev")
ci_commit_tag := env_var_or_default("CI_COMMIT_TAG", "")
actual_version := if ci_commit_tag != "" { replace(ci_commit_tag, "v", "") } else { version }

# Build version with commit SHA for dev
build_version := if actual_version == "dev" { "dev-" + `git rev-parse HEAD | head -c 8` } else { actual_version }

# LDFLAGS
ldflags := "-s -w -extldflags \"-static\" -X main.version=" + build_version

# Go files and packages
gofiles_novendor := `find . -type f -name '*.go' -not -path "./vendor/*" -not -path "./.git/*"`
go_packages := `go list ./... | grep -v /vendor/`

# Vendor dependencies
vendor:
	go mod tidy
	go mod vendor

# Format check
formatcheck:
	#!/usr/bin/env bash
	set -euo pipefail
	if [ -n "$(gofmt -d {{gofiles_novendor}} | head)" ]; then
		echo "Source is unformatted"
		exit 1
	fi

# Format code
format:
	gofmt -w {{gofiles_novendor}}

# Clean build artifacts
clean:
	go clean -i ./...
	rm -rf release/

# Run go vet
vet:
	echo "Running go vet..."
	env CGO_ENABLED=0 go vet {{go_packages}}

# Run tests
test:
	env CGO_ENABLED=0 go test -mod=vendor -cover ./...

# Run only unit tests (skip integration tests that require network)
test-unit:
	env CGO_ENABLED=0 go test -mod=vendor -cover -short ./...

# Build binary
build TARGETOS=targetos TARGETARCH=targetarch:
	#!/usr/bin/env bash
	set -euo pipefail
	mkdir -p release
	export CGO_ENABLED=0
	export GOOS={{TARGETOS}}
	export GOARCH={{TARGETARCH}}
	if [ "{{TARGETOS}}" = "windows" ]; then
		go build -ldflags '{{ldflags}}' -o release/plugin-clone.exe ./plugin
	else
		go build -ldflags '{{ldflags}}' -o release/plugin-clone ./plugin
	fi

# Build binaries for all platforms
binaries:
	#!/usr/bin/env bash
	set -euo pipefail
	mkdir -p release
	export CGO_ENABLED=0

	# Linux builds
	GOOS=linux GOARCH=amd64 go build -ldflags '{{ldflags}}' -o release/linux-amd64_plugin-clone ./plugin
	GOOS=linux GOARCH=arm64 go build -ldflags '{{ldflags}}' -o release/linux-arm64_plugin-clone ./plugin
	GOOS=linux GOARCH=arm go build -ldflags '{{ldflags}}' -o release/linux-arm_plugin-clone ./plugin

	# Windows builds
	GOOS=windows GOARCH=amd64 go build -ldflags '{{ldflags}}' -o release/windows-amd64_plugin-clone.exe ./plugin
	GOOS=windows GOARCH=arm64 go build -ldflags '{{ldflags}}' -o release/windows-arm64_plugin-clone.exe ./plugin

	# Darwin builds
	GOOS=darwin GOARCH=amd64 go build -ldflags '{{ldflags}}' -o release/darwin-amd64_plugin-clone ./plugin
	GOOS=darwin GOARCH=arm64 go build -ldflags '{{ldflags}}' -o release/darwin-arm64_plugin-clone ./plugin

# Create source tarball
tarball:
	#!/usr/bin/env bash
	set -euo pipefail
	mkdir -p release
	tar -cvzf release/plugin-clone-src-{{build_version}}.tar.gz \
		vendor/ \
		plugin/ \
		go.??? \
		LICENSE \
		Justfile

# Generate checksums for release files
checksums:
	#!/usr/bin/env bash
	set -euo pipefail
	cd release/
	sha256sum *plugin-clone* > checksums.txt

# Complete release build
release: binaries tarball checksums

# Build and push multi-platform development images
image-dev-push:
	#!/usr/bin/env bash
	set -euo pipefail
	IFS=',' read -ra repositories <<< "{{dev_image_repositories}}"
	tag_args=()
	for repository in "${repositories[@]}"; do
		repository="${repository//[[:space:]]/}"
		if [ -n "$repository" ]; then
			tag_args+=(--tag "${repository}:dev")
		fi
	done
	if [ "${#tag_args[@]}" -eq 0 ]; then
		echo "DEV_IMAGE_REPOSITORIES must contain at least one repository" >&2
		exit 1
	fi
	docker buildx build \
		--file Containerfile \
		--label "org.label-schema.build-date=$(date -u +'%Y-%m-%dT%H:%M:%SZ')" \
		--label "org.label-schema.vcs-ref=$(git rev-parse --short HEAD)" \
		--platform "{{dev_image_platforms}}" \
		--push \
		"${tag_args[@]}" \
		.
