package app

import (
	"bytes"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"fontlens/internal/fonts"
	"fontlens/internal/localize"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

func (a *appState) inScope(entry *browserEntry) bool {
	switch a.scope {
	case "all":
		return true
	case "system":
		return a.systemIDs[entry.id]
	case "custom":
		for _, root := range a.sources {
			if within(root, entry.face.Path) {
				return true
			}
		}
		return false
	default:
		return within(a.scope, entry.face.Path)
	}
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type browserEntry struct {
	face        fonts.Entry
	id, key     string
	searchNames []string
	order       []byte
	fullOrder   []byte
	inResults   bool
}

func (a *appState) rebuild() {
	seen := make(map[string]struct{})
	query := strings.ToLower(a.query)
	matches := func(name string) bool { return strings.Contains(name, query) }
	for len(a.browserEntries) < len(a.faces) {
		a.browserEntries = append(a.browserEntries, browserEntry{})
	}
	clear(a.browserEntries[len(a.faces):])
	a.browserEntries = a.browserEntries[:len(a.faces)]
	reorder := len(a.browserOrder) != len(a.faces) || a.browserOrderMode != a.sortMode
	var nameOrder *collate.Collator
	var buffer collate.Buffer
	for i, face := range a.faces {
		entry := &a.browserEntries[i]
		if entry.id == "" || !entry.face.Equal(face) {
			names := make([]string, 0, len(face.FamilyNames)+2)
			names = append(names, strings.ToLower(face.FullName), strings.ToLower(filepath.Base(face.Path)))
			for _, name := range face.FamilyNames {
				names = append(names, strings.ToLower(name))
			}
			*entry = browserEntry{face: face, id: face.ID(), key: fontNameKey(face), searchNames: names}
			reorder = true
		}
		if a.sortMode != 0 && entry.order == nil {
			if nameOrder == nil {
				nameOrder = collate.New(language.Chinese, collate.IgnoreCase, collate.Numeric)
			}
			buffer.Reset()
			entry.order = bytes.Clone(nameOrder.KeyFromString(&buffer, face.DisplayName()))
			entry.fullOrder = entry.order
			if face.FullName != face.DisplayName() {
				buffer.Reset()
				entry.fullOrder = bytes.Clone(nameOrder.KeyFromString(&buffer, face.FullName))
			}
		}
		entry.inResults = false
		if (a.format == "" || face.Format == a.format) && slices.ContainsFunc(entry.searchNames, matches) && a.inScope(entry) {
			if _, exists := seen[entry.key]; exists {
				continue
			}
			seen[entry.key] = struct{}{}
			entry.inResults = true
		}
	}
	if reorder {
		a.browserOrderMode = a.sortMode
		if a.sortMode == 0 || len(a.browserOrder) > len(a.faces) {
			a.browserOrder = a.browserOrder[:0]
		}
		for len(a.browserOrder) < len(a.faces) {
			a.browserOrder = append(a.browserOrder, len(a.browserOrder))
		}
	}
	if reorder && a.sortMode != 0 {
		slices.SortFunc(a.browserOrder, func(leftIndex, rightIndex int) int {
			left, right := &a.browserEntries[leftIndex], &a.browserEntries[rightIndex]
			order := bytes.Compare(left.order, right.order)
			if order == 0 {
				order = bytes.Compare(left.fullOrder, right.fullOrder)
			}
			if order == 0 {
				order = strings.Compare(left.id, right.id)
			}
			if a.sortMode == 2 {
				return -order
			}
			return order
		})
	}
	if len(seen) < len(a.rows) {
		clear(a.rows[len(seen):])
	}
	a.rows = a.rows[:0]
	a.selectedRow = -1
	for _, index := range a.browserOrder {
		entry := &a.browserEntries[index]
		if !entry.inResults {
			continue
		}
		if a.selectedID != "" && entry.id == a.selectedID {
			a.selectedRow = len(a.rows)
		}
		a.rows = append(a.rows, entry.face)
	}
	if a.selectedRow < 0 {
		a.selectedID = ""
		a.releaseDetails()
	}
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
		a.rebuild()
		a.table.ScrollTo(0, ui.Start)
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
				a.rebuild()
				a.table.ScrollTo(0, ui.Start)
			}
			compare := fmt.Sprintf(a.t("对比 (%d)", "Compare (%d)"), len(a.compareIDs))
			if ui.Button(c, compare).Disabled(len(a.compareIDs) < 2).Tooltip(a.t("勾选 2–4 款字体进行对比", "Select 2–4 fonts to compare")).Clicked() {
				a.comparePage = true
			}
			filterLabel := a.t("全部格式", "All formats")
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
						a.rebuild()
						a.table.ScrollTo(0, ui.Start)
					}
				}
			})
		})
		if a.compareLimit {
			ui.Text(c, a.t("最多选择 4 款字体进行对比", "Select up to 4 fonts to compare")).TextColor(c.Theme().TextMuted)
		}
		a.previewToolbar(c)
		if len(a.rows) == 0 && (a.query != "" || a.format != "") {
			ui.Column(c).Grow(1).Gap(8).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				message := a.t("没有匹配的字体", "No matching fonts")
				if a.scanning {
					message = a.t("正在扫描，暂未找到匹配的字体", "Scanning for matching fonts…")
				}
				ui.Text(c, message).TextColor(c.Theme().TextMuted)
				if ui.Button(c, a.t("清除筛选", "Clear filters")).Clicked() {
					a.query, a.format = "", ""
					a.rebuild()
					a.table.ScrollTo(0, ui.Start)
				}
			})
			return
		}
		a.table.Selected = &a.selectedRow
		a.table.Sort = &a.tableSort
		a.table.Key = func(row int) any { return a.rows[row].ID() }
		a.table.Label = func(row int) string { return a.fontName(a.rows[row]) }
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
			face := a.rows[row]
			a.selectedID = face.ID()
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
		a.syncPreviews(c, a.rows[first:end], "", a.previewSize, 0, max(44, int(math.Ceil(float64(a.previewSize*1.4)))))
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
				face := a.rows[row]
				cell := ui.Row(c).Fill().AlignItems(ui.Center).Children(func() {
					if column == 0 {
						id := face.ID()
						checked := slices.Contains(a.compareIDs, id)
						label := a.t("对比 ", "Compare ") + a.fontName(face)
						if ui.Checkbox(c, &checked, "").Label(label).Tooltip(label).Changed() {
							if checked && len(a.compareIDs) < 4 {
								a.compareIDs = append(a.compareIDs, id)
								a.compareLimit = false
							} else if checked {
								a.compareLimit = true
							} else {
								a.compareIDs = slices.DeleteFunc(a.compareIDs, func(selected string) bool { return selected == id })
								a.compareLimit = false
							}
						}
					} else if column == 1 {
						name, full := face.DisplayName(), a.fontName(face)
						style := strings.TrimSpace(strings.TrimPrefix(full, name))
						if style != "" {
							style += " · "
						}
						ink := c.Theme().TextMuted
						if row == a.selectedRow {
							ink = c.Theme().AccentText
						}
						ui.Column(c).MinWidth(0).Grow(1).Gap(2).Padding(3, 4).Children(func() {
							ui.Text(c, name).SingleLine().Tooltip(full)
							ui.Text(c, style+face.Format).FontSize(12).TextColor(ink).SingleLine().TruncateMiddle().Tooltip(full)
						})
					} else if face.Family == "" {
						ui.Text(c, a.t("Family Name 未提供", "Family Name unavailable")).TextColor(c.Theme().TextMuted).SingleLine()
					} else {
						a.previewTextView(c, face, face.Family, a.previewSize, 0, max(44, int(math.Ceil(float64(a.previewSize*1.4))))).Tooltip(face.Family)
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
					a.selectedID = a.rows[a.selectedRow].ID()
				}
			}
		})
	})
}
