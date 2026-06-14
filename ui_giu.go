package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AllenDang/cimgui-go/imgui"
	g "github.com/AllenDang/giu"
	deanimatorwebp "github.com/slackhq/deanimator/webp"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	xwebp "golang.org/x/image/webp"

	"mod-downloader/events"
	"mod-downloader/providers"
	appstructs "mod-downloader/structs"
	mcstructs "mod-downloader/structs/minecraft"
)

//go:embed fonts/MaterialIcons-Regular.ttf
var materialIconsRegularFont []byte

//go:embed fonts/MaterialIconsOutlined-Regular.otf
var materialIconsOutlinedFont []byte

const (
	downloadQueueUpdatedEvent = "download-queue-updated"
	downloadFailedEvent       = "download-failed"
)

const (
	smoothScrollWheelStep      float32 = 5 * 18
	smoothScrollDuration       float32 = 0.28
	smoothScrollStopThreshold  float32 = 0.5
	smoothScrollContainerFlags         = imgui.WindowFlagsNoScrollWithMouse
)

const (
	searchResultCardHeight         float32 = 96
	searchResultRowHeight          float32 = 104
	searchResultIconSize           float32 = 48
	searchResultIconColumnWidth    float32 = 58
	searchResultActionWidth        float32 = 136
	searchResultMinTextWidth       float32 = 120
	searchResultMinActionWidth     float32 = 124
	searchResultInstallButtonWidth float32 = 96
	versionRowHeight               float32 = 42
	queueRowHeight                 float32 = 54
	manageRowHeight                float32 = 42
)

const (
	modIconDownloadTimeout = 10 * time.Second
	maxModIconBytes        = 4 << 20
)

const (
	iconArrowUpward  = "\ue5d8"
	iconCheck        = "\ue5ca"
	iconClose        = "\ue5cd"
	iconEco          = "\uea35"
	iconFileDownload = "\ue2c4"
	iconFolderOpen   = "\ue2c8"
	iconHome         = "\ue88a"
	iconInventory    = "\ue1a1"
	iconListAlt      = "\ue0ee"
	iconRefresh      = "\ue5d5"
	iconSearch       = "\ue8b6"
	iconWarning      = "\ue002"
)

const (
	pageHome page = iota
	pageDownload
	pageManage
)

type page int

type smoothScrollState struct {
	start   float32
	target  float32
	current float32
	elapsed float32
	max     float32
	active  bool
}

type modIconCacheEntry struct {
	texture *g.Texture
	loading bool
	failed  bool
	err     string
}

type giuUI struct {
	app *App

	mu          sync.Mutex
	unsubscribe []func()

	materialIcons         *g.FontInfo
	materialIconsOutlined *g.FontInfo
	modIconCache          map[string]*modIconCacheEntry
	modIconHTTPClient     *http.Client

	currentPage page
	sidebarWide float32

	versionNames         []string
	selectedInstanceName string
	selectedVersion      mcstructs.VersionInfo
	minecraftDir         string
	minecraftDirValid    bool
	isRefreshingVersions bool
	isRefreshingMods     bool
	isSelectingInstance  bool

	searchText          string
	searchMinecraft     string
	searchLoaderIndex   int32
	releaseVersions     []string
	releaseVersionIndex int32
	modLoaders          []string
	searchResults       []appstructs.SearchModResult
	downloadStates      []appstructs.ModDownloadButtonState
	downloadingKeys     map[string]bool
	searching           bool
	loadingMore         bool
	hasMore             bool
	autoLoadingMore     bool
	nextSearchOffset    int
	activeSearchID      string
	searchPageSize      int

	queueState appstructs.DownloadQueueState

	selectedMod        *appstructs.SearchModResult
	matchingVersions   []appstructs.ProjectVersionResult
	loadingVersions    bool
	showVersionsPopup  bool
	showQueuePopup     bool
	confirmInstallOpen bool
	confirmStatus      string
	confirmResult      appstructs.SearchModResult
	confirmKey         string

	snackbarText  string
	snackbarColor string
	snackbarUntil time.Time

	smoothScroll      map[string]*smoothScrollState
	pendingScrollY    float32
	pendingScrollUsed bool
}

func newGIUUI(app *App) *giuUI {
	ui := &giuUI{
		app:               app,
		currentPage:       pageHome,
		sidebarWide:       240,
		searchLoaderIndex: 0,
		modLoaders:        []string{"Fabric", "Forge", "NeoForge"},
		downloadingKeys:   make(map[string]bool),
		hasMore:           true,
		searchPageSize:    10,
		smoothScroll:      make(map[string]*smoothScrollState),
		modIconCache:      make(map[string]*modIconCacheEntry),
		modIconHTTPClient: &http.Client{Timeout: modIconDownloadTimeout},
	}
	ui.init()
	ui.subscribe()
	return ui
}

func (ui *giuUI) init() {
	ui.minecraftDir = ui.app.GetMinecraftDir()
	ui.minecraftDirValid = ui.app.ValidateMinecraftDir()
	ui.refreshVersions(false)
	ui.releaseVersions = ui.app.GetMinecraftReleaseVersions()
	if len(ui.releaseVersions) > 0 {
		ui.searchMinecraft = ui.releaseVersions[0]
	}
	ui.applySelectedVersion(ui.app.GetSelectedVersion())
	ui.queueState = ui.app.GetDownloadQueueState()
}

func (ui *giuUI) subscribe() {
	ui.unsubscribe = append(ui.unsubscribe,
		events.On(minecraftDirChangedEvent, func(payload any) {
			path, _ := payload.(string)
			ui.mu.Lock()
			ui.minecraftDir = path
			ui.minecraftDirValid = ui.app.ValidateMinecraftDir()
			ui.releaseVersions = ui.app.GetMinecraftReleaseVersions()
			ui.mu.Unlock()
			ui.refreshVersions(true)
			ui.requestUpdate()
		}),
		events.On(selectedVersionChangedEvent, func(payload any) {
			version, ok := payload.(mcstructs.VersionInfo)
			if !ok {
				return
			}
			ui.mu.Lock()
			ui.applySelectedVersionLocked(version)
			ui.mu.Unlock()
			ui.refreshDownloadStates()
			ui.requestUpdate()
		}),
		events.On(searchModsUpdatedEvent, func(payload any) {
			update, ok := payload.(appstructs.SearchModsUpdate)
			if !ok {
				return
			}
			ui.handleSearchUpdate(update)
			ui.requestUpdate()
		}),
		events.On(downloadQueueUpdatedEvent, func(payload any) {
			state, ok := payload.(appstructs.DownloadQueueState)
			if !ok {
				return
			}
			ui.mu.Lock()
			ui.queueState = state
			ui.mu.Unlock()
			ui.refreshDownloadStates()
			ui.requestUpdate()
		}),
		events.On(downloadFailedEvent, func(payload any) {
			event, ok := payload.(appstructs.DownloadFailedEvent)
			if !ok {
				return
			}
			fileName := event.FileName
			if fileName == "" {
				fileName = "unknown file"
			}
			ui.showSnackbar(fmt.Sprintf("%s download failed: %s", fileName, event.Reason), "error")
			ui.refreshDownloadStates()
			ui.requestUpdate()
		}),
	)
}

