package ops

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	sqlBuf           string
	maxRows          int
	confirmed        bool
	lastConfirmedSQL string
}

func (p *Page) loadDBX() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.dbx.loading = true
	p.dbx.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) selectDBXConnection(connID string) {
	if p.client == nil || connID == "" {
		return
	}
	p.mu.Lock()
	p.dbx.selectedConn = connID
	p.dbx.selectedDB = ""
	p.dbx.selectedSch = ""
	p.dbx.databases = nil
	p.dbx.schemas = nil
	p.dbx.confirmed = false
	p.dbx.lastConfirmedSQL = ""
	p.dbx.loading = true
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) selectDBXDatabase(connID, dbName string) {
	if p.client == nil || connID == "" {
		return
	}
	p.mu.Lock()
	p.dbx.selectedDB = dbName
	p.dbx.selectedSch = ""
	p.dbx.schemas = nil
	p.dbx.confirmed = false
	p.dbx.lastConfirmedSQL = ""
	p.dbx.loading = true
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) execDBXQuery(req api.DBXQueryRequest) {
	if p.client == nil || strings.TrimSpace(req.SQL) == "" {
		return
	}
	if req.QueryID == "" {
		req.QueryID = fmt.Sprintf("q-%d", time.Now().UnixNano())
	}
	p.mu.Lock()
	p.dbx.executing = true
	p.dbx.lastQueryID = req.QueryID
	p.dbx.confirmed = false
	p.dbx.lastConfirmedSQL = ""
	p.dbx.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		timeoutSecs := req.TimeoutSecs
		if timeoutSecs <= 0 {
			timeoutSecs = 30
		}
		ctxTimeout := time.Duration(timeoutSecs+10) * time.Second
		if ctxTimeout < 40*time.Second {
			ctxTimeout = 40 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), ctxTimeout)
		defer cancel()
		res, err := p.client.ExecDBXQuery(ctx, req)
		p.mu.Lock()
		p.dbx.executing = false
		p.dbx.confirmed = false
		p.dbx.lastConfirmedSQL = ""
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
		p.notify()
	}()
}

func (p *Page) cancelDBXQuery(queryID string) {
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
		p.notify()
	}()
}

