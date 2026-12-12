package app

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"fontlens/internal/coverage"
	"fontlens/internal/fonts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var coverageSlots = make(chan struct{}, 1)

func coverageKey(face fonts.Entry) string {
	return fmt.Sprintf("%s:%d:%d", face.ID(), face.Size, face.Modified)
}

func (a *appState) coverageCacheKey(face fonts.Entry) string {
	return charsetCacheKey(face, a.charsetRevision)
}

func charsetCacheKey(face fonts.Entry, revision int64) string {
	return fmt.Sprintf("%s:charsets:v2:%d", coverageKey(face), revision)
}

func (a *appState) cachedCoverage(face fonts.Entry) (coverage.Result, bool) {
	if result, ready := a.coverageCache[a.coverageCacheKey(face)]; ready {
		return result, true
	}
	for key, result := range a.coverageCache {
		if strings.HasPrefix(key, coverageKey(face)+":charsets:") {
			return result, true
		}
	}
	return coverage.Result{}, false
}

func (a *appState) readCoverage(ctx context.Context, face fonts.Face, key string, imported []coverage.Definition) (coverage.Result, error) {
	if err := ctx.Err(); err != nil {
		return coverage.Result{}, err
	}
	if a.store != nil {
		if result, found := a.store.Coverage(key); found {
			return result, ctx.Err()
		}
	}
	result, err := coverage.AnalyzeWithContext(ctx, face.Characters, imported)
	if err != nil {
		return coverage.Result{}, err
	}
	if a.store != nil {
		_ = a.store.SaveCoverage(key, result)
	}
	return result, ctx.Err()
}

func (a *appState) stopCoverage() {
	if a.cancelCoverage != nil {
		a.cancelCoverage()
		a.cancelCoverage = nil
	}
	for _, hint := range a.coverageLoading {
		hint.finish()
	}
	a.coverageLoading = nil
}

func (a *appState) ensureCoverage(face fonts.Face) {
	if !face.HasUnicodeCmap() {
		return
	}
	if a.coverageCache == nil {
		a.coverageCache = make(map[string]coverage.Result)
		a.coverageLoading = make(map[string]*loadingHint)
	}
	key := a.coverageCacheKey(face.Entry)
	if _, exists := a.coverageCache[key]; exists || a.coverageLoading[key] != nil {
		return
	}
	a.stopCoverage()
	a.coverageLoading = make(map[string]*loadingHint)
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelCoverage = cancel
	hint := newLoadingHint(a.window)
	a.coverageLoading[key] = hint
	imported := slices.Clone(a.charsets)
	generation := a.detailGeneration
	entry := face.Entry
	go func() {
		select {
		case coverageSlots <- struct{}{}:
			defer func() { <-coverageSlots }()
		case <-ctx.Done():
			return
		}
		result, err := a.readCoverage(ctx, face, key, imported)
		a.window.Update(func() {
			defer cancel()
			hint.finish()
			if ctx.Err() != nil || err != nil || generation != a.detailGeneration || key != a.coverageCacheKey(entry) {
				return
			}
			a.coverageCache[key] = result
			delete(a.coverageLoading, key)
		})
	}()
}

