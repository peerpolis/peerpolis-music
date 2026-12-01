.PHONY: proto core-lib build-ui test-go test-ui check clean

PROTO_MODULE := github.com/peerpolis/peerpolis-music
PROTO_PKG := $(PROTO_MODULE)/pkg/protocol/v1;pbv1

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

core-lib:
	mkdir -p build/lib
	CGO_ENABLED=1 go build -buildmode=c-shared -o build/lib/libmusiccore.so ./go/capi

build-ui: core-lib
	cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON
	cmake --build build/ui

test-go:
	CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
	CGO_ENABLED=0 go test -count=1 ./go/internal/...
	go test -race -count=1 ./go/internal/...
	go vet ./pkg/... ./go/...

test-ui: build-ui
	QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --output-on-failure

check: proto test-go core-lib build-ui test-ui

clean:
	rm -rf build
