package nowplaying

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework MediaPlayer
#include <stdlib.h>

void npStart(void);
void npSet(const char *title, const char *artist, const char *album, double duration, double elapsed,
	int playing, int canSeek, int disabled);
void npSetArt(const void *img, int size);
void npClear(void);
void npClose(void);
*/
import "C"

import (
	"sync/atomic"
	"time"
	"unsafe"
)

// command is the hub's Command, which the remote command handlers call.
var command atomic.Pointer[func(Command) bool]

// System returns macOS's Now Playing, sending remote commands to cmd. Call it once.
func System(cmd func(Command) bool) Native {
	command.Store(&cmd)
	C.npStart()
	return systemNative{}
}

type systemNative struct{}

func (systemNative) Set(i Info) {
	title, artist, album := C.CString(i.Title), C.CString(i.Artist), C.CString(i.Album)
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(artist))
	defer C.free(unsafe.Pointer(album))
	C.npSet(title, artist, album, C.double(i.Duration.Seconds()), C.double(i.Elapsed.Seconds()),
		cbool(i.Playing), cbool(i.CanSeek), cbool(i.Disabled))
}

func (systemNative) SetArt(img []byte) {
	if len(img) == 0 {
		C.npSetArt(nil, 0)
		return
	}
	C.npSetArt(unsafe.Pointer(&img[0]), C.int(len(img)))
}

func (systemNative) Clear() { C.npClear() }
func (systemNative) Close() { C.npClose() }

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// Codes of the remote commands, as native_darwin.m sends them.
var commandNames = [...]string{CmdToggle, CmdPlay, CmdPause, CmdNext, CmdPrevious, CmdSeek}

// npCommand is called on the main thread by a remote command handler; it must not block.
//
//export npCommand
func npCommand(code C.int, position C.double) C.int {
	cmd := command.Load()
	if cmd == nil || code < 0 || int(code) >= len(commandNames) {
		return 0
	}
	c := Command{Cmd: commandNames[code], Position: time.Duration(float64(position) * float64(time.Second))}
	return cbool((*cmd)(c))
}