func (a *appState) coverageView(c *ui.Context) {
	if a.selectedRow < 0 || a.selectedRow >= len(a.rows) {
		a.coveragePage = false
		return
	}
	face := a.ensureDetails(a.rows[a.selectedRow].Entry)
	if pending := a.detailPending; pending != nil {
		a.ensureCoverage(pending.face)
		if _, ready := a.coverageCache[a.coverageCacheKey(pending.face.Entry)]; ready || !pending.face.HasUnicodeCmap() {
			a.commitDetails()
			face = a.detailFace
		}
	}
	if face == nil {
		a.coveragePage = false
		return
	}
	if a.detailLoading == nil {
		a.ensureCoverage(*face)
	}
	result, ready := a.cachedCoverage(face.Entry)
	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Row(c).Gap(12).Children(func() {
			if ui.Button(c, a.t("返回浏览", "Back to browser")).Clicked() {
				a.coveragePage = false
			}
			ui.Text(c, a.t("字符集支持", "Character set support")).FontSize(22).Bold()
			if a.detailLoading.show() || a.coverageLoading[a.coverageCacheKey(face.Entry)].show() {
				ui.Text(c, a.t("更新中…", "Updating…")).TextColor(c.Theme().TextMuted)
			}
		})
		ui.Textf(c, a.t("%s · %s · 面 %d", "%s · %s · Face %d"), a.fontName(face.Entry), face.Path, face.Index+1).SingleLine()
		if !face.HasUnicodeCmap() {
			ui.Text(c, a.t("没有可用的 Unicode cmap，无法计算字符集覆盖", "A usable Unicode cmap is required to calculate coverage")).TextColor(c.Theme().TextMuted)
			return
		}
		if !ready {
			return
		}
		ui.Textf(c, a.t("Unicode 映射码位 %d · 字形 %d · Unicode 17.0.0", "%d mapped Unicode code points · %d glyphs · Unicode 17.0.0"), result.Codepoints, face.Glyphs)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, a.t("导入 UTF-8 字表", "Import UTF-8 character set")).Clicked() {
				a.chooseCharset()
			}
			if ui.Button(c, a.t("调整字表顺序", "Reorder character sets")).Disabled(a.coverageLoading[a.coverageCacheKey(face.Entry)] != nil).Clicked() {
				a.charsetDraft = slices.Clone(a.orderedCharsets(result.Charsets))
				a.charsetList.ScrollTo(0, ui.Start)
				a.charsetOrderOpen = true
			}
		})
		if a.charsetMessage != nil {
			ui.Text(c, a.charsetMessage())
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.SearchField(c, &a.coverageQuery).Grow(1).Placeholder(a.t("搜索字表或 Unicode 区块", "Search character sets or Unicode blocks"))
			ui.Checkbox(c, &a.onlyMissing, a.t("仅显示有缺字的项", "Show only sets or blocks with missing characters"))
		})
		ui.SplitPercent(c, &a.coverageSplit, func() {
			a.coverageList(c, a.t("字表", "Character sets"), result.Charsets)
		}, func() {
			a.coverageList(c, a.t("Unicode 区块", "Unicode blocks"), result.Blocks)
		}).Grow(1)
	})
	a.charsetOrderDialog(c, result.Charsets)
}

func (a *appState) orderedCharsets(rows []coverage.Row) []coverage.Row {
	if len(a.charsetOrder) == 0 {
		return rows
	}
	remaining := make(map[string]coverage.Row, len(rows))
	for _, row := range rows {
		remaining[row.ID] = row
	}
	ordered := make([]coverage.Row, 0, len(rows))
	for _, id := range a.charsetOrder {
		if row, ok := remaining[id]; ok {
			ordered = append(ordered, row)
			delete(remaining, id)
		}
	}
	for _, row := range rows {
		if _, ok := remaining[row.ID]; ok {
			ordered = append(ordered, row)
		}
	}
	return ordered
}

func moveCharset(rows []coverage.Row, from, to int) {
	row := rows[from]
	if from < to {
		copy(rows[from:to], rows[from+1:to+1])
	} else {
		copy(rows[to+1:from+1], rows[to:from])
	}
	rows[to] = row
}

func (a *appState) setCharsetOrder(defaults, ordered []coverage.Row) {
	a.charsetFilter = coverageFilter{}
	a.charsetOrder = nil
	if !slices.Equal(defaults, ordered) {
		for _, row := range ordered {
			a.charsetOrder = append(a.charsetOrder, row.ID)
		}
	}
}

func (a *appState) moveVisibleCharset(defaults, visible []coverage.Row, from, to int) {
	moved := slices.Clone(visible)
	moveCharset(moved, from, to)
	if len(visible) == len(defaults) {
		a.setCharsetOrder(defaults, moved)
		return
	}
	ordered := slices.Clone(a.orderedCharsets(defaults))
	position := 0
	for index, row := range ordered {
		if position < len(visible) && row.ID == visible[position].ID {
			ordered[index] = moved[position]
			position++
		}
	}
	a.setCharsetOrder(defaults, ordered)
}

func (a *appState) charsetOrderDialog(c *ui.Context, defaults []coverage.Row) {
	ui.Modal(c, &a.charsetOrderOpen, func() {
		ui.Text(c, a.t("调整字表顺序", "Reorder character sets")).FontSize(18).Bold()
		ui.Text(c, a.t("拖动字表或点击箭头调整顺序。", "Drag a row or use the arrows to move it.")).TextColor(c.Theme().TextMuted)
		a.charsetList.Key = func(index int) any { return a.charsetDraft[index].ID }
		a.charsetList.Reorder = func(rows []int, to int) {
			if rows[0] < to {
				to--
			}
			moveCharset(a.charsetDraft, rows[0], to)
		}
		from, to := -1, -1
		ui.List(c, &a.charsetList, len(a.charsetDraft), func(index int) {
			row := a.charsetDraft[index]
			name := a.charsetName(row.Name, row.EnglishName)
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(3, 4).Children(func() {
				ui.Textf(c, "%d", index+1).Width(24).TextColor(c.Theme().TextMuted)
				ui.Text(c, name).Grow(1).SingleLine().Tooltip(name)
				up := a.t("上移", "Move up")
				down := a.t("下移", "Move down")
				if ui.Button(c, "↑").Label(up + " " + name).Tooltip(up).Disabled(index == 0).Clicked() {
					from, to = index, index-1
				}
				if ui.Button(c, "↓").Label(down + " " + name).Tooltip(down).Disabled(index == len(a.charsetDraft)-1).Clicked() {
					from, to = index, index+1
				}
			})
		}).Width(520).Height(360).PaddingEnd(12)
		if from >= 0 {
			moveCharset(a.charsetDraft, from, to)
			c.AnimationFrame()
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, a.t("恢复默认顺序", "Reset order")).Clicked() {
				a.charsetDraft = slices.Clone(defaults)
				a.charsetList.ScrollTo(0, ui.Start)
				c.AnimationFrame()
			}
			ui.Box(c).Grow(1)
			if ui.Button(c, a.t("取消", "Cancel")).Clicked() {
				a.charsetOrderOpen = false
			}
			if ui.PrimaryButton(c, a.t("保存", "Save")).Clicked() {
				a.setCharsetOrder(defaults, a.charsetDraft)
				a.saveSettings()
				a.charsetOrderOpen = false
			}
		})
	})
}

