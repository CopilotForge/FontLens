package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fontlens/internal/localize"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *appState) treeChildren(node string) []string {
	var children []string
	switch node {
	case "all":
		children = []string{"system", "custom"}
	case "custom":
		children = a.sources
	default:
		children = a.dirs[node]
	}
	if len(children) == 0 {
		return nil
	}
	return children
}

func (a *appState) sidebar(c *ui.Context) {
	const sidePadding = 12
	ui.Column(c).Fill().Padding(8, sidePadding).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			titleColor := ui.Hex("#000000")
			if c.Theme().Dark {
				titleColor = ui.Hex("#ffffff")
			}
			ui.Text(c, a.t("字体目录", "Font folders")).TextColor(titleColor).Grow(1)
			if ui.Button(c, a.t("添加文件夹", "Add folder")).Clicked() {
				a.chooseFolder()
			}
		})
		for row := 0; row < a.tree.Rows(); row++ {
			if a.tree.Item(row) == a.scope {
				a.treeRow = row
				break
			}
		}
		a.tree.List.Selected = &a.treeRow
		a.tree.Prefix = func(row ui.OutlineRow) {
			ui.Box(c).Width(float32(row.Depth) * 16).Shrink(0)
			arrow := row.Arrow().Size(16, 22)
			if row.Branch {
				arrow.Draw(func(p *ui.Painter, r ui.Rect) {
					x, y := r.X+r.W/2, r.Y+r.H/2
					var path ui.Path
					if row.Open {
						path.MoveTo(x-3, y-1.5).LineTo(x, y+1.5).LineTo(x+3, y-1.5)
					} else {
						path.MoveTo(x-1.5, y-3).LineTo(x+1.5, y).LineTo(x-1.5, y+3)
					}
					p.StrokePath(&path, 1.25, c.Theme().Text)
				})
			}
		}
		trackWidth := ui.ScrollbarStyle{}.Resolve(c.Theme()).TrackWidth
		if ui.Outline(c, &a.tree, []string{"all"}, a.treeChildren, func(node string) {
			label := node
			icon := ""
			isSource := slices.Contains(a.sources, node)
			rowHeight := float32(22)
			switch node {
			case "all":
				label = a.t("全部", "All fonts")
				icon = "\ue8f1"
			case "system":
				label = a.t("系统字体", "System fonts")
				icon = "\ue8d2"
			case "custom":
				label = a.t("自定义文件夹", "Custom folders")
			default:
				label = a.folderName(node)
				if isSource {
					rowHeight = 42
				}
			}
			row := ui.Row(c).Grow(1).MinWidth(0).Height(rowHeight).PaddingEnd(4).Gap(4).AlignItems(ui.Center).Children(func() {
				if icon != "" {
					ui.Text(c, icon).Font("Segoe MDL2 Assets").FontSize(13).Width(16).Shrink(0)
				} else {
					ui.Box(c).Size(16, 16).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
						ink := c.Theme().TextMuted
						if isSource {
							ink = c.Theme().Accent
						}
						if node == a.scope {
							ink = c.Theme().AccentText
						}
						x, y := r.X+1, r.Y+3
						var folder ui.Path
						folder.MoveTo(x, y).LineTo(x+5, y).LineTo(x+7, y+2).LineTo(x+13, y+2).LineTo(x+13, y+10).LineTo(x, y+10).Close()
						if isSource || node == "custom" {
							p.FillPath(&folder, ink)
						} else {
							p.StrokePath(&folder, 1.25, ink)
						}
						if isSource {
							mark := c.Theme().AccentText
							if node == a.scope {
								mark = c.Theme().Accent
							}
							var home ui.Path
							home.MoveTo(x+4, y+6).LineTo(x+6.5, y+4).LineTo(x+9, y+6)
							home.MoveTo(x+4.5, y+6).LineTo(x+4.5, y+8.5).LineTo(x+8.5, y+8.5).LineTo(x+8.5, y+6)
							p.StrokePath(&home, 1, mark)
						} else if a.tree.Open.Has(node) && len(a.treeChildren(node)) > 0 {
							var flap ui.Path
							flap.MoveTo(x+1, y+4).LineTo(x+12, y+4)
							p.StrokePath(&flap, 1, c.Theme().Surface)
						}
					})
				}
				if isSource {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, label).FontSize(13).Bold().SingleLine().Tooltip(label)
						ink := c.Theme().TextMuted
						subtitle := node
						if a.unavailable[node] {
							subtitle = a.t("不可访问 · ", "Unavailable · ") + node
							ink = c.Theme().Danger
						}
						if node == a.scope {
							ink = c.Theme().AccentText
						}
						ui.Text(c, subtitle).FontSize(12).TextColor(ink).SingleLine().Tooltip(node)
					})
				} else {
					ui.Text(c, label).FontSize(12).SingleLine().Grow(1).MinWidth(0).Tooltip(label)
				}
				ui.Textf(c, "%d", a.count(node)).FontSize(12).SingleLine().Shrink(0)
			})
			if node == "custom" {
				row.ContextMenu(func(m *ui.Menu) {
					if m.Item(a.t("添加文件夹…", "Add folder…")).Chosen() {
						a.chooseFolder()
					}
				})
			} else if isSource {
				row.ContextMenu(func(m *ui.Menu) {
					if m.Item(a.t("重命名…", "Rename…")).Chosen() {
						a.renameSource = node
						a.renameName = a.folderName(node)
						a.renameOpen = true
					}
					if m.Item(a.t("移除该文件夹", "Remove folder")).Chosen() {
						a.removeFolder(node)
					}
				})
			}
		}).Grow(1).MarginX(-8).PaddingEnd(trackWidth).Changed() {
			a.scope = a.tree.Item(a.treeRow)
			a.scrollResults = true
			a.rebuild()
			a.saveSettings()
		}
		if a.scanning {
			source := a.t("系统字体", "System fonts")
			if a.scanSource != "" {
				source = a.folderName(a.scanSource)
			}
			ui.Column(c).Gap(4).Children(func() {
				ui.Textf(c, a.t("正在扫描 · 已发现 %d 个字体面", "Scanning · %d faces found"), a.scanCount).FontSize(12)
				ui.Text(c, source).FontSize(12).SingleLine().Tooltip(a.scanSource).TextColor(c.Theme().TextMuted)
				ui.Progress(c, -1).Height(3).Label(source)
			})
			if ui.Button(c, a.t("取消扫描", "Cancel scan")).Clicked() {
				a.cancelScan()
			}
		}
		if len(a.errors) > 0 && ui.Button(c, fmt.Sprintf(a.t("读取错误 (%d)", "Read errors (%d)"), len(a.errors))).Clicked() {
			a.showErrors = !a.showErrors
		}
		if a.showErrors && len(a.errors) > 0 {
			ui.List(c, nil, len(a.errors), func(index int) {
				ui.Text(c, a.errorText(a.errors[index])).FontSize(12).Padding(4, 0)
			}).Height(160).MarginEnd(-sidePadding).PaddingEnd(sidePadding)
		}
		ui.Row(c).Gap(6).Children(func() {
			refresh := a.t("刷新", "Refresh")
			if ui.Button(c, "\ue72c").Font("Segoe MDL2 Assets").Size(34, 32).Padding(0).Label(refresh).Tooltip(refresh).Clicked() {
				a.refresh()
			}
			cache := a.t("管理缓存", "Manage cache")
			if ui.Button(c, "\ue713").Font("Segoe MDL2 Assets").Size(30, 32).Padding(0).Label(cache).Tooltip(cache).Disabled(a.store == nil).Clicked() {
				a.cacheSize, a.cacheError = a.store.Size()
				a.cacheOpen = true
			}
			themes := []string{a.t("跟随系统", "System"), a.t("浅色", "Light"), a.t("深色", "Dark")}
			label := a.t("主题：", "Theme: ") + themes[a.themeMode]
			if ui.Button(c, themes[a.themeMode]).Grow(1).Height(32).Padding(0, 6).Label(label).Tooltip(a.t("切换主题", "Change theme")).Clicked() {
				a.themeMode = (a.themeMode + 1) % len(themes)
				a.applyTheme()
				a.saveSettings()
			}
			ui.Button(c, a.t("English", "中文")).Height(32).Padding(0, 8).Tooltip(a.t("切换到英文", "Switch to Chinese")).OnClick(a.toggleLanguage)
		})
	})
}

