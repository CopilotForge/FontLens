package app

import (
	"encoding/json"
	"log"
	"maps"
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
	Charsets              []coverage.Definition `json:"charsets,omitempty"`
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
	path := settingsPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	var saved settings
	if err == nil && json.Unmarshal(data, &saved) == nil {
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
		if len(a.charsets) > 0 && a.charsetRevision == 0 {
			a.charsetRevision = 1
		}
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
	var imported charsetFile
	data, err = os.ReadFile(filepath.Join(filepath.Dir(path), "charsets.json"))
	if err == nil {
		err = json.Unmarshal(data, &imported)
	}
	if err == nil && len(imported.Charsets) > 0 && (len(a.charsets) == 0 || imported.CharsetRevision >= a.charsetRevision) {
		a.charsets = imported.Charsets
		a.charsetRevision = imported.CharsetRevision
		a.storedRevision = imported.CharsetRevision
	} else if len(a.charsets) == 0 {
		if err != nil && (a.charsetRevision > 0 || !os.IsNotExist(err)) {
			log.Printf("load charsets: %v", err)
		}
		a.charsetRevision = 0
	}
}

func (a *appState) saveSettings() {
	a.savePreviewAt = time.Time{}
	path := settingsPath()
	if path == "" {
		return
	}
	open := make([]string, 0, a.tree.Open.Len())
	for node := range a.tree.Open.All() {
		open = append(open, node)
	}
	slices.Sort(open)
	snapshot := settings{
		Sources: slices.Clone(a.sources), SourceNames: maps.Clone(a.sourceNames), Scope: a.scope, Open: open, Charsets: slices.Clone(a.charsets),
		CharsetOrder: slices.Clone(a.charsetOrder), CharsetRevision: a.charsetRevision, ThemeMode: a.themeMode, Language: a.languageOverride,
		LeftWidth: a.leftWidth, CenterWidth: a.centerWidth,
		CoverageSplit: a.coverageSplit,
		TableWidths:   maps.Clone(a.table.Columns.Widths),
		PreviewPreset: a.previewPreset, ListSample: a.listSample, CustomPreviewOverride: a.customPreviewText, PreviewOverrides: maps.Clone(a.previewOverrides),
	}
	if a.settingsQueue == nil {
		a.settingsQueue = make(chan settings, 1)
		a.settingsDone = make(chan struct{})
		go a.writeSettings(path)
	}
	select {
	case <-a.settingsQueue:
	default:
	}
	a.settingsQueue <- snapshot
}

type charsetFile struct {
	Charsets        []coverage.Definition `json:"charsets"`
	CharsetRevision int64                 `json:"charsetRevision"`
}

func (a *appState) writeSettings(path string) {
	defer close(a.settingsDone)
	for snapshot := range a.settingsQueue {
		if len(snapshot.Charsets) > 0 && a.storedRevision != snapshot.CharsetRevision {
			imported := charsetFile{snapshot.Charsets, snapshot.CharsetRevision}
			if err := writeJSON(filepath.Join(filepath.Dir(path), "charsets.json"), imported); err != nil {
				log.Printf("save charsets: %v", err)
				continue
			}
			a.storedRevision = snapshot.CharsetRevision
			if a.store != nil {
				if err := a.store.PruneCoverage(charsetSuffix(snapshot.CharsetRevision)); err != nil {
					log.Printf("prune coverage: %v", err)
				}
			}
		}
		snapshot.Charsets = nil
		if err := writeJSON(path, snapshot); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".fontlens-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	return err
}
