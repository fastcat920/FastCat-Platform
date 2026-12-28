//go:build (ios || (darwin && macclient)) && cgo

// The Swift host owns the signer object and keeps it alive until FCClose.
package main

/*
#include <stdlib.h>
#include <stdint.h>
typedef int (*FCSigner)(uintptr_t context, const uint8_t *msg, int count, uint8_t *sig, int capacity);
static inline int fc_sign(FCSigner f, uintptr_t object, uint8_t *msg, int count, uint8_t *sig) {
 return f(object,msg,count,sig,80);
}
*/
import "C"

import (
	"fastcat.local/platform/sdk/terminal"
	"runtime/cgo"
	"unsafe"
)

type signer struct {
	object   C.uintptr_t
	callback C.FCSigner
	public   []byte
}

func (s signer) PublicDER() []byte { return s.public }
func (s signer) SignMessage(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	buf := make([]byte, 80)
	n := C.fc_sign(s.callback, s.object, (*C.uint8_t)(&b[0]), C.int(len(b)), (*C.uint8_t)(&buf[0]))
	if n <= 0 || n > 80 {
		return nil
	}
	return buf[:n]
}
func engine(h C.uintptr_t) *terminal.Engine { return cgo.Handle(h).Value().(*terminal.Engine) }

//export FCNew
func FCNew(opts, session *C.char, key *C.uint8_t, n C.int, obj C.uintptr_t, call C.FCSigner) C.uintptr_t {
	if n < 1 || n > 512 || obj == 0 || call == nil {
		return 0
	}
	e, err := terminal.New(C.GoString(opts), signer{obj, call, C.GoBytes(unsafe.Pointer(key), n)}, C.GoString(session))
	if err != nil {
		return 0
	}
	return C.uintptr_t(cgo.NewHandle(e))
}

//export FCInvoke
func FCInvoke(h C.uintptr_t, op, body *C.char) *C.char {
	return C.CString(engine(h).Invoke(C.GoString(op), C.GoString(body)))
}

//export FCTools
func FCTools(h C.uintptr_t) *C.char { return C.CString(engine(h).SavedTools()) }

//export FCSession
func FCSession(h C.uintptr_t) *C.char { return C.CString(engine(h).SavedSession()) }

//export FCRevision
func FCRevision(h C.uintptr_t) C.int64_t { return C.int64_t(engine(h).RemoteRevision()) }

//export FCRemote
func FCRemote(h C.uintptr_t) *C.char { return C.CString(engine(h).SavedRemote()) }

//export FCObserveRemote
func FCObserveRemote(h C.uintptr_t, raw *C.char) {
	if raw != nil {
		engine(h).ObserveRemote(C.GoString(raw))
	}
}

//export FCWrite
func FCWrite(h C.uintptr_t, b *C.uint8_t, n C.int) C.int {
	if n < 1 || n > 1400 {
		return 0
	}
	if engine(h).WritePacket(unsafe.Slice((*byte)(unsafe.Pointer(b)), int(n))) {
		return 1
	}
	return 0
}

//export FCRead
func FCRead(h C.uintptr_t, b *C.uint8_t, cap C.int) C.int {
	return readInto(h, b, cap, true)
}

//export FCTryRead
func FCTryRead(h C.uintptr_t, b *C.uint8_t, capacity C.int) C.int {
	return readInto(h, b, capacity, false)
}
func readInto(h C.uintptr_t, b *C.uint8_t, capacity C.int, wait bool) C.int {
	if b == nil || capacity <= 0 {
		return 0
	}
	return C.int(engine(h).ReadInto(unsafe.Slice((*byte)(unsafe.Pointer(b)), int(capacity)), wait))
}

//export FCStop
func FCStop(h C.uintptr_t) { engine(h).Close() }

//export FCClose
func FCClose(h C.uintptr_t) { engine(h).Close(); cgo.Handle(h).Delete() }

func main() {}
