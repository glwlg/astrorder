package desktopcontrol

import (
	"context"
	"fmt"
	"runtime"
	"sync"
)

// RouterDriver dynamically routes desktop-control operations between trycua/cua (CuaDriver)
// and CursorTouch/Windows-MCP (WindowsMCPDriver) according to Config.Backend:
//   - "auto" (default): uses CuaDriver whenever cua-driver is installed, falling back to
//     WindowsMCPDriver on Windows when cua-driver is absent.
//   - "cua-driver": explicitly selects CuaDriver (cross-platform: Windows/macOS/Linux).
//   - "windows-mcp": explicitly selects WindowsMCPDriver (Windows only).
type RouterDriver struct {
	readConfig func(context.Context) Config
	cua        *CuaDriver
	winMCP     *WindowsMCPDriver // nil on non-Windows hosts

	mu         sync.Mutex
	lastActive string
}

// NewRouterDriver builds the cross-platform dual-backend desktop control driver.
func NewRouterDriver(readConfig func(context.Context) Config, cua *CuaDriver, winMCP *WindowsMCPDriver) *RouterDriver {
	if readConfig == nil {
		readConfig = func(context.Context) Config { return DefaultConfig() }
	}
	if cua == nil {
		cua = NewCuaDriver(readConfig)
	}
	return &RouterDriver{
		readConfig: readConfig,
		cua:        cua,
		winMCP:     winMCP,
	}
}

func (r *RouterDriver) selectDriver(cfg Config) (Driver, error) {
	switch cfg.Backend {
	case BackendCuaDriver:
		return r.cua, nil
	case BackendWindowsMCP:
		if r.winMCP == nil {
			return nil, fmt.Errorf("%w: windows-mcp 仅支持 Windows 宿主机；当前系统（%s）请使用 cua-driver", ErrUnsupportedPlatform, runtime.GOOS)
		}
		return r.winMCP, nil
	default: // BackendAuto
		if r.cua != nil && r.cua.Available(cfg) {
			return r.cua, nil
		}
		if r.winMCP != nil {
			return r.winMCP, nil
		}
		return r.cua, nil
	}
}

func (r *RouterDriver) trackActive(ctx context.Context, chosen Driver) {
	if chosen == nil {
		return
	}
	name := chosen.BackendName()
	r.mu.Lock()
	prev := r.lastActive
	r.lastActive = name
	r.mu.Unlock()

	if prev != "" && prev != name {
		if prev == BackendCuaDriver && r.cua != nil {
			_ = r.cua.Close(ctx)
		}
		if prev == BackendWindowsMCP && r.winMCP != nil {
			_ = r.winMCP.Close(ctx)
		}
	}
}

func (r *RouterDriver) Platform() string {
	return runtime.GOOS
}

func (r *RouterDriver) BackendName() string {
	cfg := r.readConfig(context.Background())
	if drv, err := r.selectDriver(cfg); err == nil && drv != nil {
		return drv.BackendName()
	}
	return BackendCuaDriver
}

func (r *RouterDriver) Info(ctx context.Context) DriverInfo {
	cfg := r.readConfig(ctx)
	drv, err := r.selectDriver(cfg)
	if err != nil {
		return DriverInfo{
			Platform:  runtime.GOOS,
			Backend:   cfg.Backend,
			Supported: false,
			Running:   false,
			Detail:    err.Error(),
		}
	}
	return drv.Info(ctx)
}

func (r *RouterDriver) Invoke(ctx context.Context, action string, payload map[string]any) (*CallResult, error) {
	cfg := r.readConfig(ctx)
	drv, err := r.selectDriver(cfg)
	if err != nil {
		return nil, err
	}
	r.trackActive(ctx, drv)
	return drv.Invoke(ctx, action, payload)
}

func (r *RouterDriver) TestConnection(ctx context.Context, override *Config) (DriverInfo, string, error) {
	cfg := r.readConfig(ctx)
	if override != nil {
		cfg = *override
	}
	drv, err := r.selectDriver(cfg)
	if err != nil {
		return DriverInfo{
			Platform:  runtime.GOOS,
			Backend:   cfg.Backend,
			Supported: false,
			Running:   false,
			Detail:    err.Error(),
		}, "", err
	}
	return drv.TestConnection(ctx, override)
}

func (r *RouterDriver) Close(ctx context.Context) error {
	var firstErr error
	if r.cua != nil {
		if err := r.cua.Close(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if r.winMCP != nil {
		if err := r.winMCP.Close(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
