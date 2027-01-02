//go:build js

package shell

// capsulePlatform on Browser WASM delegates to the in-window floating pill overlay.
type capsulePlatform struct{}

func newCapsulePlatform(_ *capsuleState) *capsulePlatform { return &capsulePlatform{} }
func (*capsulePlatform) show() bool                       { return false }
func (*capsulePlatform) hide()                            {}
func (*capsulePlatform) invalidate()                      {}
func (*capsulePlatform) reclamp()                         {}
func (*capsulePlatform) destroy()                         {}
