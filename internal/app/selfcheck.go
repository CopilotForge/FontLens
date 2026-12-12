package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode"

	"fontlens/internal/codepoints"
	"fontlens/internal/coverage"
	"fontlens/internal/fonts"
	"fontlens/internal/preview"
	"fontlens/internal/store"
	"github.com/egoist/mygo/ui"
)

func selfCheck(fontPath, sample string) error {
	if err := checkScopeCounts(); err != nil {
		return err
	}
	if err := checkNameSorting(); err != nil {
		return err
	}
	if err := checkFontDeduplication(); err != nil {
		return err
	}
	if err := checkBrowserMetadata(); err != nil {
		return err
	}
	if err := checkPreviewCache(); err != nil {
		return err
	}
	if err := checkLanguageDefaults(); err != nil {
		return err
	}
	for _, preset := range preview.Presets {
		if strings.ContainsAny(preset.Text, "\r\n") {
			return fmt.Errorf("preview preset %s contains a line break", preset.Label)
		}
	}
	imported, err := coverage.Parse("sample.txt", []byte("---\nname: 示例\ncount: 2\n---\n字\n字\n镜\n"))
	if err != nil || imported.Name != "示例" || len([]rune(imported.Members)) != 2 {
		return fmt.Errorf("charset import check failed: %v", err)
	}
	if _, err := coverage.Parse("invalid.txt", []byte("---\ncount: 3\n---\n字\n镜\n")); err == nil {
		return fmt.Errorf("charset count validation failed")
	}
	if unicode.Version != "17.0.0" {
		return fmt.Errorf("Unicode version: %s", unicode.Version)
	}
	result := coverage.Analyze(nil)
	contextResult, err := coverage.AnalyzeWithContext(context.Background(), nil, []coverage.Definition{imported})
	if err != nil || !reflect.DeepEqual(contextResult, coverage.AnalyzeWith(nil, []coverage.Definition{imported})) {
		return fmt.Errorf("context coverage result mismatch: %v", err)
	}
	if _, err := coverage.AnalyzeWithContext(&cancelCheckContext{Context: context.Background(), checks: 3}, nil, nil); !errors.Is(err, context.Canceled) {
		return fmt.Errorf("in-progress coverage cancellation: %v", err)
	}
	expectedTotals := []int{6763, 20923, 13706, 27584, 27780, 97908, 8105, 3500, 3000, 1605, 5033, 6879, 11209, 8224, 11172}
	if len(result.Charsets) != len(expectedTotals) {
		return fmt.Errorf("builtin charset count mismatch")
	}
	if result.Charsets[2].ID != "big5" {
		return fmt.Errorf("Big5 must be third in the default charset order")
	}
	ordered := appState{charsetOrder: []string{"big5", "removed", "big5", "file:sample.txt", "gbk"}}
	ordered.charsetDraft = ordered.orderedCharsets(contextResult.Charsets)
	moveCharset(ordered.charsetDraft, 1, 0)
	if len(ordered.charsetDraft) != len(contextResult.Charsets) || ordered.charsetDraft[0].ID != "file:sample.txt" ||
		ordered.charsetDraft[1].ID != "big5" || ordered.charsetDraft[2].ID != "gbk" || ordered.charsetDraft[3].ID != "gb2312" ||
		contextResult.Charsets[0].ID != "gb2312" {
		return fmt.Errorf("custom charset order mismatch")
	}
	cards := appState{coverageQuery: "gb"}
	visible := cards.filterCoverage(result.Charsets)
	if len(visible) < 3 || visible[2].ID == "big5" {
		return fmt.Errorf("filtered charset list mismatch")
	}
	cards.moveVisibleCharset(result.Charsets, visible, 0, 2)
	if cards.filterCoverage(result.Charsets)[2].ID != "gb2312" || cards.charsetOrder[2] != "big5" || result.Charsets[0].ID != "gb2312" {
		return fmt.Errorf("dragging filtered charsets changed hidden rows or defaults")
	}
	cards.moveVisibleCharset(result.Charsets, cards.filterCoverage(result.Charsets), 2, 0)
	if len(cards.charsetOrder) != 0 {
		return fmt.Errorf("dragging back did not restore the default charset order")
	}
	for i, total := range expectedTotals {
		row := result.Charsets[i]
		if row.Pending || row.Total != total || row.Covered != 0 || row.Missing != total || row.Percent != 0 {
			return fmt.Errorf("charset denominator mismatch: %s", row.Name)
		}
	}
	allCharacters := codepoints.Set{{First: 0, Last: unicode.MaxRune}}
	for _, row := range coverage.Builtin(allCharacters) {
		if row.Covered != row.Total || row.Missing != 0 || row.Percent != 100 {
			return fmt.Errorf("full charset coverage mismatch: %s", row.Name)
		}
	}
	// A supplementary-plane character must contribute to coverage as one codepoint.
	for _, row := range coverage.Builtin(codepoints.New([]rune{'\U00020000'})) {
		want := 0
		if strings.HasPrefix(row.Name, "GB18030-2022 级别 3") {
			want = 1
		}
		if row.Covered != want {
			return fmt.Errorf("supplementary charset coverage mismatch: %s", row.Name)
		}
	}
	foundBlock := false
	for _, row := range result.Blocks {
		if row.Name == "CJK Unified Ideographs" {
			foundBlock = row.Total == 20992
			break
		}
	}
	if !foundBlock {
		return fmt.Errorf("Unicode block denominator mismatch")
	}
	if fontPath != "" {
		return checkFont(fontPath, sample)
	}
	systemFaces := 0
	if err := fonts.SystemFaces(context.Background(), func(string, int) { systemFaces++ }, func(error) {}); err != nil {
		return fmt.Errorf("DirectWrite system enumeration: %w", err)
	}
	if systemFaces == 0 {
		return fmt.Errorf("DirectWrite returned no local system fonts")
	}
	for _, root := range systemSources() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if ext != ".ttf" && ext != ".otf" && ext != ".ttc" {
				continue
			}
			path := filepath.Join(root, entry.Name())
			faces, err := fonts.Read(path)
			if err == nil && len(faces) > 0 && faces[0].FullName != "" {
				return checkFont(path, sample)
			}
		}
	}
	return fmt.Errorf("no readable system font")
}