func (p *Page) renderDBX(pal theme.Palette) {
	p.mu.Lock()
	if p.dbx.maxRows <= 0 {
		p.dbx.maxRows = 100
	}
	if p.dbx.confirmed && p.dbx.sqlBuf != p.dbx.lastConfirmedSQL {
		p.dbx.confirmed = false
		p.dbx.lastConfirmedSQL = ""
	}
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
	confirmed := p.dbx.confirmed
	maxRowsVal := p.dbx.maxRows
	p.mu.Unlock()

	opsErrorBanner(pal, errMsg, func() { p.loadDBX() })
	opsStatusBanner(pal, statusMsg)
	compact := p.isCompact()

	var activeConn *api.DBXConnection
	for i := range conns {
		if conns[i].ID == selConnID {
			activeConn = &conns[i]
			break
		}
	}

	// Status & Web Viewer Card
	opsCardCompact(pal, "dbx-status-card", compact, func() {
		opsSectionHeaderCompact(pal, "layers", "DBX 数据库服务状态", nonEmpty(st.UpstreamURL, st.BasePath, "/api/v1/plugins/dbx/"), compact, func() {
			opsStatusBadge(pal, condString(st.Reachable, "online", "offline"))
			if st.Authenticated {
				opsPill(pal, "已鉴权", pal.EmeraldSoft, pal.Emerald)
			}
			if p.client != nil {
				viewerBtn := opsButton(pal, "dbx-open-web", "external-link", "打开 DBX Web Viewer", false, false)
				viewerBtn.OnClick(func() {
					urlStr := p.client.DBXViewerURL()
					if p.cb.OnOpenWebViewer != nil {
						p.openWebViewer("DBX Web Viewer", urlStr)
					} else {
						p.pushToast("DBX Web Viewer: "+urlStr, state.ToastInfo)
					}
				})
			}
		})

		// Connection selector
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("连接:").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			if len(conns) == 0 {
				opsPill(pal, "暂无数据库连接", pal.WellBg, pal.Muted)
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
					chip := opsChipButton(pal, "dbx-conn-"+conn.ID, lbl, conn.ID == selConnID)
					chip.OnClick(func() {
						if conn.ID != selConnID {
							p.selectDBXConnection(conn.ID)
						}
					})
				}
			}
		})

		// Database selector
		if len(dbs) > 0 {
			ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("数据库:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
				for _, db := range dbs {
					db := db
					chip := opsChipButton(pal, "dbx-db-"+db, db, db == selDB)
					chip.OnClick(func() {
						if db != selDB {
							p.selectDBXDatabase(selConnID, db)
						}
					})
				}
			})
		}

		// Schema selector
		if len(schs) > 0 {
			ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("Schema:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
				for _, sc := range schs {
					sc := sc
					chip := opsChipButton(pal, "dbx-sch-"+sc, sc, sc == selSch)
					chip.OnClick(func() {
						p.mu.Lock()
						p.dbx.selectedSch = sc
						p.dbx.confirmed = false
						p.dbx.lastConfirmedSQL = ""
						p.mu.Unlock()
						p.bump()
					})
				}
			})
		}

		if len(bindings) > 0 {
			ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("项目绑定:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
				for i, b := range bindings {
					lbl := nonEmpty(mapString(b, "project", "project_name", "workspace", "connection_id"), fmt.Sprintf("binding-%d", i+1))
					opsPill(pal, lbl, pal.BlueSoft, pal.Blue)
				}
			})
		}
	})

	// SQL Editor & Execution Controls
	opsCardCompact(pal, "dbx-editor-card", compact, func() {
		opsSectionHeaderCompact(pal, "file-code", "SQL 查询执行器", "支持多语句查询、结果行数限制与运行中取消", compact, func() {
			if activeConn != nil && activeConn.IsProd {
				opsPill(pal, "生产库保护", pal.RedSoft, pal.Red)
			}
		})

		minSQLH, maxSQLH := float32(92), float32(200)
		if compact {
			minSQLH, maxSQLH = 74, 150
		}
		opsTextArea(
			pal, "dbx-sql-input", &p.dbx.sqlBuf,
			"输入 SQL 查询语句，例如 SELECT * FROM users LIMIT 20;",
			s.Width(s.Percent(100)), s.MinHeight(minSQLH), s.MaxHeight(maxSQLH), s.Padding(8, 10), s.Font("monospace"), s.FontSize(12), s.LineHeight(1.48), s.TextColor(pal.Ink), s.PlaceholderColor(pal.Subtle), s.Background(pal.CodeBg), s.BorderWidth(1), s.BorderColor(pal.CodeBorder), s.Radius(8),
		)

		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("最大行数:").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
			for _, lim := range []int{50, 100, 500} {
				lim := lim
				chip := opsChipButton(pal, fmt.Sprintf("dbx-lim-%d", lim), fmt.Sprintf("%d", lim), maxRowsVal == lim)
				chip.OnClick(func() {
					p.mu.Lock()
					p.dbx.maxRows = lim
					p.mu.Unlock()
					p.bump()
				})
			}
			if activeConn != nil && activeConn.IsProd {
				cfm := opsChipButton(pal, "dbx-confirm-prod", "确认写操作", confirmed)
				cfm.OnClick(func() {
					p.mu.Lock()
					p.dbx.confirmed = !p.dbx.confirmed
					if p.dbx.confirmed {
						p.dbx.lastConfirmedSQL = p.dbx.sqlBuf
					} else {
						p.dbx.lastConfirmedSQL = ""
					}
					p.mu.Unlock()
					p.bump()
				})
			}
			if !compact {
				ui.Box().Style(s.Grow(1))
			}
			execBtn := opsButton(pal, "dbx-exec-btn", "rocket", "执行 SQL", true, executing || selConnID == "")
			execBtn.OnClick(func() {
				p.mu.RLock()
				curSQL := strings.TrimSpace(p.dbx.sqlBuf)
				curConfirmed := p.dbx.confirmed && p.dbx.sqlBuf == p.dbx.lastConfirmedSQL
				curMaxRows := p.dbx.maxRows
				p.mu.RUnlock()
				p.execDBXQuery(api.DBXQueryRequest{
					ConnectionID: selConnID,
					Database:     selDB,
					Schema:       selSch,
					SQL:          curSQL,
					Confirmed:    curConfirmed,
					MaxRows:      curMaxRows,
					TimeoutSecs:  30,
				})
			})
			cancelBtn := opsDangerButton(pal, "dbx-cancel-btn", "stop", "取消查询", lastQueryID == "")
			cancelBtn.OnClick(func() {
				if lastQueryID != "" {
					p.cancelDBXQuery(lastQueryID)
				}
			})
		})
	})

	// Query Result Table Card
	opsCardCompact(pal, "dbx-result-card", compact, func() {
		sub := "执行 SQL 后在此渲染结果集表格"
		if res != nil {
			sub = fmt.Sprintf("耗时 %dms · %d 个结果集", res.TotalElapsedMs, len(res.Results))
		}
		opsSectionHeaderCompact(pal, "tasks", "查询结果集", sub, compact, func() {
			if res != nil {
				opsStatusBadge(pal, condString(res.OK, "ok", "failed"))
				if res.Truncated {
					opsPill(pal, "结果已截断", pal.AmberSoft, pal.Amber)
				}
			}
		})

		if res == nil || len(res.Results) == 0 {
			opsEmptyState(pal, "layers", "暂无查询结果", "选择数据库连接并点击「执行 SQL」查看结果表格")
			return
		}

		ui.Column().Style(s.Width(s.Percent(100)), s.Gap(10)).Children(func() {
			for si, stmt := range res.Results {
				stmt := stmt
				ui.Column().
					Key(fmt.Sprintf("dbx-stmt-%d", si)).
					Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(9, 10), s.Gap(8)).
					Children(func() {
						ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
							opsPill(pal, fmt.Sprintf("结果 #%d", si+1), pal.BlueSoft, pal.Blue)
							opsPill(pal, fmt.Sprintf("%d 行 · %dms", stmt.RowCount, stmt.ElapsedMs), pal.WellBg, pal.Muted)
							if stmt.AffectedRows != nil {
								opsPill(pal, fmt.Sprintf("影响 %d 行", *stmt.AffectedRows), pal.EmeraldSoft, pal.Emerald)
							}
							if stmt.Message != "" {
								ui.Text(stmt.Message).Style(s.FontSize(11.5), s.TextColor(pal.Muted))
							}
						})
						if stmt.Error != "" {
							ui.Text(stmt.Error).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Red))
						}
						if len(stmt.Columns) > 0 {
							renderDBXTable(pal, si, stmt.Columns, stmt.Rows, compact)
						}
					})
			}
		})
	})
}

