# PeerPolis Music — Android Build Guide (`arm64-v8a` + Embedded `peerpolis/pkg/node`)

On Android, `peerpolis-music` compiles the exact same Go core (`libmusiccore.so`) with the `embedded_node` / `android` build tag so an in-process pure-Go `peerpolis/pkg/node` runs inside the app data directory on loopback gRPC + HTTP Range streaming endpoints, kept alive by `PeerPolisForegroundService`.

Standard desktop Linux/Windows/macOS builds compile `go/internal/embedded/node_stub.go` (`//go:build !android && !embedded_node`) and continue connecting to external `peerpolisd` with zero embedded BitTorrent or libp2p dependencies.

---

## 1. Prerequisites

1. **Go 1.26.6+** (`go version`)
2. **Sibling core repository** checked out at `../peerpolis` (referenced via `go.mod` `replace`)
3. **Android NDK r27+** (e.g., `ANDROID_NDK_ROOT=$HOME/Android/Sdk/ndk/27.2.12479018`)
4. **Android SDK** (API 35 platform & build-tools, `ANDROID_SDK_ROOT=$HOME/Android/Sdk`)
5. **Qt 6.8+ for Android (`arm64-v8a`)** (e.g., `QT_ANDROID_DIR=$HOME/Qt/6.8.3/android_arm64_v8a`)
6. **JDK 17** (`JAVA_HOME`)

---

## 2. Cross-Compile Go Core (`arm64-v8a/libmusiccore.so`)

```bash
export ANDROID_NDK_ROOT="$HOME/Android/Sdk/ndk/27.2.12479018"
make core-lib-android
```

This runs:
```bash
GOOS=android GOARCH=arm64 CGO_ENABLED=1 \
  CC="${ANDROID_NDK_ROOT}/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android26-clang" \
  go build -buildmode=c-shared -tags embedded_node -ldflags="-s -w" \
  -o build/android/arm64-v8a/libmusiccore.so ./go/capi
```

---

## 3. Build Android APK

```bash
export ANDROID_NDK_ROOT="$HOME/Android/Sdk/ndk/27.2.12479018"
export ANDROID_SDK_ROOT="$HOME/Android/Sdk"
export QT_ANDROID_DIR="$HOME/Qt/6.8.3/android_arm64_v8a"
make build-android
```

`CMakeLists.txt` automatically sets `QT_ANDROID_PACKAGE_SOURCE_DIR` to `android/`, bundles `build/android/arm64-v8a/libmusiccore.so` via `QT_ANDROID_EXTRA_LIBS`, and excludes Linux-only `Qt6::DBus` / MPRIS2 sources.

---

## 4. Hermetic Testing on Linux Desktop (No NDK Required)

You can verify the complete embedded `peerpolis/pkg/node` → gRPC `daemon.Client` → `app.Router` lifecycle directly on Linux desktop without installing Android SDK/NDK:

```bash
CGO_ENABLED=0 go test -tags embedded_node -count=1 ./go/internal/...
go test -race -tags embedded_node -count=1 ./go/internal/...
```
