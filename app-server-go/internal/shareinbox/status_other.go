//go:build !windows

package shareinbox

import (
	"context"
	"runtime"
)

func (s *Service) Status(_ context.Context) ShareTargetStatus {
	return ShareTargetStatus{
		Platform:     runtime.GOOS,
		Supported:    false,
		Registered:   false,
		EndpointFile: s.EndpointFile(),
		Message:      "Windows Share Target 仅在 Windows 桌面端支持；本地收件 API 仍可用于调试或脚本投递",
	}
}