type cancelCheckContext struct {
	context.Context
	checks int
}

func (c *cancelCheckContext) Err() error {
	if c.checks == 0 {
		return context.Canceled
	}
	c.checks--
	return nil
}

func checkLanguageDefaults() error {
	for _, test := range []struct {
		preferred []string
		language  string
		sample    string
	}{
		{[]string{"zh-Hans-CN"}, chinese, "字体预览 FontLens 123"},
		{[]string{"zh-TW"}, chinese, "字体预览 FontLens 123"},
		{[]string{"en-US", "zh-CN"}, english, defaultEnglishPreview},
		{[]string{"ja-JP", "zh-CN"}, english, defaultEnglishPreview},
		{nil, english, defaultEnglishPreview},
	} {
		a := appState{language: defaultLanguage(test.preferred)}
		a.selectPreviewPreset(customPreviewPreset)
		if a.language != test.language || a.previewText != test.sample {
			return fmt.Errorf("language defaults for %v: %s, %q", test.preferred, a.language, a.previewText)
		}
	}
	a := appState{language: chinese, customPreviewText: new(""), previewOverrides: map[string]string{"English": "Edited preset"}}
	a.selectPreviewPreset(customPreviewPreset)
	a.language = english
	a.selectPreviewPreset(a.previewPreset)
	if a.previewText != "" {
		return fmt.Errorf("language switch overwrote the empty custom preview")
	}
	a.selectPreviewPreset("English")
	a.language = chinese
	a.selectPreviewPreset(a.previewPreset)
	if a.previewText != "Edited preset" {
		return fmt.Errorf("language switch changed the edited preset")
	}
	return nil
}

func checkScopeCounts() error {
	root := filepath.Join(os.TempDir(), "fontlens-scope-check")
	child := filepath.Join(root, "nested")
	collection := filepath.Join(strings.ToUpper(child), "faces.ttc")
	app := appState{
		sources: []string{root, child},
		faces: []fonts.Entry{
			{Path: collection, Index: 0, FullName: "Font Regular"},
			{Path: collection, Index: 1, FullName: "Font Bold"},
			{Path: filepath.Join(root, "single.ttf"), FullName: " font regular "},
			{Path: filepath.Join(os.TempDir(), "outside.ttf"), FullName: "Font Italic"},
		},
	}
	app.systemIDs = map[string]bool{app.faces[0].ID(): true, app.faces[1].ID(): true}
	app.recount()
	for _, check := range []struct {
		scope string
		want  int
	}{{"all", 3}, {"system", 2}, {"custom", 2}, {root, 2}, {child, 2}} {
		app.scope = check.scope
		app.rebuild()
		if count := app.count(check.scope); count != check.want || len(app.rows) != check.want {
			return fmt.Errorf("scope %q: sidebar has %d, list has %d, want %d", check.scope, count, len(app.rows), check.want)
		}
	}
	return nil
}

