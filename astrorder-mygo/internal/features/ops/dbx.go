package ops

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type dbxState struct {
	loaded    bool
	loading   bool
	executing bool
	err       string
	statusMsg string

	dbxStatus    api.DBXStatus
	connections  []api.DBXConnection
	databases    []string
	schemas      []string
	bindings     []map[string]any
	selectedConn string
	selectedDB   string
	selectedSch  string
	lastQueryID  string
	result       *api.DBXQueryResult

	// UI-thread buffers
	sqlBuf    string
	maxRows   int
	confirmed bool
}

func (p *Page) loadDBX(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.dbx.loading = true
	p.dbx.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		st, err := p.client.GetDBXStatus(ctx)
		if err != nil {
			errs = append(errs, "状态: "+err.Error())
		}
		conns, err := p.client.ListDBXConnections(ctx)
		if err != nil {
			errs = append(errs, "连接: "+err.Error())
		}
		bindings, err := p.client.ListDBXBindings(ctx)
		if err != nil {
			errs = append(errs, "绑定: "+err.Error())
		}

		p.mu.RLock()
		selConn := p.dbx.selectedConn
		selDB := p.dbx.selectedDB
		selSch := p.dbx.selectedSch
		p.mu.RUnlock()

		if selConn == "" && len(conns) > 0 {
			selConn = conns[0].ID
			if selDB == "" {
				selDB = conns[0].Database
			}
			if selSch == "" {
				selSch = conns[0].Schema
			}
		}

		var dbs, schs []string
		if selConn != "" {
			if list, dErr := p.client.ListDBXDatabases(ctx, selConn); dErr == nil {
				dbs = list
				if selDB == "" && len(dbs) > 0 {
					selDB = dbs[0]
				}
			}
			if list, sErr := p.client.ListDBXSchemas(ctx, selConn, selDB); sErr == nil {
				schs = list
				if selSch == "" && len(schs) > 0 {
					selSch = schs[0]
				}
			}
		}

		p.mu.Lock()
		p.dbx.loading = false
		p.dbx.loaded = true
		p.dbx.dbxStatus = st
		if conns != nil {
			p.dbx.connections = conns
		}
		if bindings != nil {
			p.dbx.bindings = bindings
		}
		p.dbx.selectedConn = selConn
		p.dbx.selectedDB = selDB
		p.dbx.selectedSch = selSch
		p.dbx.databases = dbs
		p.dbx.schemas = schs
		p.dbx.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) selectDBXConnection(connID string, svc ui.Services) {
	if p.client == nil || connID == "" {
		return
	}
	p.mu.Lock()
	p.dbx.selectedConn = connID
	p.dbx.selectedDB = ""
	p.dbx.selectedSch = ""
	p.dbx.databases = nil
	p.dbx.schemas = nil
	p.dbx.loading = true
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		dbs, err := p.client.ListDBXDatabases(ctx, connID)
		var selDB, selSch string
		var schs []string
		if err == nil && len(dbs) > 0 {
			selDB = dbs[0]
			if list, sErr := p.client.ListDBXSchemas(ctx, connID, selDB); sErr == nil {
				schs = list
				if len(schs) > 0 {
					selSch = schs[0]
				}
			}
		}
		p.mu.Lock()
		p.dbx.loading = false
		if err != nil {
			p.dbx.err = "加载数据库列表失败: " + err.Error()
		} else {
			p.dbx.databases = dbs
			p.dbx.selectedDB = selDB
			p.dbx.schemas = schs
			p.dbx.selectedSch = selSch
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) selectDBXDatabase(connID, dbName string, svc ui.Services) {
	if p.client == nil || connID == "" {
		return
	}
	p.mu.Lock()
	p.dbx.selectedDB = dbName
	p.dbx.selectedSch = ""
	p.dbx.schemas = nil
	p.dbx.loading = true
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		schs, err := p.client.ListDBXSchemas(ctx, connID, dbName)
		p.mu.Lock()
		p.dbx.loading = false
		if err != nil {
			p.dbx.err = "加载 Schema 失败: " + err.Error()
		} else {
			p.dbx.schemas = schs
			if len(schs) > 0 {
				p.dbx.selectedSch = schs[0]
			}
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) execDBXQuery(req api.DBXQueryRequest, svc ui.Services) {
	if p.client == nil || strings.TrimSpace(req.SQL) == "" {
		return
	}
	if req.QueryID == "" {
		req.QueryID = fmt.Sprintf("q-%d", time.Now().UnixNano())
	}
	p.mu.Lock()
	p.dbx.executing = true
	p.dbx.lastQueryID = req.QueryID
	p.dbx.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		res, err := p.client.ExecDBXQuery(ctx, req)
		p.mu.Lock()
		p.dbx.executing = false
		if err != nil {
			p.dbx.err = "SQL 执行失败: " + err.Error()
		} else {
			if res.QueryID != "" {
				p.dbx.lastQueryID = res.QueryID
			}
			p.dbx.result = &res
			if res.OK {
				p.dbx.statusMsg = fmt.Sprintf("查询完成：%d 个结果集，耗时 %dms", len(res.Results), res.TotalElapsedMs)
			} else if res.Error != "" {
				p.dbx.err = res.Error
			}
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) cancelDBXQuery(queryID string, svc ui.Services) {
	if p.client == nil || queryID == "" {
		return
	}
	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.CancelDBXQuery(ctx, queryID)
		p.mu.Lock()
		p.dbx.executing = false
		if err != nil {
			p.dbx.err = "取消查询失败: " + err.Error()
		} else {
			p.dbx.statusMsg = "已发送取消查询指令 (" + queryID + ")"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已取消 SQL 查询", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderDBX(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	executing := p.dbx.executing
	errMsg := p.dbx.err
	statusMsg := p.dbx.statusMsg
	st := p.dbx.dbxStatus
	conns := append([]api.DBXConnection(nil), p.dbx.connections...)
	dbs := append([]string(nil), p.dbx.databases...)
	schs := append([]string(nil), p.dbx.schemas...)
	bindings := append([]map[string]any(nil), p.dbx.bindings...)
	selConnID := p.dbx.selectedConn
	selDB := p.dbx.selectedDB
	selSch := p.dbx.selectedSch
	lastQueryID := p.dbx.lastQueryID
	res := p.dbx.result
	p.mu.RUnlock()

	opsErrorBanner(c, pal, errMsg, func() { p.loadDBX(svc) })
	opsStatusBanner(c, pal, statusMsg)
	compact := p.isCompact(c)

	var activeConn *api.DBXConnection
	for i := range conns {
		if conns[i].ID == selConnID {
			activeConn = &conns[i]
			break
		}
	}

	// Status & Web Viewer Card
	opsCardCompact(c, pal, "dbx-status-card", compact, func() {
		opsSectionHeaderCompact(c, pal, "layers", "DBX 数据库服务状态", nonEmpty(st.UpstreamURL, st.BasePath, "/api/v1/plugins/dbx/"), compact, func() {
			opsStatusBadge(c, pal, condString(st.Reachable, "online", "offline"))
			if st.Authenticated {
				opsPill(c, pal, "已鉴权", pal.EmeraldSoft, pal.Emerald)
			}
			if p.client != nil {
				viewerBtn := opsButton(c, pal, "dbx-open-web", "external-link", "打开 DBX Web Viewer", false, false)
				if viewerBtn.Clicked() {
					urlStr := p.client.DBXViewerURL()
					if p.cb.OnOpenWebViewer != nil {
						p.openWebViewer("DBX Web Viewer", urlStr)
					} else {
						p.pushToast("DBX Web Viewer: "+urlStr, state.ToastInfo)
					}
				}
			}
		})

		// Connection selector
		ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "连接:").FontSize(12).Bold().TextColor(pal.Muted).Shrink(0)
			if len(conns) == 0 {
				opsPill(c, pal, "暂无数据库连接", pal.WellBg, pal.Muted)
			} else {
				for _, conn := range conns {
					conn := conn
					lbl := nonEmpty(conn.Name, conn.ID)
					if conn.DBType != "" {
						lbl += " (" + conn.DBType + ")"
					}
					if conn.IsProd {
						lbl += " [PROD]"
					}
					chip := opsChipButton(c, pal, "dbx-conn-"+conn.ID, lbl, conn.ID == selConnID)
					if chip.Clicked() && conn.ID != selConnID {
						p.selectDBXConnection(conn.ID, svc)
					}
				}
			}
		})

		// Database selector
		if len(dbs) > 0 {
			ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "数据库:").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
				for _, db := range dbs {
					db := db
					chip := opsChipButton(c, pal, "dbx-db-"+db, db, db == selDB)
					if chip.Clicked() && db != selDB {
						p.selectDBXDatabase(selConnID, db, svc)
					}
				}
			})
		}

		// Schema selector
		if len(schs) > 0 {
			ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Schema:").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
				for _, sc := range schs {
					sc := sc
					chip := opsChipButton(c, pal, "dbx-sch-"+sc, sc, sc == selSch)
					if chip.Clicked() {
						p.mu.Lock()
						p.dbx.selectedSch = sc
						p.mu.Unlock()
					}
				}
			})
		}

		if len(bindings) > 0 {
			ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "项目绑定:").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
				for i, b := range bindings {
					lbl := nonEmpty(mapString(b, "project", "project_name", "workspace", "connection_id"), fmt.Sprintf("binding-%d", i+1))
					opsPill(c, pal, lbl, pal.BlueSoft, pal.Blue)
				}
			})
		}
	})

	// SQL Editor & Execution Controls
	opsCardCompact(c, pal, "dbx-editor-card", compact, func() {
		opsSectionHeaderCompact(c, pal, "file-code", "SQL 查询执行器", "支持多语句查询、结果行数限制与运行中取消", compact, func() {
			if activeConn != nil && activeConn.IsProd {
				opsPill(c, pal, "生产库保护", pal.RedSoft, pal.Red)
			}
		})

		minSQLH, maxSQLH := float32(92), float32(200)
		if compact {
			minSQLH, maxSQLH = 74, 150
		}
		ui.TextAreaBase(c.Key("dbx-sql-input"), &p.dbx.sqlBuf).
			WidthPercent(100).
			MinHeight(minSQLH).
			MaxHeight(maxSQLH).
			Padding(8, 10).
			Font("monospace").
			FontSize(12).
			LineHeight(1.48).
			TextColor(pal.Ink).
			Placeholder("输入 SQL 查询语句，例如 SELECT * FROM users LIMIT 20;").
			PlaceholderColor(pal.Subtle).
			Background(pal.CodeBg).
			Border(1, pal.CodeBorder).
			Radius(8)

		ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "最大行数:").FontSize(11.5).TextColor(pal.Muted)
			for _, lim := range []int{50, 100, 500} {
				lim := lim
				chip := opsChipButton(c, pal, fmt.Sprintf("dbx-lim-%d", lim), fmt.Sprintf("%d", lim), p.dbx.maxRows == lim)
				if chip.Clicked() {
					p.dbx.maxRows = lim
				}
			}
			if activeConn != nil && activeConn.IsProd {
				cfm := opsChipButton(c, pal, "dbx-confirm-prod", "确认写操作", p.dbx.confirmed)
				if cfm.Clicked() {
					p.dbx.confirmed = !p.dbx.confirmed
				}
			}
			if !compact {
				ui.Box(c).Grow(1)
			}
			execBtn := opsButton(c, pal, "dbx-exec-btn", "rocket", "执行 SQL", true, executing || selConnID == "")
			if execBtn.Clicked() {
				p.execDBXQuery(api.DBXQueryRequest{
					ConnectionID: selConnID,
					Database:     selDB,
					Schema:       selSch,
					SQL:          strings.TrimSpace(p.dbx.sqlBuf),
					Confirmed:    p.dbx.confirmed,
					MaxRows:      p.dbx.maxRows,
					TimeoutSecs:  30,
				}, svc)
			}
			cancelBtn := opsDangerButton(c, pal, "dbx-cancel-btn", "stop", "取消查询", lastQueryID == "")
			if cancelBtn.Clicked() && lastQueryID != "" {
				p.cancelDBXQuery(lastQueryID, svc)
			}
		})
	})

	// Query Result Table Card
	opsCardCompact(c, pal, "dbx-result-card", compact, func() {
		sub := "执行 SQL 后在此渲染结果集表格"
		if res != nil {
			sub = fmt.Sprintf("耗时 %dms · %d 个结果集", res.TotalElapsedMs, len(res.Results))
		}
		opsSectionHeaderCompact(c, pal, "tasks", "查询结果集", sub, compact, func() {
			if res != nil {
				opsStatusBadge(c, pal, condString(res.OK, "ok", "failed"))
				if res.Truncated {
					opsPill(c, pal, "结果已截断", pal.AmberSoft, pal.Amber)
				}
			}
		})

		if res == nil || len(res.Results) == 0 {
			opsEmptyState(c, pal, "layers", "暂无查询结果", "选择数据库连接并点击「执行 SQL」查看结果表格")
			return
		}

		ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
			for si, stmt := range res.Results {
				stmt := stmt
				ui.Column(c).
					Key(fmt.Sprintf("dbx-stmt-%d", si)).
					WidthPercent(100).
					MinWidth(0).
					Radius(8).
					Background(pal.CardActive).
					Border(1, pal.Border).
					Padding(9, 10).
					Gap(8).
					Children(func() {
						ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
							opsPill(c, pal, fmt.Sprintf("结果 #%d", si+1), pal.BlueSoft, pal.Blue)
							opsPill(c, pal, fmt.Sprintf("%d 行 · %dms", stmt.RowCount, stmt.ElapsedMs), pal.WellBg, pal.Muted)
							if stmt.AffectedRows != nil {
								opsPill(c, pal, fmt.Sprintf("影响 %d 行", *stmt.AffectedRows), pal.EmeraldSoft, pal.Emerald)
							}
							if stmt.Message != "" {
								ui.Text(c, stmt.Message).FontSize(11.5).TextColor(pal.Muted).Wrap()
							}
						})
						if stmt.Error != "" {
							ui.Text(c, stmt.Error).Font("monospace").FontSize(11.5).TextColor(pal.Red).Wrap()
						}
						if len(stmt.Columns) > 0 {
							renderDBXTable(c, pal, si, stmt.Columns, stmt.Rows, compact)
						}
					})
			}
		})
	})
}