func (a *appState) charsetName(name, englishName string) string {
	if englishName == "" {
		return name
	}
	return a.t(name, englishName)
}

type coverageFilter struct {
	source          *coverage.Row
	language, query string
	onlyMissing     bool
	rows            []coverage.Row
}

func (a *appState) filterCoverage(rows []coverage.Row) []coverage.Row {
	if len(rows) == 0 {
		return nil
	}
	filter := &a.blockFilter
	if rows[0].ID != "" {
		filter = &a.charsetFilter
	}
	if filter.source == &rows[0] && filter.language == a.language && filter.query == a.coverageQuery && filter.onlyMissing == a.onlyMissing {
		return filter.rows
	}
	*filter = coverageFilter{source: &rows[0], language: a.language, query: a.coverageQuery, onlyMissing: a.onlyMissing}
	if filter == &a.charsetFilter {
		rows = a.orderedCharsets(rows)
	}
	if a.coverageQuery == "" && !a.onlyMissing {
		filter.rows = rows
		return filter.rows
	}
	query := strings.ToLower(a.coverageQuery)
	for _, row := range rows {
		if a.onlyMissing && row.Missing == 0 {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(a.charsetName(row.Name, row.EnglishName)), query) {
			filter.rows = append(filter.rows, row)
		}
	}
	return filter.rows
}

func (a *appState) coverageList(c *ui.Context, title string, rows []coverage.Row) {
	const padding = 8
	filtered := a.filterCoverage(rows)
	ui.Column(c).Fill().Padding(padding).Gap(8).Children(func() {
		ui.Textf(c, "%s (%d)", title, len(filtered)).Bold()
		if len(filtered) == 0 {
			ui.Text(c, a.t("没有符合条件的统计项", "No matching entries")).TextColor(c.Theme().TextMuted)
			return
		}
		var list *ui.ListState
		if filtered[0].ID != "" {
			list = &a.coverageSets
			list.KeepOffset = true
			list.Key = func(index int) any { return filtered[index].ID }
		}
		var motion charsetMotion
		ui.List(c, list, len(filtered), func(index int) {
			a.coverageCard(c, filtered, index, &motion)
		}).Grow(1).MarginEnd(-padding).PaddingEnd(padding)
		a.animateCharsets(c, rows, filtered, &motion)
	})
}

type charsetDrag struct {
	id     string
	height float32
}

type charsetMotion struct {
	source  charsetDrag
	to      int
	dropped bool
}

func (a *appState) animateCharsets(c *ui.Context, defaults, visible []coverage.Row, motion *charsetMotion) {
	if len(visible) < 2 || visible[0].ID == "" {
		return
	}
	from := -1
	if motion.source.id != "" {
		from = slices.IndexFunc(visible, func(row coverage.Row) bool { return row.ID == motion.source.id })
	}
	to, height := motion.to, motion.source.height
	if from >= 0 && !motion.dropped {
		c.Resolve(a.charsetDrop).Cursor(ui.CursorGrabbing).Draw(func(painter *ui.Painter, bounds ui.Rect) {
			if from < to {
				bounds.Y += bounds.H - height
			}
			bounds.Y += 4
			bounds.H = height - 8
			painter.Fill(bounds, ui.RGBA(80, 160, 255, 0.16), 8)
			painter.StrokeDashed(bounds, ui.RGB(55, 143, 245), 8, 2)
		})
	}
	for index, handle := range a.charsetCards {
		card := c.Resolve(handle)
		if !card.Valid() {
			continue
		}
		shift := float32(0)
		if from >= 0 {
			switch {
			case index == from && (!motion.dropped || from != to):
				card.Opacity(0)
			case from < index && index <= to:
				shift = -height
			case to <= index && index < from:
				shift = height
			}
		}
		offset := card.Animate("slide", shift, 160*time.Millisecond)
		if offset != 0 {
			card.Top(offset).IgnoreInput(true)
		}
		if motion.dropped && shift != 0 {
			card.Jump("slide", offset-shift)
		}
	}
	if motion.dropped && from >= 0 && from != to {
		a.moveVisibleCharset(defaults, visible, from, to)
		a.saveSettings()
		c.AnimationFrame()
	}
}