func (ui *giuUI) close() {
	for _, unsubscribe := range ui.unsubscribe {
		unsubscribe()
	}
}

func (ui *giuUI) registerEmbeddedFonts() error {
	if len(materialIconsRegularFont) == 0 {
		return fmt.Errorf("embedded Material Icons font is empty")
	}
	if len(materialIconsOutlinedFont) == 0 {
		return fmt.Errorf("embedded Material Icons Outlined font is empty")
	}

	ui.materialIcons = g.Context.FontAtlas.AddFontFromBytes("MaterialIcons-Regular.ttf", materialIconsRegularFont)
	ui.materialIconsOutlined = g.Context.FontAtlas.AddFontFromBytes("MaterialIconsOutlined-Regular.otf", materialIconsOutlinedFont)
	return nil
}

func (ui *giuUI) requestUpdate() {
	if g.Context != nil {
		g.Update()
	}
}

func (ui *giuUI) theme() *g.StyleSetter {
	prefs := ui.app.GetPreferences()
	if prefs.Theme == "light" {
		return g.LightTheme()
	}
	return g.DefaultTheme()
}

func (ui *giuUI) loop() {
	ui.mu.Lock()
	defer ui.mu.Unlock()

	ui.captureFrameScroll()

	pos := imgui.MainViewport().Pos()
	size := imgui.CurrentIO().DisplaySize()
	g.Window("main").
		Flags(g.WindowFlagsNoTitleBar|
			g.WindowFlagsNoCollapse|
			g.WindowFlagsNoScrollbar|
			g.WindowFlagsNoScrollWithMouse|
			g.WindowFlagsNoMove|
			g.WindowFlagsNoResize).
		Pos(pos.X, pos.Y).
		Size(size.X, size.Y).
		Layout(
			g.Custom(ui.drawRootLayout),
		)
}

func (ui *giuUI) drawRootLayout() {
	availableW, _ := g.GetAvailableRegion()
	sashPos := clampFloat32(ui.sidebarWide, 1, availableW)
	delta := float32(0)
	splitterWidth, _ := g.GetItemInnerSpacing()
	if splitterWidth < 4 {
		splitterWidth = 4
	}
	itemSpacingX, itemSpacingY := g.GetItemSpacing()

	g.PushItemSpacing(0, 0)
	defer g.PopStyle()

	g.Row(
		g.Custom(func() {
			withItemSpacing(itemSpacingX, itemSpacingY, func() {
				ui.noMouseScrollChild("sidebar-root", sashPos, g.Auto, false, ui.drawSidebar)
			})
		}),
		g.Splitter(g.DirectionVertical, &delta).Size(splitterWidth, 0),
		g.Custom(func() {
			withItemSpacing(itemSpacingX, itemSpacingY, func() {
				ui.noMouseScrollChild("content-root", g.Auto, g.Auto, false, func() {
					ui.drawPage()
					ui.drawFloatingQueue()
					ui.drawPopups()
				})
			})
		}),
	).Build()

	ui.sidebarWide = clampFloat32(sashPos+delta, 1, availableW)
}

func withItemSpacing(width, height float32, layout func()) {
	g.PushItemSpacing(width, height)
	defer g.PopStyle()
	layout()
}

func (ui *giuUI) drawSidebar() {
	g.Label("Mod Downloader").Build()
	ui.drawSidebarNavigation()
	if ui.sidebarWide < 120 {
		ui.pushSidebarFooter(ui.sidebarCollapsedFooterHeight())
		ui.drawSidebarCollapsedFooter()
		return
	}

	ui.pushSidebarFooter(ui.sidebarVersionFooterHeight())
	ui.drawSidebarVersionControls()
}

func (ui *giuUI) drawSidebarNavigation() {
	g.Row(
		ui.iconLabel(iconHome, "Home", false, 20),
		g.Button(pageLabel(pageHome, ui.currentPage)).Size(-1, 34).OnClick(func() { ui.currentPage = pageHome }),
	).Build()
	g.Row(
		ui.iconLabel(iconFileDownload, "Download", false, 20),
		g.Button(pageLabel(pageDownload, ui.currentPage)).Size(-1, 34).OnClick(func() { ui.currentPage = pageDownload }),
	).Build()
	g.Row(
		ui.iconLabel(iconListAlt, "Manage", false, 20),
		g.Button(pageLabel(pageManage, ui.currentPage)).Size(-1, 34).OnClick(func() { ui.currentPage = pageManage }),
	).Build()
	g.Separator().Build()
}

func (ui *giuUI) pushSidebarFooter(footerHeight float32) {
	_, availableH := g.GetAvailableRegion()
	if availableH > footerHeight {
		g.Dummy(0, availableH-footerHeight).Build()
	}
}

func (ui *giuUI) drawSidebarCollapsedFooter() {
	g.Label(shortVersionName(ui.selectedInstanceName)).Wrapped(true).Build()
	ui.drawSidebarFPS()
}

func (ui *giuUI) drawSidebarVersionControls() {
	g.Separator().Build()
	selectedIndex := indexOf(ui.versionNames, ui.selectedInstanceName)
	disabled := ui.isSelectingInstance || ui.isRefreshingVersions
	g.Row(
		g.Style().SetDisabled(disabled).To(
			g.Combo("Version", ui.selectedInstanceName, ui.versionNames, &selectedIndex).Size(-42).OnChange(func() {
				if int(selectedIndex) >= 0 && int(selectedIndex) < len(ui.versionNames) {
					go ui.selectInstance(ui.versionNames[selectedIndex])
				}
			}),
		),
		ui.iconButton(iconRefresh, "Refresh versions", false, 34, 0, ui.isRefreshingVersions, func() {
			go ui.refreshVersions(true)
		}),
	).Build()
	g.InputText(&ui.minecraftDir).Label(".minecraft folder").Size(-1).Flags(g.InputTextFlagsReadOnly).Build()
	g.Row(
		ui.iconButton(iconFolderOpen, "Folder", false, 34, 0, false, func() {
			go ui.chooseMinecraftDir()
		}),
	).Build()
	ui.drawSidebarFPS()
}

func (ui *giuUI) sidebarCollapsedFooterHeight() float32 {
	return imgui.TextLineHeightWithSpacing() * 2
}

func (ui *giuUI) sidebarVersionFooterHeight() float32 {
	_, spacingY := g.GetItemSpacing()
	return imgui.FrameHeightWithSpacing()*3 + imgui.TextLineHeightWithSpacing() + spacingY*3 + 12
}

func (ui *giuUI) drawSidebarFPS() {
	g.Row(
		g.Label(fmt.Sprintf("%.0f FPS", imgui.CurrentIO().Framerate())),
		g.Button(ui.downloadQueueButtonLabel()).Size(-1, 0).OnClick(func() {
			ui.showQueuePopup = true
		}),
	).Build()
}

func (ui *giuUI) drawPage() {
	switch ui.currentPage {
	case pageDownload:
		ui.drawDownloadPage()
	case pageManage:
		ui.drawManagePage()
	default:
		ui.drawHomePage()
	}
}

