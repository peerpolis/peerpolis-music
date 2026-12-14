.PHONY: version version-check verify-tooling version-check-test version-surfaces cache-status bump-version release-check sign-update-manifest proto proto-check core-lib core-lib-android build-app build-ui build build-android test-go test-go-embedded test-ui validate-packaging check verify verify-full clean hooks-install milestone-start milestone-status milestone-finish milestone-abort workflow-test

PROTO_MODULE := github.com/peerpolis/peerpolis-music
PROTO_PKG := $(PROTO_MODULE)/pkg/protocol/v1;pbv1

ANDROID_API ?= 26
ANDROID_NDK_HOST ?= linux-x86_64
ANDROID_NDK_CC ?= $(if $(ANDROID_NDK_ROOT),$(ANDROID_NDK_ROOT)/toolchains/llvm/prebuilt/$(ANDROID_NDK_HOST)/bin/aarch64-linux-android$(ANDROID_API)-clang,)
PEERPOLIS_RELEASE_BUILD ?= 0
TEST_COUNT ?=
NPROC := $(shell nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)
CTEST_JOBS ?= $(NPROC)
BUILD_CACHE_ROOT ?= $(abspath ..)
GOCACHE ?= $(BUILD_CACHE_ROOT)/.gocache
CCACHE_DIR ?= $(BUILD_CACHE_ROOT)/.ccache
export GOCACHE
export CCACHE_DIR
CCACHE_BIN := $(shell command -v ccache 2>/dev/null)
CCACHE_RESOLVED_DIR := $(if $(CCACHE_BIN),$(shell "$(CURDIR)/scripts/resolve-ccache.sh" 2>/dev/null || true),)
CMAKE_CCACHE_FLAGS := $(if $(CCACHE_RESOLVED_DIR),-DCMAKE_C_COMPILER_LAUNCHER=ccache -DCMAKE_CXX_COMPILER_LAUNCHER=ccache,)
ifneq ($(CCACHE_RESOLVED_DIR),)
export CCACHE_DIR := $(CCACHE_RESOLVED_DIR)
export CCACHE_TEMPDIR := $(CCACHE_RESOLVED_DIR)/tmp
export CCACHE_BASEDIR ?= $(abspath ..)
export CCACHE_NOHASHDIR ?= true
export CCACHE_SLOPPINESS ?= time_macros
endif

version:
	go run ./go/internal/version/versiongen

version-check:
	./scripts/version-check.sh

cache-status:
	./scripts/cache-status.sh

verify-tooling:
	./scripts/verify-tooling.sh

version-check-test:
	./scripts/version-check-test.sh
	./scripts/version-policy-test.sh

version-surfaces: build-app
	./scripts/verify-version-surfaces.sh --binary build/ui/peerpolis-music

bump-version:
	@if [ -z "$(NEW_VERSION)" ]; then \
		echo "usage: make bump-version NEW_VERSION=X.Y.Z" >&2; \
		exit 2; \
	fi
	./scripts/bump-version.sh "$(NEW_VERSION)"

release-check: version-check version-check-test validate-packaging

# UI Milestone 68: offline release-manager helper. Requires MANIFEST and KEY.
sign-update-manifest:
	@if [ -z "$(MANIFEST)" ] || [ -z "$(KEY)" ]; then \
		echo "usage: make sign-update-manifest MANIFEST=<manifest.json> KEY=<private-key-file>" >&2; \
		exit 2; \
	fi
	./scripts/sign-update-manifest.sh sign "$(MANIFEST)" "$(KEY)"

proto:
	mkdir -p pkg/protocol/v1
	protoc -I proto \
		--go_out=. \
		--go_opt=module=$(PROTO_MODULE) \
		--go_opt='Mpeerpolis/v1/core.proto=$(PROTO_PKG)' \
		--go_opt='Mpeerpolis/v1/api.proto=$(PROTO_PKG)' \
		--go-grpc_out=. \
		--go-grpc_opt=module=$(PROTO_MODULE) \
		--go-grpc_opt='Mpeerpolis/v1/core.proto=$(PROTO_PKG)' \
		--go-grpc_opt='Mpeerpolis/v1/api.proto=$(PROTO_PKG)' \
		proto/peerpolis/v1/core.proto \
		proto/peerpolis/v1/api.proto

