package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fontlens/internal/coverage"
	"fontlens/internal/fonts"
	"fontlens/internal/localize"
	"github.com/egoist/mygo/ui"
)

type detailResult struct{ face fonts.Face }

var detailSlots = make(chan struct{}, 1)

func (a *appState) detailsMatch(value string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(a.detailsQuery))
}

func (a *appState) initAxes(face fonts.Face) {
	if len(face.Axes) == 0 {
		return
	}
	if a.axisValues == nil {
		a.axisValues = make(map[string]map[string]float64)
	}
	if a.axisValues[face.ID()] == nil {
		values := make(map[string]float64)
		for _, axis := range face.Axes {
			values[axis.Tag] = float64(axis.Default)
		}
		a.axisValues[face.ID()] = values
	}
}

func (a *appState) releaseDetails() {
	if a.detailKey == "" {
		return
	}
	a.detailGeneration++
	if a.cancelDetails != nil {
		a.cancelDetails()
	}
	a.stopCoverage()
	a.detailLoading.finish()
	a.detailLoading = nil
	a.detailKey, a.detailError = "", nil
	a.detailFace = nil
	a.detailPending = nil
	a.coverageCache, a.coverageLoading = nil, nil
	a.closeRawTable()
}

func (a *appState) ensureDetails(entry fonts.Entry) *fonts.Face {
	key := coverageKey(entry)
	if a.detailKey == key {
		return a.detailFace
	}
	a.detailGeneration++
	if a.cancelDetails != nil {
		a.cancelDetails()
	}
	a.stopCoverage()
	a.detailPending = nil
	a.detailLoading.finish()
	a.detailLoading = newLoadingHint(a.window)
	a.detailError = nil
	a.closeRawTable()
	a.detailKey = key
	generation := a.detailGeneration
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelDetails = cancel
	go func() {
		select {
		case detailSlots <- struct{}{}:
			defer func() { <-detailSlots }()
		case <-ctx.Done():
			return
		}
		face, err := fonts.ReadFaceContext(ctx, entry.Path, entry.Index)
		if ctx.Err() != nil {
			return
		}
		a.window.Update(func() {
			defer cancel()
			if ctx.Err() != nil || generation != a.detailGeneration || key != a.detailKey {
				return
			}
			if err != nil {
				a.detailFace = nil
				a.detailError = localize.Errorf("字体详情读取失败: %v", "Could not read font details: %v", err)
			} else if coverageKey(face.Entry) != key {
				a.detailFace = nil
				a.detailError = fonts.ErrFontChanged
			} else {
				a.detailPending = &detailResult{face: face}
				return
			}
			a.detailLoading.finish()
			a.detailLoading = nil
		})
	}()
	return a.detailFace
}

func (a *appState) commitDetails() {
	result := a.detailPending
	a.detailFace = &result.face
	a.detailPending = nil
	a.detailLoading.finish()
	a.detailLoading = nil
	for _, hint := range a.coverageLoading {
		hint.finish()
	}
	key := a.coverageCacheKey(result.face.Entry)
	if cached, ready := a.coverageCache[key]; ready {
		a.coverageCache = map[string]coverage.Result{key: cached}
	} else {
		a.coverageCache = nil
	}
	a.coverageLoading = nil
}