func (ui *giuUI) captureFrameScroll() {
	io := imgui.CurrentIO()
	ui.pendingScrollY = io.MouseWheel()
	ui.pendingScrollUsed = false
	if ui.pendingScrollY != 0 {
		io.SetMouseWheel(0)
	}
	if io.MouseWheelH() != 0 {
		io.SetMouseWheelH(0)
	}
}

func (ui *giuUI) noMouseScrollChild(id string, width, height float32, border bool, layout func()) {
	childFlags := imgui.ChildFlagsNone
	if border {
		childFlags = imgui.ChildFlagsBorders
	}
	if imgui.BeginChildStrV(id, imgui.Vec2{X: width, Y: height}, childFlags, smoothScrollContainerFlags) {
		layout()
	}
	imgui.EndChild()
}

func (ui *giuUI) smoothScrollableChild(id string, width, height float32, border bool, layout func()) {
	state := ui.smoothScrollState(id)
	state.target = clampFloat32(state.target, 0, state.max)
	appliedScroll := float32(0)
	if state.active {
		appliedScroll = clampFloat32(smoothScrollPosition(state), 0, state.max)
		imgui.SetNextWindowScroll(imgui.Vec2{X: -1, Y: appliedScroll})
	}

	childFlags := imgui.ChildFlagsNone
	if border {
		childFlags = imgui.ChildFlagsBorders
	}

	if imgui.BeginChildStrV(id, imgui.Vec2{X: width, Y: height}, childFlags, smoothScrollContainerFlags) {
		current := imgui.ScrollY()
		maxScroll := imgui.ScrollMaxY()
		state.max = maxScroll
		state.target = clampFloat32(state.target, 0, maxScroll)

		if state.active && ui.isManualScrollDrag(current, appliedScroll) {
			state.start = current
			state.current = current
			state.target = current
			state.elapsed = 0
			state.active = false
		}

		if state.active {
			state.current = current
			if state.elapsed < smoothScrollDuration && absFloat32(state.current-state.target) > smoothScrollStopThreshold {
				ui.requestUpdate()
			} else {
				state.current = state.target
				state.start = state.target
				state.elapsed = 0
				state.active = false
			}
		} else {
			state.start = current
			state.current = current
			state.target = current
			state.elapsed = 0
		}

		layout()

		maxScroll = imgui.ScrollMaxY()
		state.max = maxScroll
		state.target = clampFloat32(state.target, 0, maxScroll)
		if ui.pendingScrollY != 0 && !ui.pendingScrollUsed && maxScroll > 0 && imgui.IsWindowHoveredV(imgui.HoveredFlagsChildWindows) {
			nextTarget := clampFloat32(state.target-ui.pendingScrollY*smoothScrollStep(), 0, maxScroll)
			if absFloat32(nextTarget-state.target) > smoothScrollStopThreshold {
				state.current = imgui.ScrollY()
				state.start = state.current
				state.target = nextTarget
				state.elapsed = 0
				state.active = true
				ui.pendingScrollUsed = true
				ui.requestUpdate()
			}
		}
	}

	imgui.EndChild()
}

func (ui *giuUI) isManualScrollDrag(current, appliedScroll float32) bool {
	if ui.pendingScrollY != 0 {
		return false
	}
	if !imgui.IsMouseDown(imgui.MouseButtonLeft) {
		return false
	}
	if !imgui.IsWindowHoveredV(imgui.HoveredFlagsRootAndChildWindows) &&
		!imgui.IsWindowFocusedV(imgui.FocusedFlagsRootAndChildWindows) {
		return false
	}
	return absFloat32(current-appliedScroll) > smoothScrollStopThreshold
}

func (ui *giuUI) smoothScrollState(id string) *smoothScrollState {
	state := ui.smoothScroll[id]
	if state == nil {
		state = &smoothScrollState{}
		ui.smoothScroll[id] = state
	}
	return state
}

func smoothScrollPosition(state *smoothScrollState) float32 {
	deltaTime := imgui.CurrentIO().DeltaTime()
	if deltaTime <= 0 {
		deltaTime = 1.0 / 60.0
	}
	state.elapsed += deltaTime
	progress := clampFloat32(state.elapsed/smoothScrollDuration, 0, 1)
	return state.start + (state.target-state.start)*easeOutCubic(progress)
}

func easeOutCubic(t float32) float32 {
	x := 1 - t
	return 1 - x*x*x
}

func smoothScrollStep() float32 {
	step := imgui.FontSize() * 5
	if step <= 0 {
		return smoothScrollWheelStep
	}
	return step
}