func (a *appState) cacheDialog(c *ui.Context) {
	ui.Modal(c, &a.cacheOpen, func() {
		ui.Text(c, a.t("管理缓存", "Manage cache")).FontSize(18).Bold()
		ui.Textf(c, a.t("字体索引和覆盖统计占用 %.2f MiB", "Font index and coverage cache use %.2f MiB"), float64(a.cacheSize)/(1<<20))
		ui.Text(c, a.t("清理后会在下次扫描和查看字体时重建缓存。字体、设置和导入的字表均保留。", "FontLens rebuilds the cache on the next scan and as you view fonts. Fonts, settings and imported character sets are preserved.")).Width(360)
		if a.cacheError != nil {
			ui.Text(c, a.errorText(a.cacheError)).Width(360).TextColor(c.Theme().Danger)
		} else if a.scanning {
			ui.Text(c, a.t("扫描完成后可以清理缓存。", "Wait for the scan to finish before clearing the cache."))
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, a.t("关闭", "Close")).Clicked() {
				a.cacheOpen = false
			}
			if ui.Button(c, a.t("清理缓存", "Clear cache")).Disabled(a.scanning || a.cacheClearing).Clicked() {
				a.cacheClearing = true
				go func() {
					err := a.store.Clear()
					size, statErr := a.store.Size()
					a.window.Update(func() {
						a.cacheClearing = false
						a.cacheSize, a.cacheError = size, err
						if err == nil {
							a.cacheError = statErr
						}
					})
				}()
			}
		})
	})
}

