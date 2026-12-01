package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"runtime"
	"time"

	"astrorder.dev/app-server/internal/buildinfo"
	"astrorder.dev/app-server/internal/updater"
)

func runUpdate(args []string, output io.Writer) int {
	if len(args) == 0 {
		return cliFailure(output, errors.New("usage: astrorderctl update check|apply [flags]"))
	}
	switch args[0] {
	case "check":
		flags := flag.NewFlagSet("update check", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		repo := flags.String("repo", buildinfo.UpdateRepo, "GitHub repository (owner/repo)")
		apiBase := flags.String("api-base", updater.DefaultAPIBase, "GitHub API base URL")
		mirror := flags.String("mirror", "", "optional download mirror URL")
		prerelease := flags.Bool("prerelease", false, "include prereleases")
		if err := flags.Parse(args[1:]); err != nil {
			return cliFailure(output, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		release, err := updater.CheckLatest(ctx, nil, updater.Config{
			Repo:              *repo,
			APIBase:           *apiBase,
			DownloadMirror:    *mirror,
			IncludePrerelease: *prerelease,
		}, buildinfo.Version, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return cliFailure(output, err)
		}
		newer, _ := updater.IsNewerVersion(release.Version, buildinfo.Version)
		return cliSuccess(output, map[string]any{
			"ok":               true,
			"current_version":  buildinfo.Version,
			"platform":         runtime.GOOS,
			"arch":             runtime.GOARCH,
			"update_available": newer,
			"release":          release,
		})
	case "apply":
		flags := flag.NewFlagSet("update apply", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		root := flags.String("root", "", "absolute installation server root")
		state := flags.String("state-dir", "", "absolute durable state directory")
		installDir := flags.String("install-dir", "", "optional target installation directory or .app bundle")
		pkg := flags.String("package", "", "absolute path to verified downloaded update package")
		version := flags.String("version", "", "target version string")
		sha := flags.String("sha256", "", "expected SHA-256 hex digest of package")
		desktopPID := flags.Int("desktop-pid", 0, "optional running desktop GUI PID to close gracefully")
		relaunch := flags.Bool("relaunch", true, "relaunch desktop application after upgrade")
		if err := flags.Parse(args[1:]); err != nil {
			return cliFailure(output, err)
		}
		if *pkg == "" || !filepath.IsAbs(*pkg) {
			return cliFailure(output, errors.New("update apply requires absolute --package"))
		}
		if *state == "" || !filepath.IsAbs(*state) {
			return cliFailure(output, errors.New("update apply requires absolute --state-dir"))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		res, err := updater.ApplyPackage(ctx, updater.ApplyOptions{
			RootDir:        *root,
			StateDir:       *state,
			InstallDir:     *installDir,
			PackagePath:    *pkg,
			Version:        *version,
			ExpectedSHA256: *sha,
			DesktopPID:     *desktopPID,
			Relaunch:       *relaunch,
		})
		if err != nil {
			return cliFailure(output, err)
		}
		return cliSuccess(output, res)
	default:
		return cliFailure(output, errors.New("unknown update operation; expected check or apply"))
	}
}
