package app

import (
	"context"
	"time"

	"fontlens/internal/coverage"
	"fontlens/internal/fonts"
	"fontlens/internal/store"
	"github.com/deploymenttheory/go-bindings-win32/bindings/win32/foundation"
	"github.com/deploymenttheory/go-bindings-win32/bindings/win32/ui/hidpi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	defaultWindowWidth = 1440
	defaultLeftWidth   = 232
	defaultDetailWidth = 410
	defaultCenterWidth = defaultWindowWidth - defaultLeftWidth - defaultDetailWidth - 2
	defaultNameWidth   = 285
)

type appState struct {
	window           *mygo.Window
	tree             ui.OutlineState[string]
	treeRow          int
	table            ui.ListState
	detailList       ui.ListState
	fileInfoOpen     bool
	selectedRow      int
	selectedID       string
	detailFace       *fonts.Face
	displayedFace    *fonts.Face
	switchHintAt     time.Time
	detailKey        string
	detailGeneration int
	cancelDetails    context.CancelFunc
	cancelCoverage   context.CancelFunc
	detailError      error
	detailLoading    *loadingHint
	detailTab        int
	metadataList     ui.ListState
	metadataRows     []metadataRow
	leftWidth        float32
	sidebarHidden    bool
	centerWidth      float32
	sources          []string
	sourceNames      map[string]string
	renameOpen       bool
	renameSource     string
	renameName       string
	charsets         []coverage.Definition
	charsetOrder     []string
	charsetOrderOpen bool
	charsetDraft     []coverage.Row
	charsetList      ui.ListState
	charsetRevision  int64
	storedRevision   int64
	settingsQueue    chan settings
	settingsDone     chan struct{}
	charsetMessage   func() string
	themeMode        int
	language         string
	languageOverride string
	scope            string
	query            string
	sortMode         int
	tableSort        ui.SortOrder
	sortSeen         ui.SortOrder
	faces            []fonts.Entry
	browserIndex
	familyCounts      map[string]int
	browserBusy       bool
	browserQueued     bool
	browserReset      bool
	scrollResults     bool
	searchAt          time.Time
	faceIndex         map[string]int
	systemIDs         map[string]bool
	scopeCounts       map[string]int
	rows              []*browserEntry
	dirs              map[string][]string
	errors            []error
	scanning          bool
	scanSource        string
	scanCount         int
	unavailable       map[string]bool
	cancelScan        context.CancelFunc
	scanID            int
	showErrors        bool
	cacheOpen         bool
	cacheClearing     bool
	cacheSize         int64
	cacheError        error
	format            string
	coverageCache     map[string]coverage.Result
	coverageLoading   map[string]*loadingHint
	coveragePage      bool
	coverageMode      int
	coverageQuery     string
	onlyMissing       bool
	charsetFilter     coverageFilter
	blockFilter       coverageFilter
	coverageSplit     float32
	coverageSets      ui.ListState
	charsetCards      []ui.Handle
	charsetDrop       ui.Handle
	previewText       string
	savePreviewAt     time.Time
	previewPreset     string
	customPreviewText *string
	previewOverrides  map[string]string
	previewSize       float32
	previewScale      float32
	previewLineHeight float32
	familyPreviews    bitmapCache
	samplePreviews    bitmapCache
	previewLast       map[previewSlot]displayedPreview
	previewTargets    map[previewSlot]previewTarget
	previewLoading    map[previewKey]*previewRequest
	previewWanted     map[previewKey]bool
	previewSlots      map[previewSlot]bool
	previewErrors     map[previewKey]error
	compareIDs        []string
	comparePage       bool
	rawViewOpen       bool
	rawFace           fonts.Entry
	rawTable          fonts.Table
	rawPages          *fonts.TablePages
	rawData           []byte
	rawError          error
	rawLoading        *loadingHint
	rawPage           int
	store             *store.Store
	axisValues        map[string]map[string]float64
	selectedInstance  map[string]string
	detailsQuery      string
}

func (a *appState) view(c *ui.Context) {
	animateTheme(c)
	if !a.savePreviewAt.IsZero() {
		if remaining := a.savePreviewAt.Sub(c.Now()); remaining > 0 {
			c.After(remaining)
		} else {
			a.saveSettings()
		}
	}
	if a.previewWanted == nil {
		a.previewWanted = make(map[previewKey]bool)
		a.previewSlots = make(map[previewSlot]bool)
		a.previewTargets = make(map[previewSlot]previewTarget)
	}
	clear(a.previewWanted)
	// Keep displayed previews available when returning from pages without previews.
	if !a.rawViewOpen && !a.coveragePage {
		clear(a.previewSlots)
		a.previewScale = float32(hidpi.GetDpiForWindow(foundation.HWND(a.window.NativeHandle()))) / 96
	}
	defer a.cancelPreviews(a.previewWanted)
	if len(a.compareIDs) == 0 {
		a.comparePage = false
	}
	if a.comparePage {
		a.compareView(c)
		return
	}
	if a.rawViewOpen {
		a.rawTableView(c)
		return
	}
	if a.coveragePage {
		a.coverageView(c)
		return
	}
	width, _ := c.Size()
	leftWidth, centerWidth := a.leftWidth, a.centerWidth
	paneScale := min(float32(1), width/1024)
	leftWidth = min(max(leftWidth, 196*paneScale), width-800*paneScale)
	if centerWidth == defaultCenterWidth {
		centerWidth = max(420*paneScale, width-leftWidth-2-min(defaultDetailWidth, width*0.31))
	}
	centerAndDetailWidth := width - leftWidth - 2
	if a.sidebarHidden {
		centerAndDetailWidth = width - 1
		centerWidth += leftWidth * 0.65
	}
	centerWidth = min(max(centerWidth, 420*paneScale), centerAndDetailWidth-280*paneScale)
	panes := func() {
		if ui.Split(c, &centerWidth, func() { a.browser(c, centerWidth) }, func() {
			a.details(c, centerAndDetailWidth-centerWidth)
		}).Fill().Changed() {
			a.centerWidth = centerWidth
			if a.sidebarHidden {
				a.centerWidth -= leftWidth * 0.65
			}
		}
	}
	if a.sidebarHidden {
		panes()
	} else if ui.Split(c, &leftWidth, func() { a.sidebar(c) }, panes).Fill().Changed() {
		a.leftWidth = leftWidth
	}
	a.renameFolderDialog(c)
	a.cacheDialog(c)
}
