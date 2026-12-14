GUEST_OUT := internal/guestbin/bin
GUEST_FLAGS := -trimpath -ldflags "-s -w"
# The version a build reports. A release sets it: make dist VERSION=0.1.0
VERSION ?= dev
# The https address the release will be served from. Given, it is written
# into the installer and the first-boot script of the release, which then
# need no --from and no editing:
#   make dist VERSION=0.1.0 RELEASE=https://example.com/boxfork/0.1.0
RELEASE ?=

# Keeps the builder out of a release archive: no Mac file attributes, which
# tar on Linux warns about, and root as the owner in place of whoever built
# it. The two kinds of tar spell the owner differently.
# The time of the files in a release archive: the time of the commit, so
# that two builds of one commit give the same archive. Empty outside a git
# checkout, and the files then keep the time of the build.
SOURCE_DATE ?= $(shell TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ 2>/dev/null)
TAR_PLAIN := --no-xattrs $(shell tar --version 2>/dev/null | grep -q bsdtar && echo "--no-mac-metadata --uid 0 --gid 0 --uname root --gname root" || echo "--owner=root --group=root")

.PHONY: all guest build control dist test test-go test-control test-operator test-python test-typescript test-typescript-linux test-install test-openenv test-behind-control testserver docs-check clean tree-check

all: build

# The helper that runs inside every sandbox, for both chip types. It is
# embedded into the daemon, so it must be built first.
guest:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(GUEST_FLAGS) -o $(GUEST_OUT)/boxfork-guest-linux-amd64 ./cmd/boxfork-guest
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GUEST_FLAGS) -o $(GUEST_OUT)/boxfork-guest-linux-arm64 ./cmd/boxfork-guest

build: guest
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/boxfork ./cmd/boxfork

# The control service: one address for many daemons. It is a module of its
# own, control/, because its SQLite driver is the one package from outside
# the standard library; the daemon keeps none.
control: guest
	cd control && go build -trimpath -ldflags "-X main.version=$(VERSION)" -o ../bin/boxfork-control ./cmd/boxfork-control

# The systems and chip types of a release, each built as one archive
# boxfork-<system>-<chip>.tar.gz. The program for macOS is the client: the
# CLI and "boxfork mcp". It holds the helpers too, because "boxfork serve"
# on a Mac runs sandboxes as plain containers, for development.
DIST_TARGETS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64

