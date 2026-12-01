package main

/*
#include <stdlib.h>

typedef const char MusicCoreConstChar;

typedef void (*MusicCoreEventCallback)(
    const char* event_type,
    const char* payload_json,
    void* user_data
);

static inline void music_core_invoke_callback(
    MusicCoreEventCallback cb,
    const char* event_type,
    const char* payload_json,
    void* user_data
) {
    if (cb != NULL) {
        cb(event_type, payload_json, user_data);
    }
}
*/
import "C"

import (
	"context"
	"errors"
	"sync"
	"unsafe"

	"github.com/peerpolis/peerpolis-music/go/internal/app"
)

var (
	stateMu      sync.RWMutex
	activeRouter *app.Router

	callbackMu     sync.RWMutex
	callbackActive bool
	activeCallback C.MusicCoreEventCallback
	activeUserData unsafe.Pointer
)

func main() {}

//export MusicCoreStart
func MusicCoreStart(configJSON *C.MusicCoreConstChar, cb C.MusicCoreEventCallback, userData unsafe.Pointer) *C.char {
	var rawCfg []byte
	if configJSON != nil {
		rawCfg = []byte(C.GoString(configJSON))
	}

	cfg, err := app.ParseConfig(rawCfg)
	if err != nil {
		return C.CString(string(app.EncodeError(err)))
	}

	// Stop any previously active core instance cleanly before starting a new one.
	MusicCoreStop()

	callbackMu.Lock()
	activeCallback = cb
	activeUserData = userData
	callbackActive = cb != nil
	callbackMu.Unlock()

	emitter := func(eventType, payloadJSON string) {
		callbackMu.RLock()
		defer callbackMu.RUnlock()

		if !callbackActive || activeCallback == nil {
			return
		}

		cEventType := C.CString(eventType)
		cPayload := C.CString(payloadJSON)
		defer C.free(unsafe.Pointer(cEventType))
		defer C.free(unsafe.Pointer(cPayload))

		C.music_core_invoke_callback(activeCallback, cEventType, cPayload, activeUserData)
	}

	router := app.NewRouter(cfg, emitter)
	res, err := router.Start(context.Background())
	if err != nil {
		callbackMu.Lock()
		callbackActive = false
		activeCallback = nil
		activeUserData = nil
		callbackMu.Unlock()
		return C.CString(string(app.EncodeError(err)))
	}

	stateMu.Lock()
	activeRouter = router
	stateMu.Unlock()

	return C.CString(string(app.EncodeOK(res)))
}

//export MusicCoreCall
func MusicCoreCall(method *C.MusicCoreConstChar, reqJSON *C.MusicCoreConstChar) *C.char {
	stateMu.RLock()
	router := activeRouter
	stateMu.RUnlock()

	if router == nil {
		return C.CString(string(app.EncodeError(errors.New("core is not started"))))
	}

	var goMethod string
	if method != nil {
		goMethod = C.GoString(method)
	}

	var rawReq []byte
	if reqJSON != nil {
		rawReq = []byte(C.GoString(reqJSON))
	}

	resp := router.Call(context.Background(), goMethod, rawReq)
	return C.CString(string(resp))
}

//export MusicCoreStop
func MusicCoreStop() {
	stateMu.Lock()
	router := activeRouter
	activeRouter = nil
	stateMu.Unlock()

	if router != nil {
		router.Stop()
	}

	// Acquire write lock to establish a happens-before barrier so no in-flight
	// Go event callback can dereference user_data after MusicCoreStop returns.
	callbackMu.Lock()
	callbackActive = false
	activeCallback = nil
	activeUserData = nil
	callbackMu.Unlock()
}

//export MusicCoreFree
func MusicCoreFree(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}