func (a *appState) details(c *ui.Context, width float32) {
	const padding = 16
	previewWidth := max(1, int(width-2*padding))
	ui.Column(c).Fill().Padding(padding).Gap(12).Children(func() {
		if a.selectedRow < 0 || a.selectedRow >= len(a.rows) {
			a.releaseDetails()
			ui.Text(c, a.t("字体详细信息", "Font details")).FontSize(18).Bold()
			ui.Text(c, a.t("选择一款字体，查看字样、属性和字符集覆盖。", "Select a font to see its sample, properties, and character coverage.")).TextColor(c.Theme().TextMuted)
			ui.Text(c, a.t("勾选 2–4 款字体，点击“对比”查看同一文案的效果。", "Select 2–4 checkboxes and click Compare to view the same text side by side.")).TextColor(c.Theme().TextMuted)
			return
		}
		face := a.ensureDetails(a.rows[a.selectedRow].Entry)
		if pending := a.detailPending; pending != nil {
			a.initAxes(pending.face)
			a.ensureCoverage(pending.face)
			_, coverageReady := a.coverageCache[a.coverageCacheKey(pending.face.Entry)]
			key := a.syncPreview(c, pending.face.Entry, a.previewText, a.previewSize, previewWidth, 0)
			// Publish details, preview and coverage together, including render errors.
			if (coverageReady || !pending.face.HasUnicodeCmap()) && (a.previewCache(key).bitmap(key) != nil || a.previewErrors[key] != nil) {
				a.commitDetails()
				face = a.detailFace
			}
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.t("字体详细信息", "Font details")).FontSize(18).Bold().Grow(1)
			if a.detailLoading.show() {
				ui.Text(c, a.t("加载中…", "Loading…")).FontSize(12).TextColor(c.Theme().TextMuted)
			}
		})
		if face == nil {
			if a.detailError != nil {
				ui.Text(c, a.errorText(a.detailError)).TextColor(c.Theme().TextMuted)
			}
			return
		}
		a.initAxes(*face)
		if a.detailLoading == nil {
			a.ensureCoverage(*face)
		}
		result, ready := a.cachedCoverage(face.Entry)
		defaults := result.Blocks
		if a.coverageMode == 0 {
			defaults = result.Charsets
		}
		rows := a.filterCoverage(defaults)
		a.detailList.KeepOffset = true
		a.detailList.Key = func(index int) any {
			if index == len(rows)+1 {
				return -1
			}
			if index > 0 && rows[index-1].ID != "" {
				return rows[index-1].ID
			}
			return index
		}
		var motion charsetMotion
		ui.List(c, &a.detailList, len(rows)+2, func(index int) {
			switch index {
			case 0:
				a.detailSummary(c, face, previewWidth, ready, len(rows) == 0)
			case len(rows) + 1:
				a.detailMetadata(c, face)
			default:
				a.coverageCard(c, rows, index-1, &motion)
			}
		}).Grow(1).MarginEnd(-padding).PaddingEnd(padding).Disabled(a.detailLoading != nil).DimDisabled(false)
		a.animateCharsets(c, defaults, rows, &motion)
	})
}

func (a *appState) detailSummary(c *ui.Context, face *fonts.Face, previewWidth int, coverageReady, empty bool) {
	ui.Column(c).Gap(9).Children(func() {
		ui.Text(c, a.fontName(face.Entry)).FontSize(24).Bold()
		ui.Textf(c, a.t("家族名: %s", "Family Name: %s"), face.Family)
		ui.Column(c).Children(func() {
			a.syncPreview(c, face.Entry, a.previewText, a.previewSize, previewWidth, 0)
			a.previewView(c, face.Entry, a.previewSize, previewWidth, 0)
		})
		format := face.Format
		if face.Subfamily != "" {
			format = face.Subfamily + " · " + format
		}
		ui.Textf(c, a.t("%s · 面 %d / %d", "%s · Face %d / %d"), format, face.Index+1, face.Count)
		ui.Textf(c, a.t("字形数: %d · Unicode 映射码位: %d", "Glyphs: %d · Mapped Unicode code points: %d"), face.Glyphs, face.Characters.Count())
		ui.Collapsible(c, a.t("文件信息", "File information"), &a.fileInfoOpen, func() {
			ui.Text(c, face.Path)
			ui.Textf(c, a.t("文件大小 %d 字节 · 文件修改 %s", "%d bytes · Modified %s"), face.Size, time.Unix(0, face.Modified).Local().Format("2006-01-02 15:04:05"))
			ui.Textf(c, "PostScript: %s", face.PostScript)
			cmap := face.Cmap
			if cmap == "" {
				cmap = a.t("未提供", "Unavailable")
			}
			ui.Textf(c, a.t("采用 cmap: %s", "Selected cmap: %s"), cmap)
		})
		ui.Divider(c)
		if len(face.Axes) > 0 {
			ui.Text(c, a.t("可变字体轴", "Variable font axes")).Bold()
			if len(face.Instances) > 0 {
				if a.selectedInstance == nil {
					a.selectedInstance = make(map[string]string)
				}
				selected := a.selectedInstance[face.ID()]
				if selected == "" {
					selected = a.t("选择命名实例", "Choose a named instance")
				}
				names := make([]string, 0, len(face.Instances))
				for _, instance := range face.Instances {
					names = append(names, instance.Name)
				}
				if ui.Select(c, &selected, names).Changed() {
					a.selectedInstance[face.ID()] = selected
					for _, instance := range face.Instances {
						if instance.Name == selected {
							for tag, value := range instance.Coordinates {
								a.axisValues[face.ID()][tag] = float64(value)
							}
							break
						}
					}
					c.AnimationFrame()
				}
			}
			for _, axis := range face.Axes {
				name := axis.Name
				if name == "" {
					name = axis.Tag
				}
				ui.Textf(c, "%s (%s) · %.1f–%.1f", name, axis.Tag, axis.Minimum, axis.Maximum)
				value := a.axisValues[face.ID()][axis.Tag]
				ui.Row(c).Gap(8).Children(func() {
					sliderChanged := ui.Slider(c, &value, float64(axis.Minimum), float64(axis.Maximum)).Grow(1).Label(name).Changed()
					inputChanged := ui.NumberInput(c, &value, float64(axis.Minimum), float64(axis.Maximum), 1).Width(132).Label(name).Changed()
					if sliderChanged || inputChanged {
						a.axisValues[face.ID()][axis.Tag] = value
						delete(a.selectedInstance, face.ID())
						c.AnimationFrame()
					}
				})
			}
			if ui.Button(c, a.t("恢复默认轴值", "Reset axes")).Clicked() {
				for _, axis := range face.Axes {
					a.axisValues[face.ID()][axis.Tag] = float64(axis.Default)
				}
				delete(a.selectedInstance, face.ID())
				c.AnimationFrame()
			}
			ui.Divider(c)
		}
		header := ui.Row
		if a.language == english && previewWidth < 340 {
			header = ui.Column
		}
		header(c).Gap(8).Children(func() {
			ui.Text(c, a.t("字符集覆盖", "Character set coverage")).Bold().Grow(1)
			if a.coverageLoading[a.coverageCacheKey(face.Entry)].show() {
				ui.Text(c, a.t("更新中…", "Updating…")).TextColor(c.Theme().TextMuted)
			}
			if ui.Button(c, a.t("字符集支持", "Character set support")).Clicked() {
				a.coveragePage = true
			}
		})
		if !face.HasUnicodeCmap() {
			ui.Text(c, a.t("没有可用的 Unicode cmap", "No usable Unicode cmap")).TextColor(c.Theme().TextMuted)
		} else if coverageReady {
			labels := []string{a.t("字表", "Character sets"), a.t("Unicode 区块", "Unicode blocks")}
			if ui.Button(c, labels[a.coverageMode]).Clicked() {
				a.coverageMode = (a.coverageMode + 1) % 2
				c.AnimationFrame()
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.SearchField(c, &a.coverageQuery).Grow(1).Placeholder(a.t("搜索统计项", "Search coverage")).Changed() {
					c.AnimationFrame()
				}
				if ui.Checkbox(c, &a.onlyMissing, a.t("仅看缺字", "Missing only")).Changed() {
					c.AnimationFrame()
				}
			})
			if empty {
				ui.Text(c, a.t("没有符合条件的统计项", "No matching entries")).TextColor(c.Theme().TextMuted)
			}
		} else if a.coverageLoading[a.coverageCacheKey(face.Entry)].show() {
			ui.Text(c, a.t("正在计算覆盖统计…", "Calculating coverage…"))
		}
	})
}