# What a release holds: the program for Linux and for macOS on both chip
# types, each as an archive with its checksum beside it, the installer of
# the daemon for Linux, the installer of the client for macOS, and the
# script a cloud machine runs at its first boot. scripts/install.sh takes any
# of the Linux archives with --from; published at an https address, the
# folder is what the first-boot script installs from.
dist: guest
	rm -rf dist && mkdir -p $(addprefix dist/,$(DIST_TARGETS))
	for t in $(DIST_TARGETS); do \
		CGO_ENABLED=0 GOOS=$${t%-*} GOARCH=$${t#*-} go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/$$t/boxfork ./cmd/boxfork || exit 1; \
		cp LICENSE dist/$$t/ || exit 1; \
	done
	# Fixed modes and times, the files in a fixed order, and no time in the
	# gzip header (gzip -n): the same commit gives the same archive.
	for t in $(DIST_TARGETS); do \
		chmod 755 dist/$$t/boxfork && chmod 644 dist/$$t/LICENSE || exit 1; \
		if [ -n "$(SOURCE_DATE)" ]; then touch -d "$(SOURCE_DATE)" dist/$$t/boxfork dist/$$t/LICENSE || exit 1; fi; \
		tar $(TAR_PLAIN) -cf dist/boxfork-$$t.tar -C dist/$$t boxfork LICENSE && gzip -n dist/boxfork-$$t.tar || exit 1; \
	done
	cp scripts/install.sh LICENSE dist/
	# Given a release address, the installer of the release takes the archive
	# from there when it is run without --from.
	if [ -n "$(RELEASE)" ]; then \
		awk -v rel="$(RELEASE)" '/^RELEASE_URL=/ { print "RELEASE_URL=\"$${BOXFORK_RELEASE_URL:-" rel "}\""; next } { print }' scripts/install.sh > dist/install.sh; \
		grep -qxF 'RELEASE_URL="$${BOXFORK_RELEASE_URL:-$(RELEASE)}"' dist/install.sh; \
	fi
	cd dist && for t in $(DIST_TARGETS); do \
		if command -v sha256sum >/dev/null 2>&1; then sha256sum boxfork-$$t.tar.gz; else shasum -a 256 boxfork-$$t.tar.gz; fi > boxfork-$$t.tar.gz.sha256 || exit 1; \
	done
	# The installer of the client carries the checksums of the two archives
	# for macOS, and the release address when one is given: it installs the
	# archives of its own release or nothing.
	awk -v a="$$(cut -d' ' -f1 dist/boxfork-darwin-amd64.tar.gz.sha256)" \
	    -v r="$$(cut -d' ' -f1 dist/boxfork-darwin-arm64.tar.gz.sha256)" \
	    -v rel="$(RELEASE)" ' \
		/^RELEASE_URL=/ && rel != "" { print "RELEASE_URL=\"$${BOXFORK_RELEASE_URL:-" rel "}\""; next } \
		/^SHA256_AMD64=/ { print "SHA256_AMD64=\"" a "\""; next } \
		/^SHA256_ARM64=/ { print "SHA256_ARM64=\"" r "\""; next } \
		{ print }' scripts/install-client.sh > dist/install-client.sh
	grep -c '^SHA256_A[A-Z0-9]*="[0-9a-f]\{64\}"$$' dist/install-client.sh | grep -qx 2
	if [ -n "$(RELEASE)" ]; then grep -qxF 'RELEASE_URL="$${BOXFORK_RELEASE_URL:-$(RELEASE)}"' dist/install-client.sh; fi
	cd dist && for f in install.sh install-client.sh; do \
		if command -v sha256sum >/dev/null 2>&1; then sha256sum $$f; else shasum -a 256 $$f; fi > $$f.sha256; \
	done
	# The first-boot script of a release carries the checksums of that
	# release's installer and archives: a machine started with it installs
	# those files or nothing.
	awk -v i="$$(cut -d' ' -f1 dist/install.sh.sha256)" \
	    -v a="$$(cut -d' ' -f1 dist/boxfork-linux-amd64.tar.gz.sha256)" \
	    -v r="$$(cut -d' ' -f1 dist/boxfork-linux-arm64.tar.gz.sha256)" \
	    -v rel="$(RELEASE)" ' \
		/^RELEASE=/ && rel != "" { print "RELEASE=\"$${RELEASE:-" rel "}\""; next } \
		/^INSTALL_SHA256=/ { print "INSTALL_SHA256=\"$${INSTALL_SHA256:-" i "}\""; next } \
		/^ARCHIVE_SHA256_AMD64=/ { print "ARCHIVE_SHA256_AMD64=\"$${ARCHIVE_SHA256_AMD64:-" a "}\""; next } \
		/^ARCHIVE_SHA256_ARM64=/ { print "ARCHIVE_SHA256_ARM64=\"$${ARCHIVE_SHA256_ARM64:-" r "}\""; next } \
		{ print }' scripts/cloud-startup.sh > dist/cloud-startup.sh
	chmod +x dist/cloud-startup.sh
	grep -c '^[A-Z_]*SHA256[A-Z0-9_]*="$${[A-Z0-9_]*:-[0-9a-f]\{64\}}"$$' dist/cloud-startup.sh | grep -qx 3
	# No checksum file for the first-boot script: it is pasted into a cloud's
	# console, often after its release address was filled in by hand, and a
	# checksum of the file as built would then be of another file.
	rm -rf $(addprefix dist/,$(DIST_TARGETS))
	ls -l dist

test: test-go test-control test-operator test-python test-typescript test-install

test-go: guest
	go vet ./...
	go test -race -count=1 ./...

test-control: guest
	cd control && go vet ./... && go test -race -count=1 ./...

# The Kubernetes operator, a module of its own. Its tests use fake clients
# and a fake containerd; they need no cluster.
test-operator: guest
	cd operator && go vet ./... && go test -race -count=1 ./...

# The daemon's real API on an in-memory engine, for the SDK tests. Its
# sandboxes are not isolated; it is for tests only.
testserver:
	go build -o bin/boxfork-testserver ./cmd/boxfork-testserver

test-python: testserver
	cd sdk/python && python3 -W error -m unittest discover -s tests -v

# The provider of OpenEnv, a package of its own in integrations/openenv.
# It is not a part of "make test": it needs the openenv package from PyPI
# and Python 3.10, and the required jobs of CI have neither. The job "a
# provider of OpenEnv" of e2e.yml runs it.
test-openenv: testserver
	cd integrations/openenv && python3 -W error -m unittest discover -s tests -v

# A fresh clone has no node_modules: install the locked packages one time.
test-typescript: testserver
	cd sdk/typescript && { [ -d node_modules ] || bun install --frozen-lockfile; } && bun run typecheck && bun test

# The tests of the port bridges of both SDKs, with each call through a
# control service, over HTTP and HTTPS: scripts/proof/behind-control acts
# as the test server. It is not a part of "make test"; the job "control
# service with two daemons" of e2e.yml runs it.
test-behind-control: testserver control
	cd sdk/python && BOXFORK_TESTSERVER=$(CURDIR)/scripts/proof/behind-control python3 -W error -m unittest discover -s tests -k Ports
	cd sdk/typescript && { [ -d node_modules ] || bun install --frozen-lockfile; } && \
		BOXFORK_TESTSERVER=$(CURDIR)/scripts/proof/behind-control bun test test/ports.test.ts test/runtimes.test.ts

# The same tests on Linux, in a container of Docker, with the Node of CI and
# its Bun. Linux and macOS end a socket in different ways (issue #176), so
# run it before you push a change to a port bridge. It is not a part of
# "make test", which needs no container engine. The tests run on a copy in
# the container, without the node_modules of this machine, so the files of
# this machine stay as they are. NODE gives another major version of Node,
# for example NODE=20, and DOCKER another engine, for example DOCKER=podman.
NODE ?= 24
DOCKER ?= docker
test-typescript-linux:
	GOOS=linux CGO_ENABLED=0 go build -o bin/linux/boxfork-testserver ./cmd/boxfork-testserver
	$(DOCKER) run --rm --init -v "$(CURDIR):/src:ro" -e BOXFORK_TESTSERVER=/w/bin/linux/boxfork-testserver node:$(NODE) sh -ec '\
		npm install --global --silent bun@1.3.11; node --version; mkdir /w; \
		tar -C /src -cf - --exclude node_modules sdk docs/reference bin/linux | tar -C /w -xf -; \
		cd /w/sdk/typescript; bun install --frozen-lockfile; bun run typecheck; bun test'

# The installer against stand-ins for Docker, gVisor, the NVIDIA tools and
# systemd, and the installer of the client against a stand-in Mac; nothing
# is installed. Run under dash as well where there is one, because the
# installers have to work in a plain POSIX shell.
test-install:
	sh scripts/install_test.sh
	sh scripts/install_client_test.sh
	if command -v dash >/dev/null 2>&1; then TEST_SH=dash sh scripts/install_test.sh && TEST_SH=dash sh scripts/install_client_test.sh; fi

# The mechanical writing rules of docs/STYLE.md for every page of the
# documentation, the links between the pages, the routes and error codes
# of the reference page of the HTTP API against its OpenAPI file, and the
# plugin for Claude Code against the skill that it loads.
docs-check:
	git ls-files -co --exclude-standard '*.md' | grep -v '^sdk/typescript/' | xargs python3 -I scripts/ste_check.py
	git ls-files -co --exclude-standard '*.md' | grep -v '^sdk/typescript/' | xargs python3 -I scripts/docs_links.py
	python3 -I scripts/openapi_check.py docs/reference/openapi.json docs/reference/http-api.md
	python3 -I scripts/plugin_check.py
	python3 -I scripts/version_check.py

# No program that a build made is in the repository.
tree-check:
	python3 -I scripts/tree_check.py

clean:
	rm -rf bin dist $(GUEST_OUT)/boxfork-guest-*
