package botgroups

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/store"
)

type referenceController struct {
	controlledAgents
	fail bool
}

func (c *referenceController) ReadReply(_ context.Context, agent, session string, ids []string) (string, error) {
	if c.fail {
		return "", errors.New("native offline")
	}
	if agent != "a" || session != "native" || len(ids) != 1 || ids[0] != "answer" {
		return "", errors.New("incorrect native identity")
	}
	return "private native reply", nil
}
func TestGroupReplyPersistsReferencesAndReadsNativeContent(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	controller := &referenceController{}
	pub := &publisher{}
	service, err := New(ctx, Options{Store: st, Controller: controller, Publisher: pub, Authorizer: auth.New(config.Config{BrowserSecret: "fixture"}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if err := st.SetPreference(ctx, "bot_group:g", Group{ID: "g", Members: []Member{{AgentID: "a", MachineID: "local"}}}, true); err != nil {
		t.Fatal(err)
	}
	message := Message{ID: "reply", GroupID: "g", SenderType: "agent", SenderID: "a", Text: "private native reply", SessionID: "native", NativeIDs: []string{"answer"}}
	if err := service.appendMessage(ctx, message); err != nil {
		t.Fatal(err)
	}

	var count int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_preferences WHERE value LIKE '%private native reply%'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("native body persisted", count, err)
	}
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE data LIKE '%private native reply%'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("native body persisted in events", count, err)
	}
	messages, err := service.messages(ctx, "g")
	if err != nil || len(messages) != 1 || messages[0].Text != message.Text {
		t.Fatal("native reply not restored", messages, err)
	}
	if len(pub.events) != 1 || pub.events[0].Type != "bot_group.message" || pub.events[0].Cursor != 0 || pub.events[0].Data["text"] != message.Text {
		t.Fatal("live reply lost", pub.events)
	}
	controller.fail = true
	if _, err := service.messages(ctx, "g"); err == nil {
		t.Fatal("native history failure was hidden")
	}
}

type concurrentReplyController struct {
	controlledAgents
	mu      sync.Mutex
	active  int
	maxSeen int
}

func (c *concurrentReplyController) ReadReply(_ context.Context, agentID, sessionID string, ids []string) (string, error) {
	c.mu.Lock()
	c.active++
	if c.active > c.maxSeen {
		c.maxSeen = c.active
	}
	c.mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	c.mu.Lock()
	c.active--
	c.mu.Unlock()
	return agentID + ":" + sessionID + ":" + ids[0], nil
}

func TestGroupMessagesHydrateDistinctSessionsConcurrentlyInOrder(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	controller := &concurrentReplyController{}
	service, err := New(ctx, Options{Store: st, Publisher: &publisher{}, Controller: controller, Authorizer: auth.New(config.Config{BrowserSecret: "fixture"}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if err := st.SetPreference(ctx, "bot_group:g2", Group{ID: "g2"}, true); err != nil {
		t.Fatal(err)
	}
	for _, m := range []Message{
		{ID: "m0", GroupID: "g2", SenderType: "user", SenderName: "你", Text: "hello"},
		{ID: "m1", GroupID: "g2", SenderType: "agent", SenderID: "a1", SenderName: "Debian", SessionID: "s1", NativeIDs: []string{"n1"}},
		{ID: "m2", GroupID: "g2", SenderType: "agent", SenderID: "a2", SenderName: "WSL", SessionID: "s2", NativeIDs: []string{"n2"}},
		{ID: "m3", GroupID: "g2", SenderType: "agent", SenderID: "a3", SenderName: "Windows", SessionID: "s3", NativeIDs: []string{"n3"}},
	} {
		if err := service.appendMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := service.messages(ctx, "g2")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].Text != "hello" || got[1].Text != "a1:s1:n1" || got[2].Text != "a2:s2:n2" || got[3].Text != "a3:s3:n3" {
		t.Fatalf("unexpected order/text: %+v", got)
	}
	if controller.maxSeen < 2 {
		t.Fatalf("expected concurrent ReadReply across distinct sessions, maxSeen=%d", controller.maxSeen)
	}
}
