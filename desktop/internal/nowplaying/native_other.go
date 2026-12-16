//go:build !darwin

package nowplaying

// System returns a Native that does nothing: Now Playing is macOS only.
func System(func(Command) bool) Native { return noNative{} }

type noNative struct{}

func (noNative) Set(Info)      {}
func (noNative) SetArt([]byte) {}
func (noNative) Clear()        {}
func (noNative) Close()        {}