proto-check:
	./scripts/proto-gate.sh --check

# Rebuild the shared core only when its Go inputs changed. Otherwise the
# resulting library mtime would relink every UI test on each `make test-ui`,
# defeating the UI test cache.
GO_CORE_SOURCES := $(shell find go pkg -type f -name '*.go' 2>/dev/null) go.mod go.sum
ifneq ($(wildcard ../peerpolis),)
GO_CORE_SOURCES += $(shell find ../peerpolis -type f -name '*.go' 2>/dev/null)
endif

build/lib/libmusiccore.so: $(GO_CORE_SOURCES)
	mkdir -p build/lib/.staging
	CGO_ENABLED=1 go build -buildmode=c-shared -ldflags='-extldflags=-Wl,-soname,libmusiccore.so' -o build/lib/.staging/libmusiccore.so ./go/capi
	mv -f build/lib/.staging/libmusiccore.so build/lib/libmusiccore.so
	@if [ ! -f build/lib/libmusiccore.h ] || ! cmp -s build/lib/.staging/libmusiccore.h build/lib/libmusiccore.h; then \
		mv -f build/lib/.staging/libmusiccore.h build/lib/libmusiccore.h; \
	fi
	rm -rf build/lib/.staging

core-lib: build/lib/libmusiccore.so

core-lib-android:
	@if [ -z "$(ANDROID_NDK_CC)" ] || [ ! -x "$(ANDROID_NDK_CC)" ]; then \
		echo "error: Android NDK compiler not found (ANDROID_NDK_CC='$(ANDROID_NDK_CC)')." >&2; \
		echo "  Set ANDROID_NDK_ROOT (e.g. \$$HOME/Android/Sdk/ndk/27.2.12479018) or ANDROID_NDK_CC explicitly." >&2; \
		echo "  See packaging/android/README.md for setup instructions." >&2; \
		exit 1; \
	fi
	mkdir -p build/android/arm64-v8a
	@if [ "$(PEERPOLIS_RELEASE_BUILD)" = "1" ]; then \
		APP_VERSION="$$(tr -d '\n' < VERSION)"; \
		GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC="$(ANDROID_NDK_CC)" \
			go build -trimpath -buildvcs=false -buildmode=c-shared -tags embedded_node \
			-ldflags="-s -w -buildid= -X $(PROTO_MODULE)/go/internal/version.Version=$$APP_VERSION -extldflags=-Wl,-soname,libmusiccore.so" \
			-o build/android/arm64-v8a/libmusiccore.so ./go/capi; \
	else \
		GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC="$(ANDROID_NDK_CC)" \
			go build -buildmode=c-shared -tags embedded_node -ldflags='-s -w -extldflags=-Wl,-soname,libmusiccore.so' \
			-o build/android/arm64-v8a/libmusiccore.so ./go/capi; \
	fi

build-app: core-lib
	@if [ ! -f build/ui/CMakeCache.txt ] || { [ -n "$(CCACHE_RESOLVED_DIR)" ] && ! grep -q '^CMAKE_CXX_COMPILER_LAUNCHER:.*=ccache$$' build/ui/CMakeCache.txt 2>/dev/null; }; then \
		cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON $(CMAKE_CCACHE_FLAGS); \
	fi
	cmake --build build/ui --target peerpolis-music

build-ui: core-lib
	@if [ ! -f build/ui/CMakeCache.txt ] || { [ -n "$(CCACHE_RESOLVED_DIR)" ] && ! grep -q '^CMAKE_CXX_COMPILER_LAUNCHER:.*=ccache$$' build/ui/CMakeCache.txt 2>/dev/null; }; then \
		cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON $(CMAKE_CCACHE_FLAGS); \
	fi
	cmake --build build/ui

build: build-ui

hooks-install:
	./scripts/install-git-hooks.sh

