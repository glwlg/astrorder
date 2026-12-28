//go:build js && wasm

package main

import (
	"net/url"
	"strings"
	"syscall/js"
)

func parseLaunchOptions() launchOptions {
	var opts launchOptions
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return opts
	}
	search := strings.TrimPrefix(loc.Get("search").String(), "?")
	q, err := url.ParseQuery(search)
	if err != nil {
		return opts
	}
	if v := strings.ToLower(strings.TrimSpace(q.Get("perf"))); v == "1" || v == "true" {
		opts.PerfHUD = true
	}
	return opts
}
