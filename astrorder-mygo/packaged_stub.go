//go:build js || ios

package main

import (
	"context"
	"errors"
	"strings"

	"astrorder.dev/mygo/internal/api"
)

type packagedBootstrapArgs struct {
	Packaged     bool
	Check        bool
	Backend      string
	APIURL       string
	Token        string
	StateDir     string
	Notification string
}

type packagedKernelController interface {
	Status(ctx context.Context) (map[string]any, error)
	Run(ctx context.Context, target, action string, confirmActive bool) (map[string]any, error)
	Login(ctx context.Context) (string, error)
}

type packagedSession struct{}

func preparePackagedSession(_ packagedBootstrapArgs) (*packagedSession, bool, error) {
	return &packagedSession{}, false, nil
}

func (*packagedSession) ApplyDiscovery(apiCfg *api.Config, args packagedBootstrapArgs) {
	if apiCfg == nil {
		return
	}
	if u := strings.TrimRight(strings.TrimSpace(args.APIURL), "/"); u != "" {
		apiCfg.BaseURL = u
	} else if b := strings.TrimRight(strings.TrimSpace(args.Backend), "/"); b != "" {
		apiCfg.BaseURL = b
	}
	if tok := strings.TrimSpace(args.Token); tok != "" {
		apiCfg.Token = tok
	}
}

func (*packagedSession) AcquireSingleInstance(_ func([]string)) bool { return true }

func (*packagedSession) KernelController() packagedKernelController { return nil }

func (*packagedSession) ClassicWailsLauncher() func() error {
	return func() error {
		return errors.New("当前平台不支持启动桌面经典版（Wails WebView）")
	}
}

func (*packagedSession) HasClassicWails() bool { return false }

func (*packagedSession) StartBackground(
	_ context.Context,
	_ *api.Client,
	_ func(baseURL, token string),
	_ func(),
	_ func(msg string),
) {
}
