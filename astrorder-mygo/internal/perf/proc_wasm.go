//go:build js && wasm

package perf

import "syscall/js"

// readProcessMemoryMB reads browser JS heap usage when exposed via performance.memory.
func readProcessMemoryMB() (workingSetMB, privateMB float64) {
	perf := js.Global().Get("performance")
	if perf.IsUndefined() || perf.IsNull() {
		return 0, 0
	}
	mem := perf.Get("memory")
	if mem.IsUndefined() || mem.IsNull() {
		return 0, 0
	}
	used := mem.Get("usedJSHeapSize")
	total := mem.Get("totalJSHeapSize")
	if used.IsUndefined() || used.IsNull() {
		return 0, 0
	}
	const mb = 1024.0 * 1024.0
	priv := used.Float() / mb
	ws := priv
	if !total.IsUndefined() && !total.IsNull() {
		ws = total.Float() / mb
	}
	return ws, priv
}
