package shell

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func TestFlexibleWideSidecarAndNativeExcelWorkbenchLayout(t *testing.T) {
	ui.TakeTurn(t)
	sheetResp := api.SheetPreviewResponse{
		Path:     "/mnt/c/Users/luwei/OneDrive/桌面/工作项目/中后台架构/平台能力组_灾备建设项目事项计划_20261229.xlsx",
		Name:     "平台能力组_灾备建设项目事项计划_20261229.xlsx",
		Format:   "xlsx",
		Encoding: "UTF-8",
		Sheets: []api.SheetTabPreview{
			{
				Name:      "灾备建设事项计划",
				Columns:   []string{"序号", "所属系统", "建设阶段", "工作事项", "责任人", "状态"},
				TotalRows: 6,
				TotalCols: 6,
				Rows: [][]any{
					{1, "数据中台", "一、前置准备与方案确认", "数据中台灾备基线盘点与架构评审", "张三", "已完成"},
					{2, "数据中台", "二、资源开通与网络打通", "灾备关键指标 RTO/RPO 口径对齐", "张三", "进行中"},
					{3, "容器管理平台", "三、方案拆分与授权确认", "500C+88C 软件授权与双中心负载均衡", "李四", "已获 v3 方案"},
					{4, "公共服务平台", "四、应用部署与数据同步", "消息队列与认证中心跨机房双活", "王五", "待排期"},
					{5, "可信数据空间", "五、安全检测与切换演练", "主空间连接器高危复测与专线压测", "赵六", "暂排 2027-01"},
					{6, "数据管理系统", "六、运维交接与常态化运行", "灾备巡检手册与自动演练脚本交付", "钱七", "待确认"},
				},
			},
			{
				Name:      "系统总览与前置卡点",
				Columns:   []string{"系统名称", "事项数", "当前状态", "关键卡点"},
				TotalRows: 3,
				TotalCols: 4,
				Rows: [][]any{
					{"容器管理平台", 10, "已获 v3 方案", "待落实双中心商业负载均衡 VIP"},
					{"可信数据空间", 8, "暂排 2027-01", "待主空间方案闭环"},
					{"数据管理系统", 7, "未收到方案", "待补齐 5 项运维底数"},
				},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/office/preview/sheet":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(sheetResp)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.PerfHUDVisible = false
		s.Dark = false
		s.Sidebar.Collapsed = false
		s.Noosphere.ChatHomeActive = true
		s.Noosphere.ActiveRealmID = "work"
		s.Noosphere.Glance = api.NoosphereGlance{
			MemoryCount:    120,
			PrincipleCount: 44,
			Realms: []api.NoosphereRealm{
				{ID: "work", Name: "工作", Slug: "work"},
				{ID: "invest", Name: "个人投资", Slug: "invest"},
				{ID: "life", Name: "生活", Slug: "life"},
			},
		}
		s.Sidecar.SelectedFilePath = sheetResp.Path
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	wb := NewWorkbench(st, client, pc)
	defer wb.Sidecar().Release()

	wb.Sidecar().OpenTab(state.SidecarPreview)
	st.SetSidecarWidth(1080) // Well beyond the old 860px ceiling!

	tt := ui.NewTesterWith(wb.View, 1920, 1080, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("数据中台灾备基线盘点与架构评审") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	tt.Frame()

	// 1. Verify zero triple headers, real filename tab, and native Excel table rendered!
	if tt.HasText("浏览器 / 预览") || tt.HasText("内嵌视图") {
		t.Fatalf("unexpected legacy stacked preview chrome; texts=%v", tt.Texts())
	}
	if !tt.HasText("数据中台灾备基线盘点与架构评审") || !tt.HasText("灾备建设事项计划 (6)") {
		t.Fatalf("expected native MyGo Excel grid rendered; texts=%v", tt.Texts())
	}

	// 2. Verify Sidecar actually expanded to 1080px AND Noosphere Chat + Composer stayed cleanly inside bounds!
	compRect := wb.ChatView().ComposerBounds()
	if compRect.W < 420 || compRect.X+compRect.W > 1920-1080+2 {
		t.Fatalf("unexpected fluid chat composer bounds beside 1080px Sidecar: %+v", compRect)
	}

	snapDir := os.Getenv("FLEXIBLE_SIDECAR_SNAPSHOT_DIR")
	if snapDir != "" {
		writeFlexiblePNG(t, snapDir, "01_noosphere_wide_native_excel.png", tt)
	}

	// 3. Push Sidecar all the way to 1200px (leaving ~384px Chat) in regular Chat mode -> zero clipping!
	st.Update(func(s *state.State) {
		s.Noosphere.ChatHomeActive = false
	})
	st.SetSidecarWidth(1200)
	tt.Frame()
	tt.Frame()

	compRect = wb.ChatView().ComposerBounds()
	if compRect.W < 340 || compRect.X+compRect.W > 1920-1200+2 {
		t.Fatalf("unexpected narrow chat composer bounds beside 1200px Sidecar: %+v", compRect)
	}
	if snapDir != "" {
		writeFlexiblePNG(t, snapDir, "02_chat_narrow_wide_sidecar.png", tt)
	}
	assertCleanShellReactivity(t, tt)
}

func writeFlexiblePNG(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
}