func (a *appState) detailMetadata(c *ui.Context, face *fonts.Face) {
	ui.Column(c).Gap(12).Children(func() {
		ui.Divider(c)
		ui.SearchField(c, &a.detailsQuery).Placeholder(a.t("搜索名称记录、属性或表", "Search name records, properties, or tables"))
		ui.Text(c, a.t("字体属性", "Font properties")).Bold()
		group := ""
		for _, property := range face.Properties {
			line := fmt.Sprintf("%s: %s", property.Name.For(a.language == chinese), property.Value.For(a.language == chinese))
			if !a.detailsMatch(property.Group + " " + line) {
				continue
			}
			if property.Group != group {
				group = property.Group
				ui.Text(c, group).Bold()
			}
			ui.Text(c, line)
		}
		ui.Divider(c)
		ui.Text(c, a.t("名称记录", "Name records")).Bold()
		for _, name := range face.Names {
			language := fmt.Sprintf("%04X", name.Language)
			if name.LanguageTag != "" {
				language += " " + name.LanguageTag
			}
			value := name.Value
			if name.DecodeError != nil {
				value = a.errorText(name.DecodeError)
			} else if value == "" {
				value = a.t("（空字符串）", "(empty string)")
			}
			line := fmt.Sprintf("ID %d · %d/%d/%s: %s", name.ID, name.Platform, name.Encoding, language, value)
			if a.detailsMatch(line) {
				ui.Text(c, line)
			}
		}
		ui.Divider(c)
		ui.Text(c, a.t("表目录", "Table directory")).Bold()
		offsetLabel := a.t("文件偏移", "File offset")
		if face.Format == "WOFF" || face.Format == "WOFF2" {
			offsetLabel = a.t("解包后偏移", "Unpacked offset")
		}
		for _, table := range face.Tables {
			label := fmt.Sprintf(a.t("%s · %d 字节 · %s 0x%X · 目录校验和 0x%08X", "%s · %d bytes · %s 0x%X · Directory checksum 0x%08X"), table.Tag, table.Size, offsetLabel, table.Offset, table.Checksum)
			if a.detailsMatch(label) && ui.Button(c, label).Clicked() {
				a.openRawTable(face.Entry, table)
			}
		}
	})
}