func checkNameSorting() error {
	weights := appState{scope: "all", sortMode: 1, faces: []fonts.Entry{
		{Path: "w10.ttf", FullName: "Example W10", ListName: "Example"},
		{Path: "w2.ttf", FullName: "Example W2", ListName: "Example"},
	}}
	weights.rebuild()
	if weights.rows[0].FullName != "Example W2" {
		return fmt.Errorf("family weights are not in natural order")
	}
	weights.faces = append(weights.faces, fonts.Entry{Path: "w1.ttf", FullName: "Example W1", ListName: "Example"})
	weights.query = "w1"
	weights.rebuild()
	if len(weights.rows) != 2 || weights.rows[0].FullName != "Example W1" {
		return fmt.Errorf("new weight missing from filtered order")
	}
	weights.query = ""
	weights.sortMode = 0
	weights.rebuild()
	if weights.rows[0].FullName != "Example W10" {
		return fmt.Errorf("original font order was not restored")
	}
	for _, names := range [][2]string{{"Font 10", "font 2"}, {"字体 10", "字体 2"}, {"École 10", "école 2"}, {"Font 2", "font 02"}} {
		app := appState{scope: "all", faces: []fonts.Entry{
			{Path: "b.ttf", FullName: names[0]},
			{Path: "a.ttf", FullName: names[1]},
		}}
		app.sortMode = 1
		app.rebuild()
		if app.rows[0].FullName != names[1] {
			return fmt.Errorf("natural name ascending sort failed: %v", names)
		}
		app.sortMode = 2
		app.rebuild()
		if app.rows[0].FullName != names[0] {
			return fmt.Errorf("natural name descending sort failed: %v", names)
		}
	}
	app := appState{scope: "all", faces: []fonts.Entry{
		{Path: "a.ttf", FullName: "First Font", Family: "First Family", ListName: "字族 10"},
		{Path: "b.ttf", FullName: "Second Font", Family: "Second Family", ListName: "字族 2"},
	}}
	for _, check := range []struct {
		mode int
		want string
	}{{1, "字族 2"}, {2, "字族 10"}} {
		app.sortMode = check.mode
		app.rebuild()
		if len(app.rows) != 2 || app.rows[0].DisplayName() != check.want {
			return fmt.Errorf("localized name sort failed in mode %d", check.mode)
		}
	}
	for _, check := range []struct {
		entry fonts.Entry
		want  string
	}{
		{fonts.Entry{ListName: "字族", FullName: "Full Font"}, "字族"},
		{fonts.Entry{ListName: "English Family", FullName: "Full Font"}, "English Family"},
		{fonts.Entry{Path: "fallback.ttf", FullName: "Full Font"}, "Full Font"},
		{fonts.Entry{Path: filepath.Join("fonts", "fallback.ttf")}, "fallback.ttf"},
	} {
		if got := check.entry.DisplayName(); got != check.want {
			return fmt.Errorf("display name = %q, want %q", got, check.want)
		}
	}
	return nil
}

func checkFontDeduplication() error {
	root := filepath.Join(os.TempDir(), "fontlens-dedup-check")
	app := appState{scope: "all", faces: []fonts.Entry{
		{Path: filepath.Join(root, "original.ttf"), Format: "TTF", FullName: "Font Regular", ListName: "字族"},
		{Path: filepath.Join(root, "copies", "copy.woff2"), Format: "WOFF2", FullName: " font regular "},
		{Path: filepath.Join(root, "collection.ttc"), Index: 1, Format: "TTC", FullName: "Font Bold", ListName: "字族"},
		{Path: filepath.Join(root, "unnamed-a.ttf")},
		{Path: filepath.Join(root, "unnamed-b.ttf")},
	}}
	app.selectedID = app.faces[0].ID()
	for _, mode := range []int{0, 1, 2} {
		app.sortMode = mode
		app.rebuild()
		if len(app.rows) != 4 || app.selectedRow < 0 || app.rows[app.selectedRow].ID() != app.faces[0].ID() {
			return fmt.Errorf("font deduplication or selection failed in sort mode %d", mode)
		}
	}
	app.format = "WOFF2"
	app.query = "regular"
	app.rebuild()
	if len(app.rows) != 1 || app.rows[0].ID() != app.faces[1].ID() {
		return fmt.Errorf("font deduplication format filter failed")
	}
	app.format = ""
	app.query = "COPY.WOFF2"
	app.rebuild()
	if len(app.rows) != 1 || app.rows[0].ID() != app.faces[1].ID() {
		return fmt.Errorf("font deduplication filename filter failed")
	}
	app.query = "regular"
	app.scope = filepath.Join(root, "copies")
	app.rebuild()
	if len(app.rows) != 1 || app.rows[0].ID() != app.faces[1].ID() {
		return fmt.Errorf("font deduplication directory filter failed")
	}
	return nil
}

