package app

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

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
	return fmt.Sprintf("%s:charsets:v2:%d", coverageKey(face), a.charsetRevision)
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
	face := a.ensureDetails(a.rows[a.selectedRow])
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

func (a *appState) moveCharset(from, to int) {
	row := a.charsetDraft[from]
	a.charsetDraft = slices.Delete(a.charsetDraft, from, from+1)
	a.charsetDraft = slices.Insert(a.charsetDraft, to, row)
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
			a.moveCharset(rows[0], to)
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
			a.moveCharset(from, to)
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
				a.charsetFilter = coverageFilter{}
				a.charsetOrder = nil
				if !slices.Equal(a.charsetDraft, defaults) {
					for _, row := range a.charsetDraft {
						a.charsetOrder = append(a.charsetOrder, row.ID)
					}
				}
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
		ui.List(c, nil, len(filtered), func(index int) { a.coverageRow(c, filtered[index]) }).
			Grow(1).MarginEnd(-padding).PaddingEnd(padding)
	})
}

func (a *appState) coverageRow(c *ui.Context, row coverage.Row) {
	ui.Column(c).Padding(5, 4).Gap(4).Children(func() {
		name := a.charsetName(row.Name, row.EnglishName)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, name).Grow(1).MinWidth(0).SingleLine().Tooltip(name)
			if !row.Pending {
				ui.Textf(c, "%.2f%%", row.Percent).SingleLine().Shrink(0)
			}
		})
		if row.Pending {
			ui.Text(c, a.t("待导入 · 可在“字符集支持”页导入字表", "Import this set from the Character set support page")).TextColor(c.Theme().TextMuted)
			return
		}
		bar := ui.Progress(c, row.Percent/100).Height(3).Label(name)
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
