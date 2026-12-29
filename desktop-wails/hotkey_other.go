//go:build !windows

package main

type globalHotkeyManager struct{}

func newGlobalHotkeyManager(_ string, _ func()) *globalHotkeyManager {
	return &globalHotkeyManager{}
}

func (m *globalHotkeyManager) SetBinding(_ uintptr, _ string, _ func()) {}

func (m *globalHotkeyManager) SetSpec(_ string) {}

func (m *globalHotkeyManager) Stop() {}