func checkBrowserMetadata() error {
	app := appState{scope: "all", sortMode: 1, faces: []fonts.Entry{
		{Path: filepath.Join("fonts-directory", "FirstFile.ttf"), FullName: "Font 10", Family: "Main Family", FamilyNames: []string{"Main Family", "本地家族", "Alternate Family"}},
		{Path: "second.ttf", FullName: "Font 2"},
	}}
	app.query = "fonts-directory"
	app.rebuild()
	if len(app.rows) != 0 {
		return fmt.Errorf("font filename search matched a parent directory")
	}
	app.query = ""
	app.rebuild()
	app.faces[0].FullName = "Font 1"
	app.selectedID = app.faces[0].ID()
	app.rebuild()
	if app.rows[0].FullName != "Font 1" || app.selectedRow != 0 {
		return fmt.Errorf("changed browser metadata was not refreshed")
	}
	slices.Reverse(app.faces)
	for _, query := range []string{"FONT 1", "MAIN FAMILY", "本地家族", "ALTERNATE", "firstfile", "FIRSTFILE.TTF"} {
		app.query = query
		app.rebuild()
		if len(app.rows) != 1 || app.rows[0].ID() != app.faces[1].ID() || app.selectedID != app.faces[1].ID() {
			return fmt.Errorf("reordered browser metadata or search mismatch for %q", query)
		}
	}
	app.faces[1].FamilyNames = []string{"Updated Family"}
	app.query = "updated"
	app.rebuild()
	if len(app.rows) != 1 || app.rows[0].ID() != app.selectedID {
		return fmt.Errorf("changed browser family names were not refreshed")
	}
	app.faces = app.faces[:1]
	app.query = ""
	app.rebuild()
	if len(app.rows) != 1 || app.rows[0].FullName != "Font 2" || app.selectedID != "" || len(app.browserEntries) != 1 {
		return fmt.Errorf("removed browser metadata or selection mismatch")
	}
	return nil
}

func checkPreviewCache() error {
	cache := bitmapCache{}
	old := previewKey{sample: "old"}
	recent := previewKey{sample: "recent"}
	newest := previewKey{sample: "new"}
	for _, key := range []previewKey{old, recent, newest} {
		cache.put(key, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2))), false)
	}
	cache.touch(old)
	cache.trim(nil, nil, 32)
	if cache.bitmap(recent) != nil || cache.bitmap(old) == nil || cache.bitmap(newest) == nil || cache.bytes != 32 {
		return fmt.Errorf("preview cache LRU eviction mismatch")
	}
	cache.trim(map[previewKey]bool{old: true}, map[*ui.Bitmap]bool{cache.bitmap(newest): true}, 0)
	if len(cache.recent) != 2 || cache.bytes != 32 {
		return fmt.Errorf("preview cache evicted displayed or fallback bitmap")
	}
	cache.put(old, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))), false)
	if cache.bytes != 20 || cache.order.Len() != 2 {
		return fmt.Errorf("preview cache replacement accounting mismatch")
	}
	cache.trim(nil, nil, 0)
	if cache.bytes != 0 || cache.order.Len() != 0 || len(cache.recent) != 0 {
		return fmt.Errorf("preview cache retained unpinned bitmaps")
	}

	app := appState{previewLoading: make(map[previewKey]*previewRequest)}
	entry := fonts.Entry{Path: "cached-preview.ttf", Family: "Cached"}
	key := app.previewKey(entry, entry.Family, 28, 0, 44, 1)
	sample := app.previewKey(entry, "sample", 28, 260, 52, 1)
	app.previewLineHeight = 2
	if app.previewKey(entry, entry.Family, 28, 0, 44, 1) != key || app.previewKey(entry, "sample", 28, 260, 52, 1) == sample {
		return fmt.Errorf("line spacing must only affect wrapped previews")
	}
	app.comparePage = true
	compare := app.previewKey(entry, "sample", 28, 260, 0, 1)
	app.comparePage = false
	if compare.slot == app.previewKey(entry, "sample", 28, 260, 0, 1).slot {
		return fmt.Errorf("comparison and detail previews share a display slot")
	}
	bitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 256, 44)))
	app.samplePreviews.put(sample, bitmap, false)
	app.familyPreviews.put(key, bitmap, false)
	app.cancelPreviews(nil)
	if app.familyPreviews.bitmap(key) != bitmap || app.ensurePreview(entry, key) != key || len(app.previewLoading) != 0 {
		return fmt.Errorf("recent preview was rendered again after leaving the viewport")
	}
	for index := range 928 {
		face := fonts.Entry{Path: fmt.Sprintf("font-%d.ttf", index), Family: "Font"}
		app.familyPreviews.put(app.previewKey(face, face.Family, 28, 0, 44, 1), bitmap, false)
		app.cancelPreviews(nil)
	}
	if app.familyPreviews.bytes > familyPreviewBudget || app.familyPreviews.bitmap(key) != nil || app.samplePreviews.bitmap(sample) != bitmap {
		return fmt.Errorf("family preview cache exceeded its own budget")
	}

	app.familyPreviews.put(key, bitmap, false)
	updated := entry
	updated.Modified++
	updatedKey := app.previewKey(updated, updated.Family, 28, 0, 44, 1)
	app.familyPreviews.put(updatedKey, bitmap, false)
	last := displayedPreview{bitmap: bitmap, width: 256, height: 44}
	app.previewLast = map[previewSlot]displayedPreview{key.slot: last, updatedKey.slot: last, sample.slot: last}
	pending := app.previewKey(entry, entry.Family, 30, 0, 44, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.previewLoading[pending] = &previewRequest{cancel: cancel}
	app.previewErrors = map[previewKey]error{key: errors.New("old error")}
	updated.FullName = "Cached"
	duplicate := updated
	duplicate.Path = "duplicate.ttf"
	app.familyPreviews.put(app.previewKey(duplicate, duplicate.Family, 28, 0, 44, 1), bitmap, false)
	app.scope = "all"
	app.faces = []fonts.Entry{updated, duplicate}
	app.faceIndex = map[string]int{updated.ID(): 0, duplicate.ID(): 1}
	app.rebuild()
	app.pruneFamilyPreviews()
	if len(app.familyPreviews.recent) != 1 || app.familyPreviews.order.Len() != 1 || app.familyPreviews.bytes != 256*44*4 ||
		app.familyPreviews.bitmap(updatedKey) != bitmap || app.previewLast[key.slot].bitmap != nil || app.previewLast[updatedKey.slot] != last ||
		app.samplePreviews.bitmap(sample) != bitmap || app.previewLast[sample.slot] != last ||
		ctx.Err() != context.Canceled || len(app.previewLoading) != 0 || len(app.previewErrors) != 0 {
		return fmt.Errorf("family preview cache pruning after list change mismatch")
	}
	return nil
}

