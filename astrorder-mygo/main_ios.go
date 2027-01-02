//go:build ios

package main

import (
	"context"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/mobile"
	"astrorder.dev/mygo/internal/state"
)

func main() {
	cfg := mobile.LoadServerConfig()

	store := state.NewStore()
	store.EnableUIPrefsPersistence(true)
	_ = store.LoadUIPrefs()
	store.EnableComposerDraftPersistence(true)
	_ = store.LoadComposerDrafts()
	store.EnableMessageCachePersistence(true)
	_ = store.LoadMessageCache()
	client := api.NewClient(api.Config{
		BaseURL: cfg.ActiveURL,
		Token:   cfg.Token,
	})
	app := mobile.NewMobileApp(store, client, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mygo.App.SetName("星序")
	mygo.App.OnOpenURL(func(u string) {
		app.HandleOpenURL(u)
	})
	mygo.App.OnOpenFile(func(path string) {
		app.HandleOpenFile(path)
	})
	mygo.App.OnMemoryWarning(func() {
		app.HandleMemoryWarning()
	})
	mygo.App.OnNotificationClick(func(id string) {
		app.HandleNotificationClick(id)
	})
	mygo.Network.OnChanged(func(status mygo.NetworkStatus) {
		app.HandleNetworkChanged(status)
	})
	mygo.Power.OnSuspend(func() {
		app.HandleEnterBackground()
	})
	mygo.Power.OnResume(func() {
		app.HandleForegroundResume("power_resume")
	})
	mygo.App.OnDidBecomeActive(func() {
		app.HandleForegroundResume("did_become_active")
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		_ = store.FlushComposerDrafts()
		_ = store.FlushMessageCache()
	})
	mygo.App.OnQuit(func() {
		_ = store.FlushComposerDrafts()
		_ = store.FlushMessageCache()
		cancel()
		app.Stop()
	})

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "星序",
			BackgroundColor: "light-dark(#F5F4F0, #131416)",
			Content:         ui.View(app.View),
		})
		app.AttachWindow(win)
		win.OnClosed(func() {
			cancel()
			app.Stop()
		})
		app.Start(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