func (a *appState) coverageCard(c *ui.Context, visible []coverage.Row, index int, motion *charsetMotion) {
	row := visible[index]
	theme := c.Theme()
	slot := ui.Column(c).Padding(4, 0)
	showHandle := row.ID != "" && len(visible) > 1
	slot.Children(func() {
		card := ui.Row(c).AlignItems(ui.Center).Gap(9).Padding(8, 10).Radius(8).Border(1, theme.Border).Background(theme.Surface)
		if showHandle && a.detailLoading == nil && len(a.coverageLoading) == 0 {
			card.Drag(charsetDrag{row.ID, slot.Bounds().H}).Cursor(ui.CursorGrab)
			if card.Dragging() {
				card.Cursor(ui.CursorGrabbing).Border(1, theme.Accent)
			} else if card.Hovered() {
				card.Background(theme.SurfaceHover)
			}
			for len(a.charsetCards) <= index {
				a.charsetCards = append(a.charsetCards, ui.Handle{})
			}
			card.Bind(&a.charsetCards[index])
			source, dropped := ui.Drop[charsetDrag](slot)
			if !dropped {
				source, _ = ui.DragOver[charsetDrag](slot)
			}
			if source.id != "" {
				slot.Bind(&a.charsetDrop)
				motion.source, motion.to, motion.dropped = source, index, dropped
			}
		}
		card.Children(func() {
			if showHandle {
				ui.Box(c).Size(10, 18).Shrink(0).Tooltip(a.t("拖动卡片调整字表顺序", "Drag this card to reorder character sets")).Draw(func(painter *ui.Painter, bounds ui.Rect) {
					for dot := range 6 {
						left := bounds.X + float32(dot%2)*5 + 1
						top := bounds.Y + float32(dot/2)*6 + 1.5
						painter.Fill(ui.Rect{X: left, Y: top, W: 3, H: 3}, theme.TextMuted, 1.5)
					}
				})
			}
			a.coverageStats(c, row)
		})
	})
}

func (a *appState) coverageStats(c *ui.Context, row coverage.Row) {
	name := a.charsetName(row.Name, row.EnglishName)
	ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, name).Bold().Grow(1).MinWidth(0).MaxLines(2)
			if !row.Pending {
				ui.Textf(c, "%.2f%%", row.Percent).FontSize(13).SingleLine().Shrink(0)
			}
		})
		if row.Pending {
			ui.Text(c, a.t("待导入 · 可在“字符集支持”页导入字表", "Import this set from the Character set support page")).TextColor(c.Theme().TextMuted)
			return
		}
		bar := ui.Progress(c, row.Percent/100).Height(4).Label(name)
		if row.Missing == 0 {
			bar.TextColor(c.Theme().Success)
		}
		ui.Row(c).Gap(8).Children(func() {
			ui.Textf(c, "%d / %d", row.Covered, row.Total).FontSize(12).Grow(1).SingleLine().TextColor(c.Theme().TextMuted)
			ui.Textf(c, a.t("缺 %d", "%d missing"), row.Missing).FontSize(12).SingleLine().TextColor(c.Theme().TextMuted)
		})
	})
}

func (a *appState) chooseCharset() {
	title := a.t("导入 UTF-8 字表", "Import UTF-8 character set")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.window, Title: title})
		if err != nil {
			a.window.Update(func() { a.charsetMessage = func() string { return a.errorText(err) } })
			return
		}
		if len(paths) == 0 {
			return
		}
		path := paths[0]
		data, err := os.ReadFile(path)
		var definition coverage.Definition
		if err == nil {
			definition, err = coverage.Parse(path, data)
		}
		a.window.Update(func() {
			if err != nil {
				a.charsetMessage = func() string { return fmt.Sprintf("%s: %s", path, a.errorText(err)) }
				return
			}
			a.charsets = append(slices.DeleteFunc(a.charsets, func(item coverage.Definition) bool { return item.Source == path }), definition)
			a.charsetRevision++
			a.saveSettings()
			name, englishName := definition.Name, definition.EnglishName
			count := len([]rune(definition.Members))
			a.charsetMessage = func() string {
				return fmt.Sprintf(a.t("已导入 %s · %d 字", "Imported %s · %d characters"), a.charsetName(name, englishName), count)
			}
		})
	}()
}
