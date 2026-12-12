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
		if ui.Button(c, a.t("导入 UTF-8 字表", "Import UTF-8 character set")).Clicked() {
			a.chooseCharset()
		}
		if a.charsetMessage != nil {
			ui.Text(c, a.charsetMessage())
		}
		ui.SearchField(c, &a.coverageQuery).Placeholder(a.t("搜索字表或 Unicode 区块", "Search character sets or Unicode blocks"))
		ui.SplitPercent(c, &a.coverageSplit, func() {
			a.coverageList(c, a.t("字表", "Character sets"), result.Charsets)
		}, func() {
			a.coverageList(c, a.t("Unicode 区块", "Unicode blocks"), result.Blocks)
		}).Grow(1)
	})
}

func (a *appState) charsetName(name, englishName string) string {
	if englishName == "" {
		return name
	}
	return a.t(name, englishName)
}

func (a *appState) filterCoverage(rows []coverage.Row) []coverage.Row {
	if a.coverageQuery == "" {
		return rows
	}
	query := strings.ToLower(a.coverageQuery)
	filtered := make([]coverage.Row, 0, len(rows))
	for _, row := range rows {
		if strings.Contains(strings.ToLower(a.charsetName(row.Name, row.EnglishName)), query) {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func (a *appState) coverageList(c *ui.Context, title string, rows []coverage.Row) {
	const padding = 8
	filtered := a.filterCoverage(rows)
	ui.Column(c).Fill().Padding(padding).Gap(8).Children(func() {
		ui.Textf(c, "%s (%d)", title, len(filtered)).Bold()
		ui.List(c, nil, len(filtered), func(index int) { a.coverageRow(c, filtered[index]) }).
			Grow(1).MarginEnd(-padding).PaddingEnd(padding)
	})
}

func (a *appState) coverageRow(c *ui.Context, row coverage.Row) {
	ui.Column(c).Padding(8, 4).Gap(2).Children(func() {
		name := a.charsetName(row.Name, row.EnglishName)
		ui.Text(c, name).SingleLine().Tooltip(name)
		if row.Pending {
			ui.Text(c, a.t("待导入 · 可在“字符集支持”页导入字表", "Import this set from the Character set support page")).TextColor(c.Theme().TextMuted)
			return
		}
		ui.Textf(c, a.t("%d / %d · %.2f%% · 缺 %d", "%d / %d · %.2f%% · %d missing"), row.Covered, row.Total, row.Percent, row.Missing).TextColor(c.Theme().TextMuted)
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