func renderDBXTable(pal theme.Palette, stmtIdx int, cols []api.DBXColumnMeta, rows [][]any, compact bool) {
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
		ui.Column().
			Key(fmt.Sprintf("dbx-cards-%d", stmtIdx)).
			Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Gap(6)).
			Children(func() {
				for ri := 0; ri < maxRows; ri++ {
					row := rows[ri]
					ui.Column().
						Key(fmt.Sprintf("dbx-rc-%d-%d", stmtIdx, ri)).
						Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Radius(7), s.Background(condColor(ri%2 == 0, pal.CardBg, pal.CardActive)), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(7, 9), s.Gap(4)).
						Children(func() {
							ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6)).Children(func() {
								for ci := 0; ci < maxCols; ci++ {
									col := cols[ci]
									val := "NULL"
									if ci < len(row) && row[ci] != nil {
										val = formatScalar(row[ci])
									}
									ui.Row().Style(s.Radius(5), s.Background(pal.WellBg), s.Padding(3, 6), s.Gap(4)).Children(func() {
										ui.Text(col.Name+":").Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted))
										ui.Text(val).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(condColor(val == "NULL", pal.Subtle, pal.Ink)))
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

	ui.Column().
		Key(fmt.Sprintf("dbx-tbl-%d", stmtIdx)).
		Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Radius(7), s.BorderWidth(1), s.BorderColor(pal.Border), s.Overflow(s.Clip)).
		Children(func() {
			// Header row
			ui.Row().
				Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Background(pal.WellBg), s.Padding(6, padH), s.Gap(gap)).
				Children(func() {
					for ci := 0; ci < maxCols; ci++ {
						col := cols[ci]
						hdr := col.Name
						if !compact && col.DataType != "" {
							hdr += " (" + col.DataType + ")"
						}
						ui.Text(hdr).
							Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(colMinW), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
			// Data rows
			for ri := 0; ri < maxRows; ri++ {
				row := rows[ri]
				ui.Row().
					Key(fmt.Sprintf("dbx-r-%d-%d", stmtIdx, ri)).
					Style(s.Width(s.Percent(100)), s.MinWidth(0), s.Background(condColor(ri%2 == 0, pal.CardBg, pal.CardActive)), s.BorderColor(pal.Border), s.Padding(5, padH), s.Gap(gap), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						for ci := 0; ci < maxCols; ci++ {
							val := "NULL"
							if ci < len(row) && row[ci] != nil {
								val = formatScalar(row[ci])
							}
							ui.Text(val).
								Style(s.Font("monospace"), s.FontSize(11), s.TextColor(condColor(val == "NULL", pal.Subtle, pal.Ink)), s.Grow(1), s.MinWidth(colMinW), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
			}
		})
}