func clampFloat32(value, minValue, maxValue float32) float32 {
	if maxValue < minValue {
		return minValue
	}
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func absFloat32(value float32) float32 {
	if value < 0 {
		return -value
	}
	return value
}

func buildFixedHeightVisibleItems(count int, itemHeight float32, build func(int)) {
	clipper := imgui.NewListClipper()
	defer clipper.Destroy()
	clipper.BeginV(int32(count), itemHeight)

	for clipper.Step() {
		for i := clipper.DisplayStart(); i < clipper.DisplayEnd(); i++ {
			build(int(i))
		}
	}
}

func (ui *giuUI) drawHomePage() {
	g.Child().Border(false).Size(g.Auto, g.Auto).Layout(
		g.Style().SetFontSize(32).To(g.Label("Welcome")),
		g.Label("Use the Download page to search and install Minecraft mods. Use Manage to inspect the selected instance."),
	).Build()
}

func (ui *giuUI) drawDownloadPage() {
	if !ui.minecraftDirValid {
		g.Style().SetColor(g.StyleColorText, color.RGBA{R: 255, G: 196, B: 87, A: 255}).To(
			g.Row(
				ui.iconLabel(iconWarning, "Warning", false, 20),
				g.Label("Select a valid .minecraft folder before downloading mods."),
			),
		).Build()
	}

	g.Row(
		g.InputText(&ui.searchText).
			ID(g.ID("##search-mods-input")).
			Hint("emi").
			Size(-150).
			Flags(g.InputTextFlagsEnterReturnsTrue).
			OnChange(func() {
				if g.IsKeyPressed(g.KeyEnter) {
					go ui.runSearch(false)
				}
			}),
		ui.iconButton(iconSearch, "Search", false, 42, 0, ui.searching, func() {
			go ui.runSearch(false)
		}),
	).Build()

	g.Row(
		g.Combo("Minecraft Version", ui.searchMinecraft, ui.releaseVersions, &ui.releaseVersionIndex).Size(260).OnChange(func() {
			if int(ui.releaseVersionIndex) >= 0 && int(ui.releaseVersionIndex) < len(ui.releaseVersions) {
				ui.searchMinecraft = ui.releaseVersions[ui.releaseVersionIndex]
				ui.downloadStates = nil
				go ui.refreshDownloadStates()
			}
		}),
		g.Combo("Mod Loader", ui.selectedLoader(), ui.modLoaders, &ui.searchLoaderIndex).Size(180).OnChange(func() {
			ui.downloadStates = nil
			go ui.refreshDownloadStates()
		}),
	).Build()

	g.Separator().Build()
	ui.smoothScrollableChild("download-results-scroll", g.Auto, -70, false, func() {
		ui.drawSearchResults()
		ui.triggerLoadMoreOnScrollEnd()
	})
	ui.drawSearchFooter()
}

func (ui *giuUI) drawSearchResults() {
	if ui.searching && len(ui.searchResults) == 0 {
		g.Label("Searching...").Build()
		return
	}
	if len(ui.searchResults) == 0 {
		g.Label("No search results yet.").Build()
		return
	}

	buildFixedHeightVisibleItems(len(ui.searchResults), searchResultRowHeight, ui.drawSearchResult)
}

func (ui *giuUI) drawSearchResult(i int) {
	result := ui.searchResults[i]
	state := ui.stateForResult(i)
	key := state.Key
	if key == "" {
		key = providers.ProjectReferenceFromSearchResult(result)
	}
	installLabel := installButtonLabel(state)
	disabled := state.Disabled || ui.downloadingKeys[key]
	g.Child().ID(g.ID(fmt.Sprintf("search-result-%d", i))).
		Border(true).
		Size(g.Auto, searchResultCardHeight).
		Flags(g.WindowFlagsNoScrollbar | g.WindowFlagsNoScrollWithMouse).
		Layout(g.Custom(func() {
			ui.drawSearchResultCard(i, result, state, key, installLabel, disabled)
		}),
		).Build()
}

func (ui *giuUI) drawSearchResultCard(index int, result appstructs.SearchModResult, state appstructs.ModDownloadButtonState, key string, installLabel string, disabled bool) {
	availableW, availableH := g.GetAvailableRegion()
	if availableW <= 0 || availableH <= 0 {
		return
	}

	if availableW < searchResultIconColumnWidth+searchResultMinTextWidth+searchResultMinActionWidth {
		ui.drawSearchResultText(index, result, availableW, availableH)
		return
	}

	actionW := clampFloat32(availableW-searchResultIconColumnWidth-searchResultMinTextWidth, searchResultMinActionWidth, searchResultActionWidth)
	tableFlags := imgui.TableFlagsSizingStretchProp |
		imgui.TableFlagsNoSavedSettings |
		imgui.TableFlagsNoPadOuterX
	if !imgui.BeginTableV(
		fmt.Sprintf("search-result-card-table-%d", index),
		3,
		tableFlags,
		imgui.Vec2{X: availableW, Y: availableH},
		0,
	) {
		return
	}
	defer imgui.EndTable()

	imgui.TableSetupColumnV("Icon", imgui.TableColumnFlagsWidthFixed|imgui.TableColumnFlagsNoResize, searchResultIconColumnWidth, 0)
	imgui.TableSetupColumnV("Text", imgui.TableColumnFlagsWidthStretch, 1, 0)
	imgui.TableSetupColumnV("Actions", imgui.TableColumnFlagsWidthFixed|imgui.TableColumnFlagsNoResize, actionW, 0)
	imgui.TableNextRowV(imgui.TableRowFlagsNone, availableH)
	imgui.TableNextColumn()
	ui.drawSearchResultIcon(result)
	imgui.TableNextColumn()
	ui.drawSearchResultText(index, result, imgui.ContentRegionAvail().X, availableH)
	imgui.TableNextColumn()
	ui.drawSearchResultActions(result, state, key, installLabel, disabled, availableH, imgui.CursorPos().Y)
}

func (ui *giuUI) drawSearchResultText(index int, result appstructs.SearchModResult, width float32, height float32) {
	start := imgui.CursorPos()
	ui.readOnlyTextInput(fmt.Sprintf("search-title-%d", index), result.Title, width).Build()

	descriptionH := start.Y + height - imgui.CursorPos().Y
	if descriptionH <= 0 {
		return
	}

	ui.smoothScrollableChild(fmt.Sprintf("search-description-%d", index), width, descriptionH, false, func() {
		ui.readOnlyMultilineInput(fmt.Sprintf("search-description-input-%d", index), result.Description, g.Auto, g.Auto).Build()
	})
}

func (ui *giuUI) drawSearchResultIcon(result appstructs.SearchModResult) {
	if tex := ui.modIconTexture(result.IconURL); tex != nil {
		g.Image(tex).Size(searchResultIconSize, searchResultIconSize).OnClick(func() {
			go ui.openVersionsOverlay(result)
		}).Build()
		return
	}

	g.Column(
		ui.iconLabel(platformIcon(result), result.Platform, false, searchResultIconSize),
		g.Event().OnClick(g.MouseButtonLeft, func() {
			go ui.openVersionsOverlay(result)
		}),
	).Build()
}

func (ui *giuUI) modIconTexture(iconURL string) *g.Texture {
	iconURL = strings.TrimSpace(iconURL)
	if iconURL == "" {
		return nil
	}

	entry := ui.modIconCache[iconURL]
	if entry != nil {
		return entry.texture
	}

	ui.modIconCache[iconURL] = &modIconCacheEntry{loading: true}
	go ui.loadModIcon(iconURL)
	return nil
}

func (ui *giuUI) loadModIcon(iconURL string) {
	rgba, err := ui.downloadAndDecodeModIcon(iconURL)
	if err != nil {
		ui.mu.Lock()
		if entry := ui.modIconCache[iconURL]; entry != nil {
			entry.loading = false
			entry.failed = true
			entry.err = err.Error()
		}
		ui.mu.Unlock()
		ui.requestUpdate()
		return
	}

	g.EnqueueNewTextureFromRgba(rgba, func(tex *g.Texture) {
		ui.mu.Lock()
		if entry := ui.modIconCache[iconURL]; entry != nil {
			entry.texture = tex
			entry.loading = false
			entry.failed = false
			entry.err = ""
		}
		ui.mu.Unlock()
		ui.requestUpdate()
	})
	ui.requestUpdate()
}

func (ui *giuUI) downloadAndDecodeModIcon(iconURL string) (*image.RGBA, error) {
	req, err := http.NewRequest(http.MethodGet, iconURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := ui.modIconHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("icon request failed: %s", resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxModIconBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxModIconBytes {
		return nil, fmt.Errorf("icon image exceeds %d bytes", maxModIconBytes)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err == nil {
		return imageToRGBA(img), nil
	}
	if !isWebPIconURL(iconURL) {
		return nil, err
	}

	img, err = decodeWebPFirstFrame(data)
	if err != nil {
		return nil, err
	}
	return imageToRGBA(img), nil
}

func decodeWebPFirstFrame(data []byte) (image.Image, error) {
	if img, err := xwebp.Decode(bytes.NewReader(data)); err == nil {
		return img, nil
	}

	var firstFrame bytes.Buffer
	if err := deanimatorwebp.RenderFirstFrame(bytes.NewReader(data), &firstFrame); err != nil {
		return nil, err
	}
	return xwebp.Decode(bytes.NewReader(firstFrame.Bytes()))
}

func imageToRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	bounds := img.Bounds()
	rgba := image.NewRGBA(bounds)
	draw.Draw(rgba, bounds, img, bounds.Min, draw.Src)
	return rgba
}

func isWebPIconURL(iconURL string) bool {
	parsed, err := url.Parse(iconURL)
	if err != nil {
		return strings.EqualFold(path.Ext(iconURL), ".webp")
	}
	return strings.EqualFold(path.Ext(parsed.Path), ".webp")
}

func (ui *giuUI) drawSearchResultActions(result appstructs.SearchModResult, state appstructs.ModDownloadButtonState, key string, installLabel string, disabled bool, availableH float32, startY float32) {
	g.Row(
		ui.iconLabel(platformIcon(result), result.Platform, false, 18),
		g.Label(result.Platform),
	).Build()
	installY := startY + availableH - imgui.FrameHeight()
	if currentY := imgui.CursorPos().Y; installY < currentY {
		installY = currentY
	}
	imgui.SetCursorPosY(installY)
	g.Row(
		ui.iconLabel(installStateIcon(state), installLabel, false, 18),
		g.Column(
			g.Button(installLabel).ID(g.ID(fmt.Sprintf("%s##install-%s", installLabel, key))).Size(searchResultInstallButtonWidth, 0).Disabled(disabled).OnClick(func() {
				ui.installMod(result, key, state.Status, true)
			}),
			g.Event().OnClick(g.MouseButtonRight, func() {
				if !disabled {
					ui.installMod(result, key, state.Status, false)
				}
			}),
		),
	).Build()
}

func (ui *giuUI) drawSearchFooter() {
	if ui.loadingMore {
		g.Label("Loading more...").Build()
		return
	}
	if len(ui.searchResults) > 0 && !ui.hasMore {
		g.Label("No more results").Build()
	}
}

func (ui *giuUI) triggerLoadMoreOnScrollEnd() {
	if len(ui.searchResults) == 0 || ui.searching || ui.loadingMore || !ui.hasMore || ui.autoLoadingMore {
		return
	}
	maxScroll := imgui.ScrollMaxY()
	if maxScroll <= 0 {
		return
	}
	if maxScroll-imgui.ScrollY() > searchResultRowHeight {
		return
	}
	ui.autoLoadingMore = true
	go ui.runSearch(true)
}

func (ui *giuUI) drawManagePage() {
	g.Row(
		ui.iconLabel(iconListAlt, "Manage", false, 24),
		g.Column(
			g.Style().SetFontSize(24).To(g.Label("Local Mods")),
			g.Label(ui.selectedInstanceLabel()),
		),
		g.Button(refreshLabel(ui.isRefreshingMods)).Disabled(ui.isRefreshingMods).OnClick(func() {
			go ui.refreshSelectedMods()
		}),
	).Build()
	g.Separator().Build()

	if ui.selectedVersion.Name == "" && ui.selectedVersion.ID == "" {
		g.Label("No selected instance.").Build()
		return
	}
	if len(ui.selectedVersion.Mods) == 0 {
		g.Label("No mods found in the selected instance.").Build()
		return
	}

	ui.smoothScrollableChild("manage-mods-scroll", g.Auto, g.Auto, false, func() {
		ui.drawManageModsTable()
	})
}

func (ui *giuUI) drawManageModsTable() {
	flags := imgui.TableFlagsResizable | imgui.TableFlagsBorders | imgui.TableFlagsRowBg
	if !imgui.BeginTableV("manage-mods-table", 4, flags, imgui.Vec2{X: 0, Y: 0}, 0) {
		return
	}
	defer imgui.EndTable()

	imgui.TableSetupColumnV("Mod", imgui.TableColumnFlagsWidthStretch, 2, 0)
	imgui.TableSetupColumnV("Version", imgui.TableColumnFlagsWidthStretch, 1, 0)
	imgui.TableSetupColumnV("File", imgui.TableColumnFlagsWidthStretch, 2, 0)
	imgui.TableSetupColumnV("State", imgui.TableColumnFlagsWidthFixed, 90, 0)
	imgui.TableHeadersRow()

	buildFixedHeightVisibleItems(len(ui.selectedVersion.Mods), manageRowHeight, ui.drawManageModRow)
}

func (ui *giuUI) drawManageModRow(i int) {
	mod := ui.selectedVersion.Mods[i]
	state := "Disabled"
	if mod.Enabled {
		state = "Enabled"
	}
	name := mod.Name
	if name == "" {
		name = mod.ID
	}

	imgui.TableNextRowV(imgui.TableRowFlagsNone, manageRowHeight)
	imgui.TableNextColumn()
	ui.readOnlyTextInput(fmt.Sprintf("manage-mod-name-%d", i), name, g.Auto).Build()
	ui.readOnlyTextInput(fmt.Sprintf("manage-mod-id-%d", i), mod.ID, g.Auto).Build()
	imgui.TableNextColumn()
	ui.readOnlyTextInput(fmt.Sprintf("manage-mod-version-%d", i), emptyDash(mod.Version), g.Auto).Build()
	imgui.TableNextColumn()
	ui.readOnlyTextInput(fmt.Sprintf("manage-mod-file-%d", i), emptyDash(firstNonEmpty(mod.FileName, mod.Path)), g.Auto).Build()
	imgui.TableNextColumn()
	ui.readOnlyTextInput(fmt.Sprintf("manage-mod-state-%d", i), state, g.Auto).Build()
}

func (ui *giuUI) drawFloatingQueue() {
	if !ui.queueState.Active {
		return
	}
	count := ui.queueState.Pending + ui.queueState.Running
	text := fmt.Sprintf("Queue: %d", count)
	if count <= 1 {
		text = "Downloading"
	}
	g.Separator().Build()
	g.Style().SetColor(g.StyleColorText, color.RGBA{R: 90, G: 190, B: 255, A: 255}).To(
		g.Row(
			ui.iconLabel(iconFileDownload, "Download", false, 20),
			g.Label(text),
		),
	).Build()
}

func (ui *giuUI) drawPopups() {
	if ui.showVersionsPopup {
		ui.showVersionsPopup = false
		g.OpenPopup("Mod Versions")
	}
	g.PopupModal("Mod Versions").Layout(
		g.Custom(ui.drawVersionsPopup),
	).Build()

	if ui.showQueuePopup {
		ui.showQueuePopup = false
		g.OpenPopup("Download Queue")
	}
	g.PopupModal("Download Queue").Layout(
		g.Custom(ui.drawDownloadQueuePopup),
	).Build()

	if ui.confirmInstallOpen {
		ui.confirmInstallOpen = false
		g.OpenPopup("Confirm Install")
	}
	g.PopupModal("Confirm Install").Layout(
		g.Custom(ui.drawConfirmPopup),
	).Build()

	if ui.snackbarText != "" && time.Now().Before(ui.snackbarUntil) {
		g.Separator().Build()
		colorValue := color.RGBA{R: 94, G: 210, B: 137, A: 255}
		if ui.snackbarColor == "error" {
			colorValue = color.RGBA{R: 255, G: 126, B: 126, A: 255}
		}
		g.Style().SetColor(g.StyleColorText, colorValue).To(g.Label(ui.snackbarText).Wrapped(true)).Build()
	} else if ui.snackbarText != "" {
		ui.snackbarText = ""
	}
}

func (ui *giuUI) drawVersionsPopup() {
	title := "Mod Versions"
	if ui.selectedMod != nil && ui.selectedMod.Title != "" {
		title = ui.selectedMod.Title
	}
	g.Style().SetFontSize(22).To(g.Label(title)).Build()
	g.Separator().Build()
	if ui.loadingVersions {
		g.Label("Loading versions...").Build()
		return
	}
	if len(ui.matchingVersions) == 0 {
		g.Label("No matching versions.").Build()
		ui.iconButton(iconClose, "Close", false, 34, 0, false, g.CloseCurrentPopup).Build()
		return
	}
	ui.smoothScrollableChild("mod-versions-scroll", 640, 360, true, ui.drawProjectVersionsTable)
	g.Row(
		ui.iconButton(iconClose, "Close", false, 34, 0, false, g.CloseCurrentPopup),
	).Build()
}

func (ui *giuUI) drawProjectVersionsTable() {
	flags := imgui.TableFlagsSizingStretchProp |
		imgui.TableFlagsNoSavedSettings |
		imgui.TableFlagsNoPadOuterX
	if !imgui.BeginTableV("mod-versions-table", 1, flags, imgui.Vec2{X: 0, Y: 0}, 0) {
		return
	}
	defer imgui.EndTable()

	imgui.TableSetupColumnV("Version", imgui.TableColumnFlagsWidthStretch, 1, 0)
	buildFixedHeightVisibleItems(len(ui.matchingVersions), versionRowHeight, ui.drawProjectVersionRow)
}

func (ui *giuUI) drawProjectVersionRow(i int) {
	v := ui.matchingVersions[i]
	label := firstNonEmpty(v.FileName, v.Name, v.Version, v.ID)
	imgui.TableNextRowV(imgui.TableRowFlagsNone, versionRowHeight)
	imgui.TableNextColumn()
	g.Label(label).Wrapped(false).Build()
}

func (ui *giuUI) drawDownloadQueuePopup() {
	g.Style().SetFontSize(22).To(g.Label("Download Queue")).Build()
	g.Separator().Build()

	if len(ui.queueState.Items) == 0 {
		g.Label("No queued downloads.").Build()
		ui.iconButton(iconClose, "Close", false, 34, 0, false, g.CloseCurrentPopup).Build()
		return
	}

	ui.smoothScrollableChild("download-queue-scroll", 720, 360, true, ui.drawDownloadQueueTable)
	g.Row(
		ui.iconButton(iconClose, "Close", false, 34, 0, false, g.CloseCurrentPopup),
	).Build()
}

func (ui *giuUI) drawDownloadQueueTable() {
	flags := imgui.TableFlagsSizingStretchProp |
		imgui.TableFlagsNoSavedSettings |
		imgui.TableFlagsNoPadOuterX
	if !imgui.BeginTableV("download-queue-table", 3, flags, imgui.Vec2{X: 0, Y: 0}, 0) {
		return
	}
	defer imgui.EndTable()

	imgui.TableSetupColumnV("Task", imgui.TableColumnFlagsWidthStretch, 1, 0)
	imgui.TableSetupColumnV("Status", imgui.TableColumnFlagsWidthFixed|imgui.TableColumnFlagsNoResize, 100, 0)
	imgui.TableSetupColumnV("Cancel", imgui.TableColumnFlagsWidthFixed|imgui.TableColumnFlagsNoResize, 44, 0)
	buildFixedHeightVisibleItems(len(ui.queueState.Items), queueRowHeight, ui.drawDownloadQueueRow)
}

func (ui *giuUI) drawDownloadQueueRow(i int) {
	item := ui.queueState.Items[i]
	title := firstNonEmpty(item.Title, item.FileName, item.VersionID, item.ID)
	meta := queueItemMeta(item)

	imgui.TableNextRowV(imgui.TableRowFlagsNone, queueRowHeight)
	imgui.TableNextColumn()
	ui.readOnlyTextInput(fmt.Sprintf("queue-title-%d", i), title, g.Auto).Build()
	if meta != "" {
		ui.readOnlyTextInput(fmt.Sprintf("queue-meta-%d", i), meta, g.Auto).Build()
	}

	imgui.TableNextColumn()
	g.Label(queueStatusLabel(item.Status)).Build()

	imgui.TableNextColumn()
	ui.iconButtonWithID(iconClose, "Cancel", fmt.Sprintf("queue-cancel-%s", item.ID), false, 34, 0, !item.Cancelable, func() {
		go ui.cancelDownload(item.ID)
	}).Build()
}

func (ui *giuUI) drawConfirmPopup() {
	title := "Replace installed mod?"
	body := "This will archive the existing jar and download the selected file."
	if ui.confirmStatus == "conflict" {
		title = "Download from another source?"
		body = "A matching local mod from a different source exists. Continue only if you want to replace it."
	}
	g.Style().SetFontSize(20).To(g.Label(title)).Build()
	g.Label(body).Wrapped(true).Build()
	g.Row(
		ui.iconButton(iconClose, "Cancel", false, 34, 0, false, g.CloseCurrentPopup),
		ui.iconButton(iconCheck, "Confirm", false, 34, 0, false, func() {
			result := ui.confirmResult
			key := ui.confirmKey
			ui.confirmResult = appstructs.SearchModResult{}
			ui.confirmKey = ""
			ui.confirmStatus = ""
			g.CloseCurrentPopup()
			go ui.doInstall(result, key)
		}),
	).Build()
}

func (ui *giuUI) chooseMinecraftDir() {
	result := ui.app.ChooseMinecraftDir()
	if result == "" {
		return
	}
	ui.mu.Lock()
	ui.minecraftDir = result
	ui.minecraftDirValid = ui.app.ValidateMinecraftDir()
	ui.mu.Unlock()
	ui.refreshVersions(true)
	ui.requestUpdate()
}

func (ui *giuUI) refreshVersions(force bool) {
	ui.mu.Lock()
	ui.isRefreshingVersions = true
	ui.mu.Unlock()

	var versions []mcstructs.VersionInfo
	if force {
		versions = ui.app.RefreshVersions()
	} else {
		versions = ui.app.GetVersions()
	}

	names := make([]string, 0, len(versions))
	for _, version := range versions {
		if !validMinecraftInstance(version) {
			continue
		}
		name := firstNonEmpty(version.Name, version.ID)
		if name != "" {
			names = append(names, name)
		}
	}

	ui.mu.Lock()
	ui.versionNames = names
	ui.isRefreshingVersions = false
	if ui.selectedInstanceName != "" && !contains(names, ui.selectedInstanceName) {
		ui.selectedInstanceName = ""
	}
	ui.mu.Unlock()

	ui.requestUpdate()
}

func (ui *giuUI) refreshSelectedMods() {
	ui.mu.Lock()
	ui.isRefreshingMods = true
	ui.mu.Unlock()
	version := ui.app.RefreshSelectedVersionMods()
	ui.mu.Lock()
	ui.applySelectedVersionLocked(version)
	ui.isRefreshingMods = false
	ui.mu.Unlock()
	ui.refreshDownloadStates()
	ui.requestUpdate()
}

func (ui *giuUI) selectInstance(versionName string) {
	ui.mu.Lock()
	ui.isSelectingInstance = true
	ui.mu.Unlock()
	ui.requestUpdate()

	version := ui.app.SelectVersion(versionName)
	if !validMinecraftInstance(version) {
		panic("select instance failed: invalid minecraft version or mod loader")
	}
	ui.mu.Lock()
	ui.applySelectedVersionLocked(version)
	ui.isSelectingInstance = false
	ui.mu.Unlock()
	ui.refreshDownloadStates()
	ui.requestUpdate()
}

func (ui *giuUI) applySelectedVersion(version mcstructs.VersionInfo) {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	ui.applySelectedVersionLocked(version)
}

func (ui *giuUI) applySelectedVersionLocked(version mcstructs.VersionInfo) {
	if version.Name == "" && version.ID == "" {
		ui.selectedVersion = mcstructs.VersionInfo{}
		ui.selectedInstanceName = ""
		return
	}
	if !validMinecraftInstance(version) {
		panic("apply selected version failed: invalid minecraft version or mod loader")
	}
	if version.Name != "" || version.ID != "" {
		ui.selectedVersion = version
		ui.selectedInstanceName = firstNonEmpty(version.Name, version.ID)
	}
	if version.MinecraftVersion != "" {
		ui.searchMinecraft = version.MinecraftVersion
		if !contains(ui.releaseVersions, version.MinecraftVersion) {
			ui.releaseVersions = append([]string{version.MinecraftVersion}, ui.releaseVersions...)
		}
		ui.releaseVersionIndex = indexOf(ui.releaseVersions, ui.searchMinecraft)
	}
	if version.ModLoader != "" {
		idx := indexFold(ui.modLoaders, version.ModLoader)
		if idx >= 0 {
			ui.searchLoaderIndex = idx
		}
	}
}

func (ui *giuUI) runSearch(appendResults bool) {
	ui.mu.Lock()
	if appendResults && (ui.searching || ui.loadingMore || !ui.hasMore) {
		ui.mu.Unlock()
		return
	}
	requestID := fmt.Sprintf("%d", time.Now().UnixNano())
	offset := 0
	if appendResults {
		offset = ui.nextSearchOffset
		ui.loadingMore = true
	} else {
		ui.searchResults = nil
		ui.downloadStates = nil
		ui.autoLoadingMore = false
		ui.nextSearchOffset = 0
		ui.hasMore = true
		ui.searching = true
	}
	ui.activeSearchID = requestID
	query := ui.searchText
	minecraftVersion := ui.searchMinecraft
	modLoader := ui.selectedLoader()
	limit := ui.searchPageSize
	ui.mu.Unlock()
	ui.requestUpdate()

	ui.app.SearchMods(appstructs.SearchModsRequest{
		RequestID: requestID,
		Query:     query,
		Version:   minecraftVersion,
		ModLoader: modLoader,
		Offset:    offset,
		Limit:     limit,
	})

	ui.mu.Lock()
	if ui.activeSearchID == requestID {
		ui.nextSearchOffset = offset + limit
		ui.autoLoadingMore = false
		if appendResults {
			ui.loadingMore = false
		} else {
			ui.searching = false
		}
	}
	ui.mu.Unlock()
	ui.requestUpdate()
}

func (ui *giuUI) handleSearchUpdate(update appstructs.SearchModsUpdate) {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if update.RequestID != ui.activeSearchID {
		return
	}
	if update.Append {
		ui.searchResults = mergeAppendResults(ui.searchResults, update.Results)
		ui.loadingMore = update.Loading
	} else {
		ui.searchResults = update.Results
		ui.searching = update.Loading
	}
	ui.hasMore = len(update.Results) >= ui.searchPageSize
	if !update.Loading {
		ui.autoLoadingMore = false
	}
	if !update.Loading {
		go ui.refreshDownloadStates()
	}
}

func (ui *giuUI) refreshDownloadStates() {
	ui.mu.Lock()
	if ui.searching || ui.loadingMore {
		ui.mu.Unlock()
		return
	}
	results := append([]appstructs.SearchModResult(nil), ui.searchResults...)
	minecraftVersion := ui.searchMinecraft
	modLoader := ui.selectedLoader()
	ui.mu.Unlock()

	states := ui.app.GetDownloadStates(appstructs.DownloadStatesRequest{
		Results:          results,
		MinecraftVersion: minecraftVersion,
		ModLoader:        modLoader,
	})

	ui.mu.Lock()
	ui.downloadStates = states
	ui.mu.Unlock()
	ui.requestUpdate()
}

func (ui *giuUI) installMod(result appstructs.SearchModResult, key string, status string, confirm bool) {
	if key == "" || ui.downloadingKeys[key] {
		return
	}
	if confirm && (status == "update" || status == "conflict") {
		ui.confirmStatus = status
		ui.confirmResult = result
		ui.confirmKey = key
		ui.confirmInstallOpen = true
		return
	}
	go ui.doInstall(result, key)
}

func (ui *giuUI) doInstall(result appstructs.SearchModResult, key string) {
	ui.mu.Lock()
	if ui.downloadingKeys[key] {
		ui.mu.Unlock()
		return
	}
	ui.downloadingKeys[key] = true
	minecraftVersion := ui.searchMinecraft
	modLoader := ui.selectedLoader()
	ui.mu.Unlock()
	ui.requestUpdate()

	res := ui.app.QueueModDownload(appstructs.ModDownloadRequest{
		ProjectID:        key,
		Result:           result,
		MinecraftVersion: minecraftVersion,
		ModLoader:        modLoader,
	})
	if res.Skipped {
		ui.showSnackbar(downloadSkipMessage(res.Reason), "error")
	} else {
		ui.showSnackbar("Download queued.", "success")
	}

	ui.mu.Lock()
	delete(ui.downloadingKeys, key)
	ui.mu.Unlock()
	ui.refreshDownloadStates()
	ui.requestUpdate()
}

func (ui *giuUI) openVersionsOverlay(result appstructs.SearchModResult) {
	ui.mu.Lock()
	ui.selectedMod = &result
	ui.matchingVersions = nil
	ui.loadingVersions = true
	ui.showVersionsPopup = true
	minecraftVersion := ui.searchMinecraft
	modLoader := ui.selectedLoader()
	ui.mu.Unlock()
	ui.requestUpdate()

	versions := ui.app.ListMatchingProjectVersions(result, minecraftVersion, modLoader)
	sort.SliceStable(versions, func(i, j int) bool {
		return versions[i].PublishedAt > versions[j].PublishedAt
	})

	ui.mu.Lock()
	ui.matchingVersions = versions
	ui.loadingVersions = false
	ui.mu.Unlock()
	ui.requestUpdate()
}

func (ui *giuUI) showSnackbar(text string, colorName string) {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	ui.snackbarText = text
	ui.snackbarColor = colorName
	ui.snackbarUntil = time.Now().Add(3 * time.Second)
}

func (ui *giuUI) cancelDownload(id string) {
	if !ui.app.CancelDownload(id) {
		ui.showSnackbar("Download could not be canceled.", "error")
		ui.requestUpdate()
		return
	}
	ui.mu.Lock()
	ui.queueState = ui.app.GetDownloadQueueState()
	ui.mu.Unlock()
	ui.showSnackbar("Download canceled.", "success")
	go ui.refreshDownloadStates()
	ui.requestUpdate()
}

func (ui *giuUI) selectedLoader() string {
	if int(ui.searchLoaderIndex) >= 0 && int(ui.searchLoaderIndex) < len(ui.modLoaders) {
		return ui.modLoaders[ui.searchLoaderIndex]
	}
	return "Fabric"
}

func (ui *giuUI) readOnlyTextInput(id string, value string, width float32) g.Widget {
	content := value
	return transparentReadOnlyInputStyle().To(
		g.InputText(&content).
			ID(g.ID("##" + id)).
			Size(width).
			Flags(g.InputTextFlagsReadOnly | g.InputTextFlagsNoHorizontalScroll),
	)
}

func (ui *giuUI) readOnlyMultilineInput(id string, value string, width float32, height float32) g.Widget {
	content := value
	return transparentReadOnlyInputStyle().To(
		g.InputTextMultiline(&content).
			ID(g.ID("##"+id)).
			Size(width, height).
			Flags(g.InputTextFlagsReadOnly | g.InputTextFlagsWordWrap),
	)
}

func transparentReadOnlyInputStyle() *g.StyleSetter {
	transparent := color.RGBA{}
	return g.Style().
		SetColor(g.StyleColorFrameBg, transparent).
		SetColor(g.StyleColorFrameBgHovered, transparent).
		SetColor(g.StyleColorFrameBgActive, transparent).
		SetColor(g.StyleColorBorder, transparent).
		SetColor(g.StyleColorBorderShadow, transparent).
		SetStyleFloat(g.StyleVarFrameBorderSize, 0).
		SetStyle(g.StyleVarFramePadding, 0, 0)
}

func (ui *giuUI) iconLabel(glyph string, fallback string, outlined bool, size float32) g.Widget {
	font := ui.materialIconFont(outlined)
	if font == nil {
		return g.Label(fallback)
	}
	return g.Style().SetFont(font).SetFontSize(size).To(g.Label(glyph))
}

func (ui *giuUI) iconButton(glyph string, fallback string, outlined bool, width float32, height float32, disabled bool, onClick func()) g.Widget {
	return ui.iconButtonWithID(glyph, fallback, "", outlined, width, height, disabled, onClick)
}

func (ui *giuUI) iconButtonWithID(glyph string, fallback string, id string, outlined bool, width float32, height float32, disabled bool, onClick func()) g.Widget {
	font := ui.materialIconFont(outlined)
	label := glyph
	if font == nil {
		label = fallback
	}
	button := g.Button(label).Size(width, height).Disabled(disabled).OnClick(onClick)
	if id != "" {
		button = button.ID(g.ID(id))
	}
	if font == nil {
		return button
	}
	return g.Style().SetFont(font).SetFontSize(18).To(button)
}

func (ui *giuUI) materialIconFont(outlined bool) *g.FontInfo {
	if outlined && ui.materialIconsOutlined != nil {
		return ui.materialIconsOutlined
	}
	return ui.materialIcons
}

func (ui *giuUI) stateForResult(index int) appstructs.ModDownloadButtonState {
	if index >= 0 && index < len(ui.downloadStates) {
		return ui.downloadStates[index]
	}
	result := ui.searchResults[index]
	return appstructs.ModDownloadButtonState{
		Key:    providers.ProjectReferenceFromSearchResult(result),
		Status: "new",
		Icon:   "mdi-download",
		Color:  "primary",
	}
}

func (ui *giuUI) selectedInstanceLabel() string {
	name := firstNonEmpty(ui.selectedVersion.Name, ui.selectedVersion.ID)
	if name == "" {
		return ""
	}
	parts := []string{name}
	if ui.selectedVersion.MinecraftVersion != "" {
		parts = append(parts, ui.selectedVersion.MinecraftVersion)
	}
	if ui.selectedVersion.ModLoader != "" {
		parts = append(parts, ui.selectedVersion.ModLoader)
	}
	return strings.Join(parts, " / ")
}

func (ui *giuUI) downloadQueueButtonLabel() string {
	count := ui.queueState.Pending + ui.queueState.Running
	if count <= 0 {
		return "Download Queue"
	}
	return fmt.Sprintf("Download Queue (%d)", count)
}

func pageLabel(p page, current page) string {
	labels := map[page]string{
		pageHome:     "Home",
		pageDownload: "Download",
		pageManage:   "Manage",
	}
	label := labels[p]
	if p == current {
		return "> " + label
	}
	return label
}

func queueStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return "Downloading"
	case "pending":
		return "Pending"
	default:
		return emptyDash(status)
	}
}

func searchButtonLabel(searching bool) string {
	if searching {
		return "Searching..."
	}
	return "Search"
}

func refreshLabel(refreshing bool) string {
	if refreshing {
		return "Refreshing..."
	}
	return "Refresh"
}

func installButtonLabel(state appstructs.ModDownloadButtonState) string {
	switch state.Status {
	case "installed":
		return "Installed"
	case "update":
		return "Update"
	case "conflict":
		return "Replace"
	default:
		return "Download"
	}
}

func installStateIcon(state appstructs.ModDownloadButtonState) string {
	switch state.Status {
	case "installed":
		return iconCheck
	case "update":
		return iconArrowUpward
	default:
		return iconFileDownload
	}
}

func queueItemMeta(item appstructs.DownloadQueueItem) string {
	parts := make([]string, 0, 4)
	if item.FileName != "" {
		parts = append(parts, item.FileName)
	}
	if item.Platform != "" {
		parts = append(parts, item.Platform)
	}
	if item.MinecraftVersion != "" {
		parts = append(parts, item.MinecraftVersion)
	}
	if item.ModLoader != "" {
		parts = append(parts, item.ModLoader)
	}
	return strings.Join(parts, " / ")
}

func platformIcon(result appstructs.SearchModResult) string {
	switch strings.ToLower(strings.TrimSpace(result.Platform)) {
	case "modrinth":
		return iconEco
	case "curseforge":
		return iconInventory
	default:
		return iconInventory
	}
}

func downloadSkipMessage(reason string) string {
	switch reason {
	case "invalid request":
		return "Invalid download request."
	case "no matching version":
		return "No matching mod version."
	case "missing download url":
		return "The selected version has no download URL."
	case "no selected version":
		return "No Minecraft instance is selected."
	default:
		return "Download could not be queued."
	}
}

func modIDFromResult(result appstructs.SearchModResult) string {
	id := result.ID
	if strings.Contains(id, ":") {
		parts := strings.SplitN(id, ":", 2)
		return parts[1]
	}
	return id
}

func mergeAppendResults(existing, next []appstructs.SearchModResult) []appstructs.SearchModResult {
	out := append([]appstructs.SearchModResult(nil), existing...)
	seen := make(map[string]bool, len(existing)+len(next))
	for _, result := range out {
		seen[result.ID] = true
	}
	for _, result := range next {
		if seen[result.ID] {
			continue
		}
		out = append(out, result)
		seen[result.ID] = true
	}
	return out
}

func indexOf(items []string, value string) int32 {
	for i, item := range items {
		if item == value {
			return int32(i)
		}
	}
	return 0
}

func indexFold(items []string, value string) int32 {
	for i, item := range items {
		if strings.EqualFold(item, value) {
			return int32(i)
		}
	}
	return -1
}

func contains(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func emptyDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

func shortVersionName(value string) string {
	if value == "" {
		return "-"
	}
	if len(value) <= 12 {
		return value
	}
	return value[:12]
}
