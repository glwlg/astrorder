//go:build js

package shell

// hudPlatform on Browser WASM delegates exclusively to the in-window Spotlight overlay.
type hudPlatform struct{}

func newHUDPlatform(_ *hudState) *hudPlatform { return &hudPlatform{} }
func (*hudPlatform) supported() bool          { return false }
func (*hudPlatform) isVisible() bool          { return false }
func (*hudPlatform) show()                    {}
func (*hudPlatform) hide()                    {}
func (*hudPlatform) invalidate()              {}
func (*hudPlatform) reclamp()                 {}
func (*hudPlatform) destroy()                 {}