func (a *appState) folderName(path string) string {
	if name := a.sourceNames[path]; name != "" {
		return name
	}
	name := filepath.Base(path)
	if name == string(filepath.Separator) {
		return path
	}
	return name
}

func (a *appState) renameFolderDialog(c *ui.Context) {
	ui.Modal(c, &a.renameOpen, func() {
		ui.Text(c, a.t("重命名根文件夹", "Rename root folder")).FontSize(18).Bold()
		ui.Text(c, a.renameSource).TextColor(c.Theme().TextMuted).SingleLine().Tooltip(a.renameSource)
		input := ui.TextInput(c, &a.renameName).Placeholder(a.t("文件夹显示名称", "Folder display name")).Width(360).AutoFocus()
		name := strings.TrimSpace(a.renameName)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, a.t("取消", "Cancel")).Clicked() {
				a.renameOpen = false
			}
			if ui.PrimaryButton(c, a.t("保存", "Save")).Disabled(name == "").Clicked() || (input.Submitted() && name != "") {
				if a.sourceNames == nil {
					a.sourceNames = make(map[string]string)
				}
				a.sourceNames[a.renameSource] = name
				a.saveSettings()
				a.renameOpen = false
			}
		})
	})
}

func (a *appState) removeFolder(path string) {
	a.sources = slices.DeleteFunc(a.sources, func(source string) bool { return source == path })
	delete(a.sourceNames, path)
	a.scope = "custom"
	a.browserReset = true
	a.rebuild()
	a.saveSettings()
	a.refresh()
}

func (a *appState) chooseFolder() {
	title := a.t("添加字体文件夹", "Add font folder")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.window, Title: title, Directory: true})
		a.window.Update(func() {
			if err != nil {
				a.errors = append(a.errors, err)
				return
			}
			for _, path := range paths {
				a.addFolder(path)
			}
		})
	}()
}

func (a *appState) addFolder(input string) {
	path := strings.TrimSpace(input)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		a.errors = append(a.errors, localize.Errorf("文件夹不可访问: %s", "Folder unavailable: %s", path))
		return
	}
	path, _ = filepath.Abs(path)
	if slices.Contains(a.sources, path) {
		return
	}
	a.sources = append(a.sources, path)
	a.browserReset = true
	a.saveSettings()
	a.refresh()
}
