package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"fontlens/internal/coverage"
	"github.com/egoist/mygo"
)

type settings struct {
	Sources               []string              `json:"sources"`
	SourceNames           map[string]string     `json:"sourceNames,omitempty"`
	Scope                 string                `json:"scope"`
	Open                  []string              `json:"open"`
	Charsets              []coverage.Definition `json:"charsets"`
	CharsetOrder          []string              `json:"charsetOrder,omitempty"`
	CharsetRevision       int64                 `json:"charsetRevision"`
	ThemeMode             int                   `json:"themeMode"`
	Language              string                `json:"language,omitempty"`
	LeftWidth             float32               `json:"leftWidth,omitempty"`
	CenterWidth           float32               `json:"centerWidth,omitempty"`
	CoverageSplit         float32               `json:"coverageSplit,omitempty"`
	TableWidths           map[string]float32    `json:"tableWidths,omitempty"`
	PreviewPreset         string                `json:"previewPreset"`
	ListSample            bool                  `json:"listSample,omitempty"`
	CustomPreviewText     *string               `json:"customPreviewText,omitempty"`
	CustomPreviewOverride *string               `json:"customPreviewOverride,omitempty"`
	PreviewOverrides      map[string]string     `json:"previewOverrides,omitempty"`
}

func settingsPath() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "FontLens", "settings.json")
}

func (a *appState) applyTheme() {
	source := mygo.ThemeSystem
	switch a.themeMode {
	case 1:
		source = mygo.ThemeLight
	case 2:
		source = mygo.ThemeDark
	}
	mygo.Theme.SetSource(source)
}

func (a *appState) loadSettings() {
	data, err := os.ReadFile(settingsPath())
	if err != nil {
		return
	}
	var saved settings
	if json.Unmarshal(data, &saved) == nil {
		a.sources = saved.Sources
		a.sourceNames = saved.SourceNames
		if saved.Scope != "" {
			a.scope = saved.Scope
		}
		if saved.Open != nil {
			a.tree.Open.Clear()
			for _, node := range saved.Open {
				a.tree.Open.Add(node)
			}
		}
		a.charsets = saved.Charsets
		a.charsetOrder = saved.CharsetOrder
		a.charsetRevision = saved.CharsetRevision
		if saved.Language == chinese || saved.Language == english {
			a.language = saved.Language
			a.languageOverride = saved.Language
		}
		a.previewOverrides = saved.PreviewOverrides
		a.listSample = saved.ListSample
		if saved.PreviewPreset != "" {
			a.previewPreset = saved.PreviewPreset
		}
		a.customPreviewText = saved.CustomPreviewOverride
		if a.customPreviewText == nil && saved.CustomPreviewText != nil && *saved.CustomPreviewText != defaultEnglishPreview {
			a.customPreviewText = saved.CustomPreviewText
		}
		if saved.ThemeMode >= 0 && saved.ThemeMode <= 2 {
			a.themeMode = saved.ThemeMode
		}
		legacyLayout := saved.LeftWidth == 208 && saved.CenterWidth == 800 ||
			saved.LeftWidth == float32(208*4.0/3) && (saved.CenterWidth == 874 || saved.CenterWidth == float32(802+1.0/3))
		if !legacyLayout {
			if saved.LeftWidth > 0 {
				a.leftWidth = saved.LeftWidth
			}
			if saved.CenterWidth > 0 {
				a.centerWidth = saved.CenterWidth
			}
		}
		if saved.CoverageSplit > 0 && saved.CoverageSplit < 100 {
			a.coverageSplit = saved.CoverageSplit
		}
		for id, width := range saved.TableWidths {
			if width > 0 {
				if id == "对比" {
					if saved.TableWidths["compare"] > 0 {
						continue
					}
					id = "compare"
				}
				if a.table.Columns.Widths == nil {
					a.table.Columns.Widths = make(map[string]float32)
				}
				a.table.Columns.Widths[id] = width
			}
		}
	}
}

func (a *appState) saveSettings() {
	a.savePreviewAt = time.Time{}
	path := settingsPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	open := make([]string, 0, a.tree.Open.Len())
	for node := range a.tree.Open.All() {
		open = append(open, node)
	}
	slices.Sort(open)
	data, err := json.MarshalIndent(settings{
		Sources: a.sources, SourceNames: a.sourceNames, Scope: a.scope, Open: open, Charsets: a.charsets,
		CharsetOrder: a.charsetOrder, CharsetRevision: a.charsetRevision, ThemeMode: a.themeMode, Language: a.languageOverride,
		LeftWidth: a.leftWidth, CenterWidth: a.centerWidth,
		CoverageSplit: a.coverageSplit,
		TableWidths:   a.table.Columns.Widths,
		PreviewPreset: a.previewPreset, ListSample: a.listSample, CustomPreviewOverride: a.customPreviewText, PreviewOverrides: a.previewOverrides,
	}, "", "  ")
	if err == nil {
		_ = os.WriteFile(path, data, 0600)
	}
}
