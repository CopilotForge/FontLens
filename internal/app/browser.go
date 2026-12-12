package app

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"fontlens/internal/fonts"
	"fontlens/internal/localize"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type browserFilter struct {
	scope, query, format string
}

func (filter browserFilter) inScope(entry *browserEntry, sources []string, system map[string]bool) bool {
	switch filter.scope {
	case "all":
		return true
	case "system":
		return system[entry.id]
	case "custom":
		for _, root := range sources {
			if within(root, entry.Path) {
				return true
			}
		}
		return false
	default:
		return within(filter.scope, entry.Path)
	}
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type browserEntry struct {
	fonts.Entry
	id, key     string
	searchNames []string
	order       []byte
	fullOrder   []byte
}

type browserIndex struct {
	browserEntries []*browserEntry
	ordered        []*browserEntry
	filter         browserFilter
	matches        map[string]*browserEntry
}

func compareNames(left, right *browserEntry) int {
	if order := bytes.Compare(left.order, right.order); order != 0 {
		return order
	}
	if order := bytes.Compare(left.fullOrder, right.fullOrder); order != 0 {
		return order
	}
	return strings.Compare(left.id, right.id)
}

func (index *browserIndex) extend(faces []fonts.Entry) {
	if len(faces) == 0 {
		return
	}
	nameOrder := collate.New(language.Chinese, collate.IgnoreCase, collate.Numeric)
	var buffer collate.Buffer
	batch := make([]browserEntry, len(faces))
	added := make([]*browserEntry, len(faces))
	for position, face := range faces {
		names := make([]string, 0, len(face.FamilyNames)+2)
		names = append(names, strings.ToLower(face.FullName), strings.ToLower(filepath.Base(face.Path)))
		for _, name := range face.FamilyNames {
			names = append(names, strings.ToLower(name))
		}
		entry := &batch[position]
		*entry = browserEntry{Entry: face, id: face.ID(), key: fontNameKey(face), searchNames: names}
		buffer.Reset()
		entry.order = bytes.Clone(nameOrder.KeyFromString(&buffer, face.DisplayName()))
		entry.fullOrder = entry.order
		if face.FullName != face.DisplayName() {
			buffer.Reset()
			entry.fullOrder = bytes.Clone(nameOrder.KeyFromString(&buffer, face.FullName))
		}
		added[position] = entry
	}
	index.browserEntries = append(index.browserEntries, added...)
	slices.SortFunc(added, compareNames)
	previous := index.ordered
	merged := make([]*browserEntry, 0, len(index.browserEntries))
	for len(previous) > 0 && len(added) > 0 {
		if compareNames(previous[0], added[0]) <= 0 {
			merged = append(merged, previous[0])
			previous = previous[1:]
		} else {
			merged = append(merged, added[0])
			added = added[1:]
		}
	}
	index.ordered = append(append(merged, previous...), added...)
}

func (index *browserIndex) results(added []fonts.Entry, filter browserFilter, mode int, sources []string, system map[string]bool) []*browserEntry {
	start := len(index.browserEntries)
	index.extend(added)
	if index.matches == nil || index.filter != filter {
		start = 0
		index.filter = filter
		if index.matches == nil {
			index.matches = make(map[string]*browserEntry, len(index.browserEntries))
		} else {
			clear(index.matches)
		}
	}
	matches := func(name string) bool { return strings.Contains(name, filter.query) }
	for _, entry := range index.browserEntries[start:] {
		if (filter.format == "" || entry.Format == filter.format) && index.matches[entry.key] == nil &&
			(filter.query == "" || slices.ContainsFunc(entry.searchNames, matches)) && filter.inScope(entry, sources, system) {
			index.matches[entry.key] = entry
		}
	}
	order := index.ordered
	if mode == 0 {
		order = index.browserEntries
	}
	rows := make([]*browserEntry, 0, len(index.matches))
	for _, entry := range order {
		if index.matches[entry.key] == entry {
			rows = append(rows, entry)
		}
	}
	if mode == 2 {
		slices.Reverse(rows)
	}
	return rows
}

func (a *appState) currentFilter() browserFilter {
	return browserFilter{a.scope, strings.ToLower(a.query), a.format}
}

func (a *appState) applyRows(rows []*browserEntry) {
	a.rows = rows
	a.selectedRow = -1
	if a.selectedID != "" {
		a.selectedRow = slices.IndexFunc(rows, func(entry *browserEntry) bool { return entry.id == a.selectedID })
	}
	if a.selectedRow < 0 {
		a.selectedID = ""
		a.releaseDetails()
	}
	if a.scrollResults {
		a.table.ScrollTo(0, ui.Start)
		a.scrollResults = false
	}
}

func (a *appState) rebuild() {
	if a.browserBusy {
		a.browserQueued = true
		return
	}
	if a.window == nil {
		for position, entry := range a.browserEntries {
			if position >= len(a.faces) || !entry.Equal(a.faces[position]) {
				a.browserReset = true
				break
			}
		}
	}
	if a.browserReset {
		a.browserIndex = browserIndex{}
		a.browserReset = false
	}
	filter, mode := a.currentFilter(), a.sortMode
	added := a.faces[len(a.browserEntries):]
	if a.window == nil {
		a.applyRows(a.results(added, filter, mode, a.sources, a.systemIDs))
		return
	}
	added = slices.Clone(added)
	sources := slices.Clone(a.sources)
	var system map[string]bool
	if filter.scope == "system" {
		system = maps.Clone(a.systemIDs)
	}
	a.browserBusy = true
	go func() {
		rows := a.results(added, filter, mode, sources, system)
		a.window.Update(func() {
			a.browserBusy = false
			if !a.browserReset && filter == a.currentFilter() && mode == a.sortMode {
				a.applyRows(rows)
				if !a.scanning {
					a.pruneFamilyPreviews()
				}
			}
			if a.browserQueued {
				a.browserQueued = false
				a.rebuild()
			}
		})
	}()
}

type scopeCounter struct {
	totals      map[string]int
	names       map[string]map[string]struct{}
	directories map[string][]string
}

func newScopeCounter() *scopeCounter {
	return &scopeCounter{
		totals:      make(map[string]int),
		names:       make(map[string]map[string]struct{}),
		directories: make(map[string][]string),
	}
}

func (a *appState) recount() {
	counter := newScopeCounter()
	for _, face := range a.faces {
		counter.add(face, a.systemIDs[face.ID()], a.sources)
	}
	a.scopeCounts = counter.totals
}

func (counter *scopeCounter) add(face fonts.Entry, system bool, sources []string) {
	key := fontNameKey(face)
	counter.addName("all", key)
	if system {
		counter.addName("system", key)
	}
	directory := filepath.Dir(face.Path)
	scopes, known := counter.directories[directory]
	if !known {
		for _, root := range sources {
			if within(root, directory) {
				scopes = append(scopes, "custom")
				break
			}
		}
		for current := directory; ; {
			scopes = append(scopes, scopeKey(current))
			parent := filepath.Dir(current)
			if parent == current {
				break
			}
			current = parent
		}
		counter.directories[directory] = scopes
	}
	for _, scope := range scopes {
		counter.addName(scope, key)
	}
}

func fontNameKey(face fonts.Entry) string {
	if name := strings.TrimSpace(face.FullName); name != "" {
		return strings.ToLower(name)
	}
	return face.ID()
}

func (counter *scopeCounter) addName(scope, key string) {
	names := counter.names[scope]
	if names == nil {
		names = make(map[string]struct{})
		counter.names[scope] = names
	}
	names[key] = struct{}{}
	counter.totals[scope] = len(names)
}

func (a *appState) count(scope string) int {
	return a.scopeCounts[scopeKey(scope)]
}

func scopeKey(scope string) string {
	switch scope {
	case "all", "system", "custom":
		return scope
	}
	path := strings.TrimSuffix(filepath.Clean(scope), string(filepath.Separator))
	return strings.Map(func(character rune) rune {
		for {
			folded := unicode.SimpleFold(character)
			if folded <= character {
				return folded
			}
			character = folded
		}
	}, path)
}

func styleLabel(face fonts.Entry) string {
	if face.NameMissing {
		return ""
	}
	full := strings.TrimSpace(face.FullName)
	if suffix, found := strings.CutPrefix(full, face.DisplayName()); found {
		return strings.TrimLeft(suffix, " -·")
	}
	if space := strings.LastIndexByte(full, ' '); space >= 0 {
		suffix := full[space+1:]
		if len(suffix) > 1 && suffix[0] == 'W' && suffix[1] >= '0' && suffix[1] <= '9' {
			return suffix
		}
	}
	return full
}

func (a *appState) browser(c *ui.Context, width float32) {
	const padding = 16
	const scrollbarColumn = 3
	if a.tableSort != a.sortSeen {
		a.sortMode = (a.sortMode + 1) % 3
		switch a.sortMode {
		case 1:
			a.tableSort = ui.SortOrder{Column: "name"}
		case 2:
			a.tableSort = ui.SortOrder{Column: "name", Descending: true}
		default:
			a.tableSort = ui.SortOrder{}
		}
		a.sortSeen = a.tableSort
		a.scrollResults = true
		a.rebuild()
	}
	ui.Column(c).Fill().Padding(padding).Gap(12).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			toggle := a.t("收起字体目录", "Hide font folders")
			if a.sidebarHidden {
				toggle = a.t("展开字体目录", "Show font folders")
			}
			if ui.Button(c, "\ue700").Font("Segoe MDL2 Assets").Size(34, 32).Padding(0).Label(toggle).Tooltip(toggle).Clicked() {
				a.sidebarHidden = !a.sidebarHidden
			}
			if ui.SearchField(c, &a.query).Placeholder(a.t("搜索字体全名、家族名或文件名", "Search by font name, family, or file name")).Grow(1).Changed() {
				a.searchAt = c.Now().Add(75 * time.Millisecond)
			}
			if !a.searchAt.IsZero() {
				if remaining := a.searchAt.Sub(c.Now()); remaining > 0 {
					c.After(remaining)
				} else {
					a.searchAt = time.Time{}
					a.scrollResults = true
					a.rebuild()
				}
			}
			if a.query != "" || a.format != "" {
				ui.Textf(c, "%d / %d", len(a.rows), a.count(a.scope)).FontSize(12).SingleLine().Shrink(0).TextColor(c.Theme().TextMuted)
			}
			compare := fmt.Sprintf(a.t("对比 %d/4", "Compare %d/4"), len(a.compareIDs))
			if width < 550 {
				compare = fmt.Sprintf("%d/4", len(a.compareIDs))
			}
			if ui.Button(c, compare).Label(fmt.Sprintf(a.t("对比 %d/4", "Compare %d/4"), len(a.compareIDs))).Disabled(len(a.compareIDs) < 2).Tooltip(a.t("勾选 2–4 款字体进行对比", "Select 2–4 fonts to compare")).Clicked() {
				a.comparePage = true
			}
			filterLabel := a.t("全部格式", "All formats")
			if width < 550 {
				filterLabel = a.t("格式", "Format")
			}
			if a.format != "" {
				filterLabel = a.format
			}
			ui.MenuButton(c, filterLabel, func(menu *ui.Menu) {
				for _, format := range []string{"", "TTF", "OTF", "TTC", "OTC", "WOFF", "WOFF2"} {
					label := format
					if label == "" {
						label = a.t("全部格式", "All formats")
					}
					if menu.Item(label).Checked(a.format == format).Chosen() && a.format != format {
						a.format = format
						a.scrollResults = true
						a.rebuild()
					}
				}
			})
		})
		a.previewToolbar(c, width)
		if len(a.rows) == 0 && (a.query != "" || a.format != "") {
			ui.Column(c).Grow(1).Gap(8).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				message := a.t("没有匹配的字体", "No matching fonts")
				if a.scanning {
					message = a.t("正在扫描，暂未找到匹配的字体", "Scanning for matching fonts…")
				}
				ui.Text(c, message).TextColor(c.Theme().TextMuted)
				if ui.Button(c, a.t("清除筛选", "Clear filters")).Clicked() {
					a.query, a.format = "", ""
					a.scrollResults = true
					a.rebuild()
				}
			})
			return
		}
		if len(a.rows) == 0 {
			ui.Column(c).Grow(1).Gap(10).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				if a.scanning || a.browserBusy {
					ui.Text(c, a.t("正在加载字体…", "Loading fonts…")).TextColor(c.Theme().TextMuted)
					return
				}
				if a.unavailable[a.scope] {
					ui.Text(c, a.t("文件夹不可访问，请检查路径或连接", "Folder unavailable. Check the path or connection.")).Bold()
				} else {
					ui.Text(c, a.t("当前目录没有可用字体", "No fonts available in this folder")).Bold()
				}
				if ui.Button(c, a.t("添加文件夹", "Add folder")).Clicked() {
					a.chooseFolder()
				}
				if ui.Button(c, a.t("重新扫描", "Scan again")).Clicked() {
					a.refresh()
				}
			})
			return
		}
		a.table.Selected = &a.selectedRow
		a.table.Sort = &a.tableSort
		a.table.Key = func(row int) any { return a.rows[row].id }
		a.table.Label = func(row int) string { return a.fontName(a.rows[row].Entry) }
		// Scan batches can insert sorted rows above the current viewport.
		a.table.KeepOffset = true
		a.table.HeaderCell = func(cell ui.Element, column int) {
			if column == scrollbarColumn {
				cell.AccessHidden(true)
			}
		}
		a.table.CellMenu = func(m *ui.Menu, row, column int) {
			if column == scrollbarColumn {
				return
			}
			a.selectedRow = row
			face := a.rows[row].Entry
			a.selectedID = a.rows[row].id
			family := face.Family
			if m.Item(a.t("复制 Family Name", "Copy family name")).Disabled(family == "").Chosen() {
				mygo.Clipboard.WriteText(family)
			}
			if m.Item(a.t("复制字体文件", "Copy font file")).Chosen() {
				if err := mygo.Clipboard.WriteFiles(face.Path); err != nil {
					a.errors = append(a.errors, localize.Errorf("复制字体文件失败: %v", "Could not copy font file: %v", err))
					a.showErrors = true
				}
			}
			if m.Item(a.t("打开该字体所在目录", "Show font in File Explorer")).Chosen() {
				if err := revealFontFile(face.Path); err != nil {
					a.errors = append(a.errors, localize.Errorf("定位字体文件失败: %v", "Could not locate font file: %v", err))
					a.showErrors = true
				}
			}
		}
		sortTitle := a.t("名称", "Name")
		if a.sortMode == 0 {
			sortTitle += a.t(" · 原始顺序", " · Original order")
		}
		nameWidth := max(144, defaultNameWidth+(width-defaultCenterWidth)/2)
		columns := []ui.TableColumn{
			{Title: a.t("对比", "Pick"), ID: "compare", Width: 52},
			{Title: sortTitle, ID: "name", Width: nameWidth, Sortable: true},
			{Title: a.t("字样", "Preview"), ID: "preview"},
			{ID: "scrollbar", Width: padding, Fixed: true},
		}
		listTheme := *c.Theme()
		listTheme.Spacing = 3
		// Visible reports the last frame; reading it requests a new frame when scrolling changes it.
		first, last := a.table.Visible()
		first = min(max(0, first), len(a.rows))
		end := min(max(first, last+1), len(a.rows))
		sample := a.previewText
		if a.listSample {
			remaining := 32
			for offset := range sample {
				if remaining == 0 {
					sample = sample[:offset]
					break
				}
				remaining--
			}
		}
		listText := func(face fonts.Entry) string {
			if a.listSample {
				return sample
			}
			return face.Family
		}
		rowHeight := max(44, int(math.Ceil(float64(a.previewSize*1.4))))
		for _, entry := range a.rows[first:end] {
			if text := listText(entry.Entry); text != "" {
				a.syncPreview(c, entry.Entry, text, a.previewSize, 0, rowHeight)
			}
		}
		tablePane := ui.Themed(c, &listTheme).Grow(1).Margin(0, -padding, -padding, 0)
		bars := ui.ScrollbarStyle{Track: listTheme.Background}
		if !tablePane.Hovered() {
			bars.Thumb = listTheme.Background
		}
		tablePane.Children(func() {
			if ui.Table(c, &a.table, columns, len(a.rows), func(row, column int) {
				if column == scrollbarColumn {
					return
				}
				face := a.rows[row].Entry
				cell := ui.Row(c).Fill().AlignItems(ui.Center).Children(func() {
					if column == 0 {
						id := a.rows[row].id
						checked := slices.Contains(a.compareIDs, id)
						label := a.t("对比 ", "Compare ") + a.fontName(face)
						limit := !checked && len(a.compareIDs) == 4
						hint := label
						if limit {
							hint = a.t("已选择 4 款，请先取消勾选一款", "Four selected. Deselect a font first.")
						}
						if ui.Checkbox(c, &checked, "").Label(label).Tooltip(hint).Disabled(limit).Changed() {
							if checked {
								if len(a.compareIDs) < 4 {
									a.compareIDs = append(a.compareIDs, id)
								}
							} else {
								a.compareIDs = slices.DeleteFunc(a.compareIDs, func(selected string) bool { return selected == id })
							}
						}
					} else if column == 1 {
						ui.Text(c, face.DisplayName()).FontSize(15).SingleLine().MinWidth(0).Grow(1).PaddingX(4).
							Tooltip(a.fontName(face) + " · " + face.Format)
						if a.familyCounts[face.DisplayName()] > 1 {
							if style := styleLabel(face); style != "" {
								ink := c.Theme().TextMuted
								if a.selectedRow == row {
									ink = c.Theme().AccentText
								}
								ui.Text(c, style).FontSize(12).SingleLine().MaxWidth(96).TextColor(ink).Tooltip(a.fontName(face))
							}
						}
					} else if !a.listSample && face.Family == "" {
						ui.Text(c, a.t("Family Name 未提供", "Family Name unavailable")).TextColor(c.Theme().TextMuted).SingleLine()
					} else if text := listText(face); text != "" {
						a.previewTextView(c, face, text, a.previewSize, 0, rowHeight).Tooltip(text)
					} else {
						ui.Box(c).Height(float32(rowHeight))
					}
				})
				if row == len(a.rows)-1 {
					cell.Margin(0, 0, padding, 0)
				}
				if cell.RowDoubleClicked() {
					path, err := windows.UTF16PtrFromString(face.Path)
					if err == nil {
						err = windows.ShellExecute(0, nil, path, nil, nil, windows.SW_SHOWNORMAL)
					}
					if err != nil {
						a.errors = append(a.errors, localize.Errorf("打开字体文件失败: %v", "Could not open font file: %v", err))
						a.showErrors = true
					}
				}
			}).Grow(1).ScrollbarStyle(bars).KeepScrollbars(true).Changed() {
				if a.selectedRow >= 0 && a.selectedRow < len(a.rows) {
					a.selectedID = a.rows[a.selectedRow].id
				}
			}
		})
	})
}