func checkFont(path, sample string) error {
	faces, err := fonts.Read(path)
	if err != nil {
		return err
	}
	if len(faces) == 0 || faces[0].FullName == "" {
		return fmt.Errorf("font has no readable face")
	}
	selected, err := fonts.ReadFaceContext(context.Background(), path, 0)
	if err != nil || !reflect.DeepEqual(selected, faces[0]) {
		return fmt.Errorf("context font read mismatch: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fonts.ReadIndexContext(ctx, path); !errors.Is(err, context.Canceled) {
		return fmt.Errorf("cancelled font index read: %v", err)
	}
	if _, err := fonts.ReadFaceContext(ctx, path, 0); !errors.Is(err, context.Canceled) {
		return fmt.Errorf("cancelled font read: %v", err)
	}
	if _, err := fonts.ReadFaceContext(&cancelCheckContext{Context: context.Background(), checks: 3}, path, 0); err == nil {
		return fmt.Errorf("in-progress font cancellation failed")
	}
	if len(faces[0].Properties) == 0 {
		return fmt.Errorf("font metadata is empty")
	}
	container, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if faces[0].Format == "WOFF" || faces[0].Format == "WOFF2" {
		container, err = fonts.DecodeWebFont(context.Background(), path)
		if err != nil {
			return err
		}
	}
	for _, face := range faces {
		for _, table := range face.Tables {
			if table.Tag != "head" && table.Tag != "cmap" {
				continue
			}
			end := uint64(table.Offset) + uint64(table.Size)
			if end > uint64(len(container)) {
				return fmt.Errorf("face %d head offset is out of range", face.Index)
			}
			raw, readErr := fonts.ReadRawTable(path, face.Index, table.Tag)
			if readErr != nil || !bytes.Equal(raw, container[table.Offset:end]) {
				return fmt.Errorf("face %d %s directory offset mismatch: %v", face.Index, table.Tag, readErr)
			}
			pages, err := fonts.OpenTablePages(face.Entry, table)
			if err != nil {
				return err
			}
			for _, page := range []int{0, max(0, len(raw)-1) / fonts.TablePageSize} {
				data, err := pages.ReadPage(page)
				start := page * fonts.TablePageSize
				if err != nil || !bytes.Equal(data, raw[start:min(start+fonts.TablePageSize, len(raw))]) {
					return fmt.Errorf("face %d %s page %d mismatch: %v", face.Index, table.Tag, page, err)
				}
			}
		}
	}
	for _, table := range faces[0].Tables {
		if table.Tag == "fvar" && len(faces[0].Axes) == 0 {
			return fmt.Errorf("variable axes were not parsed")
		}
	}
	for character := range faces[0].Characters.All() {
		glyph, lookupErr := fonts.LookupGlyph(path, 0, character)
		if lookupErr != nil || glyph == 0 || glyph >= faces[0].Glyphs {
			return fmt.Errorf("glyph lookup U+%04X: glyph %d: %v", character, glyph, lookupErr)
		}
		if _, _, lookupErr = fonts.GlyphMetrics(path, 0, glyph); lookupErr != nil {
			return fmt.Errorf("glyph metrics: %w", lookupErr)
		}
		break
	}
	bitmap, err := preview.Render(context.Background(), path, 0, nil, sample, 28, 1.4, 260, 52, 1, color.RGBA{R: 35, G: 39, B: 46, A: 255})
	if err != nil {
		return fmt.Errorf("DirectWrite preview: %w", err)
	}
	missing := ""
	for _, character := range []rune{'汉', '😀', '\U0010FFFF', '\uFFFF'} {
		if !faces[0].Characters.Contains(character) {
			missing += string(character)
		}
	}
	if missing != "" {
		blank, err := preview.Render(context.Background(), path, 0, nil, missing, 28, 1.4, 260, 52, 1, color.RGBA{A: 255})
		if err != nil {
			return fmt.Errorf("missing-glyph preview: %w", err)
		}
		if !blank.AllGlyphsMissing {
			return fmt.Errorf("missing-glyph status absent")
		}
		for pixel := 3; pixel < len(blank.Pix); pixel += 4 {
			if blank.Pix[pixel] != 0 {
				return fmt.Errorf("missing glyphs were drawn instead of left blank")
			}
		}
		mixed, err := preview.Render(context.Background(), path, 0, nil, sample+missing, 28, 1.4, 260, 52, 1, color.RGBA{R: 35, G: 39, B: 46, A: 255})
		if err != nil {
			return fmt.Errorf("mixed missing-glyph preview: %w", err)
		}
		if mixed.AllGlyphsMissing != bitmap.AllGlyphsMissing || !bytes.Equal(bitmap.Pix, mixed.Pix) {
			return fmt.Errorf("missing glyphs changed the supported preview text")
		}
	}
	spaces, err := preview.Render(context.Background(), path, 0, nil, " \t", 28, 1.4, 260, 52, 1, color.RGBA{A: 255})
	if err != nil || spaces.AllGlyphsMissing {
		return fmt.Errorf("whitespace preview status mismatch: %v", err)
	}
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		short, err := preview.Render(context.Background(), path, 0, nil, "A", 28, 1.4, 260, 0, scale, color.RGBA{A: 255})
		if err != nil {
			return fmt.Errorf("auto-height preview at %g×: %w", scale, err)
		}
		longText := strings.Repeat("FontLens 123 ", 8)
		tall, err := preview.Render(context.Background(), path, 0, nil, longText, 28, 1.4, 260, 0, scale, color.RGBA{A: 255})
		if err != nil {
			return fmt.Errorf("auto-height wrapped preview at %g×: %w", scale, err)
		}
		wide, err := preview.Render(context.Background(), path, 0, nil, longText, 28, 1.4, 520, 0, scale, color.RGBA{A: 255})
		if err != nil {
			return fmt.Errorf("auto-height wide preview at %g×: %w", scale, err)
		}
		if short.Rect.Dy() <= 0 || tall.Rect.Dy() <= short.Rect.Dy() || wide.Rect.Dy() >= tall.Rect.Dy() || tall.Rect.Dx() != int(math.Ceil(float64(260*scale))) {
			return fmt.Errorf("auto-height preview at %g× did not adapt to text and width", scale)
		}
		for _, centered := range []*preview.Result{short, tall, wide} {
			top, bottom := centered.Rect.Dy(), -1
			for y := 0; y < centered.Rect.Dy(); y++ {
				for x := 0; x < centered.Rect.Dx(); x++ {
					if centered.RGBAAt(x, y).A > 0 {
						top, bottom = min(top, y), max(bottom, y)
					}
				}
			}
			if bottom >= top && math.Abs(float64(top-(centered.Rect.Dy()-1-bottom))) > 2 {
				return fmt.Errorf("auto-height preview at %g× is not vertically centered", scale)
			}
		}
		wrapped, err := preview.Render(context.Background(), path, 0, nil, strings.Repeat(sample+" ", 8), 28, 1.4, 260, 150, scale, color.RGBA{R: 35, G: 39, B: 46, A: 255})
		if err != nil {
			return fmt.Errorf("wrapped preview at %g×: %w", scale, err)
		}
		if wrapped.Rect.Dx() != int(math.Ceil(float64(260*scale))) || wrapped.Rect.Dy() != int(math.Ceil(float64(150*scale))) {
			return fmt.Errorf("preview pixel dimensions at %g× mismatch", scale)
		}
		secondLine, antialiased := false, false
		for y := 0; y < wrapped.Rect.Dy(); y++ {
			for x := 0; x < wrapped.Rect.Dx(); x++ {
				alpha := wrapped.RGBAAt(x, y).A
				if alpha > 0 && y >= int(65*scale) {
					secondLine = true
				}
				if alpha > 0 && alpha < 255 {
					antialiased = true
				}
			}
		}
		if !secondLine || !antialiased {
			return fmt.Errorf("preview at %g×: second line=%t, antialiasing=%t", scale, secondLine, antialiased)
		}
		line, err := preview.Render(context.Background(), path, 0, nil, strings.Repeat(sample+" ", 8), 28, 1.4, 0, 150, scale, color.RGBA{R: 35, G: 39, B: 46, A: 255})
		if err != nil {
			return fmt.Errorf("single-line preview at %g×: %w", scale, err)
		}
		tail := false
		for y := 0; y < line.Rect.Dy(); y++ {
			for x := 0; x < line.Rect.Dx(); x++ {
				if line.RGBAAt(x, y).A == 0 {
					continue
				}
				if y >= int(65*scale) {
					return fmt.Errorf("single-line preview at %g× wrapped", scale)
				}
				if x >= int(260*scale) {
					tail = true
				}
			}
		}
		if !tail || line.Rect.Dy() != wrapped.Rect.Dy() {
			return fmt.Errorf("single-line preview at %g× clipped or resized", scale)
		}
	}
	for _, axis := range faces[0].Axes {
		if axis.Minimum == axis.Maximum {
			continue
		}
		other, renderErr := preview.Render(context.Background(), path, 0, map[string]float32{axis.Tag: axis.Maximum}, sample, 28, 1.4, 260, 52, 1, color.RGBA{R: 35, G: 39, B: 46, A: 255})
		if renderErr != nil {
			return fmt.Errorf("variable preview: %w", renderErr)
		}
		if bytes.Equal(bitmap.Pix, other.Pix) {
			return fmt.Errorf("variable axis %s did not change preview", axis.Tag)
		}
		break
	}
	for pixel := 3; pixel < len(bitmap.Pix); pixel += 4 {
		if bitmap.Pix[pixel] != 0 {
			return checkStore(path, faces)
		}
	}
	return fmt.Errorf("DirectWrite preview is empty")
}