milestone-start:
	@if [ -z "$(ID)" ]; then echo "usage: make milestone-start ID=<id> [SLUG=<slug>]" >&2; exit 2; fi
	./scripts/milestone.sh start "$(ID)" $(if $(SLUG),"$(SLUG)",)

milestone-status:
	./scripts/milestone.sh status

milestone-finish:
	@if [ -z "$(ID)" ]; then echo "usage: make milestone-finish ID=<id>" >&2; exit 2; fi
	./scripts/milestone.sh finish "$(ID)"

milestone-abort:
	@if [ -z "$(ID)" ]; then echo "usage: make milestone-abort ID=<id> [FORCE=1]" >&2; exit 2; fi
	./scripts/milestone.sh abort "$(ID)" $(if $(filter 1,$(FORCE)),--force,)

workflow-test:
	./scripts/milestone-workflow-test.sh
	./scripts/proto-gate-pin-test.sh
	./scripts/verify-smart-test.sh

build-android:
	@if [ -z "$(ANDROID_NDK_ROOT)" ] || [ ! -d "$(ANDROID_NDK_ROOT)" ]; then \
		echo "error: ANDROID_NDK_ROOT is not set or does not exist." >&2; \
		echo "  See packaging/android/README.md for Android NDK + Qt6 Android setup." >&2; \
		exit 1; \
	fi
	@if [ -z "$(QT_ANDROID_DIR)" ] || [ ! -x "$(QT_ANDROID_DIR)/bin/qt-cmake" ]; then \
		echo "error: QT_ANDROID_DIR is not set or missing bin/qt-cmake (e.g. \$$HOME/Qt/6.8.3/android_arm64_v8a)." >&2; \
		echo "  See packaging/android/README.md for Android NDK + Qt6 Android setup." >&2; \
		exit 1; \
	fi
	$(MAKE) core-lib-android PEERPOLIS_RELEASE_BUILD=$(PEERPOLIS_RELEASE_BUILD)
	"$(QT_ANDROID_DIR)/bin/qt-cmake" -S . -B build/android-ui -G Ninja \
		-DCMAKE_BUILD_TYPE=Release \
		-DPEERPOLIS_RELEASE_BUILD=$(if $(filter 1,$(PEERPOLIS_RELEASE_BUILD)),ON,OFF) \
		-DBUILD_TESTING=OFF \
		-DQT_ANDROID_ABIS=arm64-v8a \
		-DANDROID_NDK="$(ANDROID_NDK_ROOT)"
	cmake --build build/android-ui --target apk

test-go:
	CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
	CGO_ENABLED=0 go test $(TEST_COUNT) ./go/internal/...
	go test -race $(TEST_COUNT) ./go/internal/...
	go vet ./pkg/... ./go/...

test-go-embedded:
	CGO_ENABLED=0 go build -tags embedded_node ./pkg/... ./go/internal/...
	CGO_ENABLED=0 go test -tags embedded_node $(TEST_COUNT) ./go/internal/...
	go test -race -tags embedded_node $(TEST_COUNT) ./go/internal/...
	go vet -tags embedded_node ./pkg/... ./go/...

UI_TEST_CACHE ?= 1

test-ui: build-ui
	UI_TEST_CACHE=$(UI_TEST_CACHE) ./scripts/ui-test-run.sh --all

validate-packaging: build-app
	@if command -v desktop-file-validate >/dev/null 2>&1; then \
		desktop-file-validate packaging/linux/org.peerpolis.music.desktop; \
	fi
	@if command -v appstreamcli >/dev/null 2>&1; then \
		appstreamcli validate --no-net packaging/linux/org.peerpolis.music.metainfo.xml; \
	fi
	rm -rf build/stage
	cmake --install build/ui --prefix build/stage

check: version-check version-check-test proto test-go test-go-embedded core-lib build-ui test-ui validate-packaging version-surfaces

verify:
	./scripts/verify-smart.sh
	./scripts/verify-state.sh write lib+ui

verify-full:
	VERIFY_FULL=1 TEST_COUNT=-count=1 UI_TEST_CACHE=0 $(MAKE) check
	./scripts/verify-state.sh write lib+ui

clean:
	rm -rf build