func renderDBXTable(c *ui.Context, pal theme.Palette, stmtIdx int, cols []api.DBXColumnMeta, rows [][]any, compact bool) {
	maxCols := len(cols)
	if maxCols > 10 {
		maxCols = 10
	}
	maxRows := len(rows)
	if maxRows > 100 {
		maxRows = 100
	}

	// In narrow Sidecar panels with wide schemas (>4 columns), render compact stacked
	// record cards so every column remains legible with zero horizontal clipping.
	if compact && maxCols > 4 {
		ui.Column(c).
			Key(fmt.Sprintf("dbx-cards-%d", stmtIdx)).
			WidthPercent(100).
			MinWidth(0).
			Gap(6).
			Children(func() {
				for ri := 0; ri < maxRows; ri++ {
					row := rows[ri]
					ui.Column(c).
						Key(fmt.Sprintf("dbx-rc-%d-%d", stmtIdx, ri)).
						WidthPercent(100).
						MinWidth(0).
						Radius(7).
						Background(condColor(ri%2 == 0, pal.CardBg, pal.CardActive)).
						Border(1, pal.Border).
						Padding(7, 9).
						Gap(4).
						Children(func() {
							ui.Row(c).WidthPercent(100).Wrap().Gap(6).Children(func() {
								for ci := 0; ci < maxCols; ci++ {
									col := cols[ci]
									val := "NULL"
									if ci < len(row) && row[ci] != nil {
										val = formatScalar(row[ci])
									}
									ui.Row(c).Radius(5).Background(pal.WellBg).Padding(3, 6).Gap(4).Children(func() {
										ui.Text(c, col.Name+":").Font("monospace").FontSize(10.5).Bold().TextColor(pal.Muted)
										ui.Text(c, val).Font("monospace").FontSize(10.5).TextColor(condColor(val == "NULL", pal.Subtle, pal.Ink))
									})
								}
							})
						})
				}
			})
		return
	}

	colMinW := float32(70)
	padH := float32(10)
	gap := float32(8)
	if compact {
		colMinW = 0
		padH = 7
		gap = 6
	}

	ui.Column(c).
		Key(fmt.Sprintf("dbx-tbl-%d", stmtIdx)).
		WidthPercent(100).
		MinWidth(0).
		Radius(7).
		Border(1, pal.Border).
		Clip().
		Children(func() {
			// Header row
			ui.Row(c).
				WidthPercent(100).
				MinWidth(0).
				Background(pal.WellBg).
				Padding(6, padH).
				Gap(gap).
				Children(func() {
					for ci := 0; ci < maxCols; ci++ {
						col := cols[ci]
						hdr := col.Name
						if !compact && col.DataType != "" {
							hdr += " (" + col.DataType + ")"
						}
						ui.Text(c, hdr).
							Font("monospace").
							FontSize(11).
							Bold().
							TextColor(pal.Ink).
							Grow(1).
							MinWidth(colMinW).
							SingleLine().
							Ellipsis("…")
					}
				})
			// Data rows
			for ri := 0; ri < maxRows; ri++ {
				row := rows[ri]
				ui.Row(c).
					Key(fmt.Sprintf("dbx-r-%d-%d", stmtIdx, ri)).
					WidthPercent(100).
					MinWidth(0).
					Background(condColor(ri%2 == 0, pal.CardBg, pal.CardActive)).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Padding(5, padH).
					Gap(gap).
					Children(func() {
						for ci := 0; ci < maxCols; ci++ {
							val := "NULL"
							if ci < len(row) && row[ci] != nil {
								val = formatScalar(row[ci])
							}
							ui.Text(c, val).
								Font("monospace").
								FontSize(11).
								TextColor(condColor(val == "NULL", pal.Subtle, pal.Ink)).
								Grow(1).
								MinWidth(colMinW).
								SingleLine().
								Ellipsis("…")
						}
					})
			}
		})
}