func checkStore(path string, faces []fonts.Face) error {
	dir, err := os.MkdirTemp("", "fontlens-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cache, err := store.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		return err
	}
	defer cache.Close()
	face := faces[0]
	entries, err := fonts.ReadIndex(path)
	if err != nil || len(entries) != len(faces) {
		return fmt.Errorf("font index read: %v", err)
	}
	for i, entry := range entries {
		if !entry.Equal(faces[i].Entry) {
			return fmt.Errorf("font index entry mismatch")
		}
		for _, name := range faces[i].Names {
			if name.ID == 1 && name.Decoded && strings.TrimSpace(name.Value) != "" && entry.Family == "" {
				return fmt.Errorf("font index family name is empty")
			}
			if (name.ID == 1 || name.ID == 16 || name.ID == 21) && name.Decoded && name.Value != "" &&
				!slices.Contains(entry.FamilyNames, name.Value) {
				return fmt.Errorf("font index missing family name %q (ID %d)", name.Value, name.ID)
			}
		}
	}
	selected, err := fonts.ReadFace(path, face.Index)
	if err != nil || !selected.Entry.Equal(face.Entry) || !slices.Equal(selected.Characters, face.Characters) || len(selected.Names) != len(face.Names) {
		return fmt.Errorf("font details read mismatch: %v", err)
	}
	if err := cache.SaveFaces(path, face.Size, face.Modified, entries); err != nil {
		return err
	}
	reloaded, found := cache.Faces(path, face.Size, face.Modified)
	if !found || !slices.EqualFunc(reloaded, entries, fonts.Entry.Equal) {
		return fmt.Errorf("font index cache mismatch")
	}
	snapshot, err := cache.LoadFaces(context.Background())
	if err != nil {
		return fmt.Errorf("font cache snapshot: %w", err)
	}
	if loaded, ok := snapshot.Faces(path, face.Size, face.Modified); !ok || !slices.EqualFunc(loaded, entries, fonts.Entry.Equal) {
		return fmt.Errorf("font cache snapshot mismatch")
	}
	for _, changed := range [][2]int64{{face.Size + 1, face.Modified}, {face.Size, face.Modified + 1}} {
		if _, ok := snapshot.Faces(path, changed[0], changed[1]); ok {
			return fmt.Errorf("font cache snapshot accepted changed file")
		}
	}
	if _, ok := snapshot.Faces(path+".missing", face.Size, face.Modified); ok {
		return fmt.Errorf("font cache snapshot accepted missing file")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cache.LoadFaces(ctx); err != context.Canceled {
		return fmt.Errorf("font cache snapshot cancellation: %v", err)
	}
	key := coverageKey(face.Entry)
	result := coverage.Analyze(face.Characters)
	if err := cache.SaveCoverage(ctx, key, result); !errors.Is(err, context.Canceled) {
		return fmt.Errorf("coverage cache cancellation: %v", err)
	}
	if err := cache.SaveCoverage(context.Background(), key, result); err != nil {
		return err
	}
	cached, found := cache.Coverage(key)
	if !found || cached.Codepoints != result.Codepoints || len(cached.Blocks) != len(result.Blocks) {
		return fmt.Errorf("coverage cache mismatch")
	}
	records := make([]store.FaceRecord, 130)
	for i := range records {
		entry := entries[0]
		entry.Path = fmt.Sprintf("%s.batch-%d", path, i)
		records[i] = store.FaceRecord{Path: entry.Path, Size: entry.Size, Modified: entry.Modified, Faces: []fonts.Entry{entry}}
	}
	if err := cache.SaveFacesBatch(context.Background(), records); err != nil {
		return fmt.Errorf("font cache batch write: %w", err)
	}
	for _, record := range records {
		if loaded, ok := cache.Faces(record.Path, record.Size, record.Modified); !ok || !slices.EqualFunc(loaded, record.Faces, fonts.Entry.Equal) {
			return fmt.Errorf("font cache batch record mismatch")
		}
	}
	records[0].Faces[0].FullName = "Updated batch entry"
	if err := cache.SaveFacesBatch(context.Background(), records[:1]); err != nil {
		return fmt.Errorf("font cache batch update: %w", err)
	}
	if loaded, ok := cache.Faces(records[0].Path, records[0].Size, records[0].Modified); !ok || !slices.EqualFunc(loaded, records[0].Faces, fonts.Entry.Equal) {
		return fmt.Errorf("font cache batch update mismatch")
	}
	if err := cache.SaveFacesBatch(ctx, records); !errors.Is(err, context.Canceled) {
		return fmt.Errorf("font cache batch cancellation: %v", err)
	}
	checkDB, err := sql.Open("sqlite", filepath.Join(dir, "index.db"))
	if err != nil {
		return err
	}
	defer checkDB.Close()
	if err := checkLegacyFaceCache(checkDB, cache, entries); err != nil {
		return err
	}
	if _, err := checkDB.Exec(`CREATE TRIGGER reject_batch BEFORE INSERT ON faces
		WHEN NEW.path='reject-batch' BEGIN SELECT RAISE(ABORT, 'batch rollback check'); END`); err != nil {
		return err
	}
	rollbackRecords := []store.FaceRecord{{Path: "rollback-batch", Faces: entries}, {Path: "reject-batch", Faces: entries}}
	if err := cache.SaveFacesBatch(context.Background(), rollbackRecords); err == nil {
		return fmt.Errorf("font cache batch accepted rejected record")
	}
	if _, ok := cache.Faces("rollback-batch", 0, 0); ok {
		return fmt.Errorf("font cache batch retained partial writes")
	}
	var readers sync.WaitGroup
	failures := make(chan error, 8)
	for range 8 {
		readers.Go(func() {
			for range 32 {
				loaded, ok := cache.Faces(path, face.Size, face.Modified)
				if !ok || !slices.EqualFunc(loaded, entries, fonts.Entry.Equal) {
					failures <- fmt.Errorf("concurrent font cache mismatch")
					return
				}
				loadedCoverage, ok := cache.Coverage(key)
				if !ok || loadedCoverage.Codepoints != result.Codepoints || len(loadedCoverage.Blocks) != len(result.Blocks) {
					failures <- fmt.Errorf("concurrent coverage cache mismatch")
					return
				}
			}
		})
	}
	readers.Wait()
	close(failures)
	for err := range failures {
		return err
	}
	keys, err := cache.CacheKeys(context.Background())
	if err != nil || len(keys.Files) != len(records)+1 || len(keys.Coverage) != 1 {
		return fmt.Errorf("cache inventory mismatch: %v", err)
	}
	delete(keys.Files, path)
	if err := cache.Prune(context.Background(), keys); err != nil {
		return err
	}
	batch, err := cache.LoadFaces(context.Background(), path, records[0].Path)
	if err != nil {
		return err
	}
	_, kept := batch.Faces(path, face.Size, face.Modified)
	_, removed := batch.Faces(records[0].Path, face.Size, face.Modified)
	if _, exists := cache.Coverage(key); exists || !kept || removed {
		return fmt.Errorf("cache pruning mismatch")
	}
	if err := cache.Clear(); err != nil {
		return err
	}
	if _, found := cache.Faces(path, face.Size, face.Modified); found {
		return fmt.Errorf("cleared cache retained font index")
	}
	return nil
}

func checkLegacyFaceCache(db *sql.DB, cache *store.Store, entries []fonts.Entry) error {
	entry := entries[0]
	for _, version := range []int{10, 11, 12, 13} {
		if _, err := db.Exec(`UPDATE faces SET version=? WHERE path=?`, version, entry.Path); err != nil {
			return err
		}
		if _, ok := cache.Faces(entry.Path, entry.Size, entry.Modified); ok {
			return fmt.Errorf("v%d font index was accepted", version)
		}
		snapshot, err := cache.LoadFaces(context.Background())
		if err != nil {
			return err
		}
		reader := scanReader{store: cache, cache: snapshot}
		lookup := reader.lookup(entry.Path)
		if lookup.hit {
			return fmt.Errorf("v%d font cache snapshot was accepted", version)
		}
		fresh, err := reader.read(context.Background(), lookup)
		if err != nil || !slices.EqualFunc(fresh, entries, fonts.Entry.Equal) {
			return fmt.Errorf("v%d font index reread mismatch: %v", version, err)
		}
		reader.flush(context.Background())
		if loaded, ok := cache.Faces(entry.Path, entry.Size, entry.Modified); !ok || !slices.EqualFunc(loaded, entries, fonts.Entry.Equal) {
			return fmt.Errorf("v%d font index rebuild mismatch", version)
		}
	}
	return nil
}
