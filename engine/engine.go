// Package engine drives a headed Chromium running music.apple.com via CDP. The
// window stays mostly offscreen through the first full playback initialization,
// then minimizes. All player operations go through window.MusicKit.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/dom"
	cdpnetwork "github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

type Track struct {
	ID, Title, Artist, Album string
	Kind                     string // song | album | playlist | artist
	CatalogID                string // corresponding catalog resource for a library item
	Library                  bool
	Restricted, Explicit     bool
	Unavailable              bool // MusicKit could not load this queue item
	Duration                 time.Duration
	Art                      string // artwork URL template with {w}/{h} placeholders
}

type State struct {
	Authed         bool // false once the Apple Music session is gone
	Playing        bool
	Initializing   bool
	DialogOpen     bool
	BrowserVisible bool
	WebSettings    bool // let Apple Music decide availability for each song
	ProfileFilter  *bool
	QueueFilter    *bool
	Pos, Dur       time.Duration
	Volume         int // 0..100
	Shuffle        bool
	Repeat         int // 0 off, 1 one, 2 all
	Now            Track
	Queue          []Track
	QueuePos       int
	EQ             bool   // the Web Audio EQ graph is attached to the current <audio> element
	Err            string // last swallowed action rejection, read-and-clear
}

type SearchResults struct {
	Songs, Albums, Playlists, Artists, Recent []Track
	Next                                      map[string]string // continuation by singular resource kind
}

type windowController interface {
	show(context.Context) error
	parkOffscreen(context.Context) error
	ensurePlayable(context.Context) error
	minimize(context.Context) error
}

type cdpWindowController struct{}

type Engine struct {
	mu         sync.Mutex
	ctx        context.Context
	cancels    []context.CancelFunc
	park       bool
	primed     bool
	windows    windowController
	restricted atomic.Bool
}

func profileDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(home, ".config", "amtui", "chrome")
	return d, os.MkdirAll(d, 0o755)
}

func launch(dir string, visible bool) (context.Context, []context.CancelFunc) {
	return launchContext(context.Background(), dir, visible)
}

// chromedp v0.16 logs this notification as an error. It changes no node
// data. Check for actual dialogs in the page and keep other errors intact.
func browserErrors(printf func(string, ...any)) chromedp.ContextOption {
	return chromedp.WithErrorf(func(format string, args ...any) {
		if format == "unhandled node event %T" && len(args) == 1 {
			if _, ok := args[0].(*dom.EventTopLayerElementsUpdated); ok {
				return
			}
		}
		printf("ERROR: "+format, args...)
	})
}

func launchContext(parent context.Context, dir string, visible bool) (context.Context, []context.CancelFunc) {
	opts := []chromedp.ExecAllocatorOption{
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.UserDataDir(dir),
		chromedp.Flag("autoplay-policy", "no-user-gesture-required"),
		chromedp.Flag("hide-crash-restore-bubble", true),
		chromedp.Flag("disable-session-crashed-bubble", true),
		// The browser stays headed and normal through initial playback setup,
		// then minimizes. Keep Chrome from throttling its background page.
		chromedp.Flag("disable-background-timer-throttling", true),
		chromedp.Flag("disable-backgrounding-occluded-windows", true),
		chromedp.Flag("disable-renderer-backgrounding", true),
		chromedp.Flag("disable-ipc-flooding-protection", true),
		chromedp.Flag("disable-features", "IntensiveWakeUpThrottling"),
	}
	if p := browserPath(); p != "" {
		opts = append(opts, chromedp.ExecPath(p))
	}
	if os.Getenv("AMTUI_DEBUG") != "" {
		opts = append(opts, chromedp.Flag("auto-open-devtools-for-tabs", true))
	}
	if !visible {
		// Headed window, not true headless — headless has no audio output and
		// unreliable Widevine. macOS clamps the offscreen position to leave a
		// narrow strip visible; open() reapplies normal offscreen bounds via CDP.
		opts = append(opts,
			chromedp.Flag("window-position", "-32000,-32000"),
			chromedp.Flag("window-size", "1000,700"),
		)
	}
	actx, acancel := chromedp.NewExecAllocator(parent, opts...)
	ctx, ccancel := chromedp.NewContext(actx, browserErrors(log.Printf))
	return ctx, []context.CancelFunc{ccancel, acancel}
}

func closeAll(cancels []context.CancelFunc) {
	for _, c := range cancels {
		c()
	}
}

func open(parent context.Context, dir string, visible bool) (context.Context, []context.CancelFunc, error) {
	ctx, cancels := launchContext(parent, dir, visible)
	if err := chromedp.Run(ctx, chromedp.Navigate("https://music.apple.com/")); err != nil {
		closeAll(cancels)
		return nil, nil, fmt.Errorf("launching browser: %w (install Google Chrome — or Microsoft Edge on Windows — or set AMTUI_CHROME to the browser binary)", err)
	}
	if !visible {
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := newWindowController(browserPID(ctx)).parkOffscreen(tctx)
		cancel()
		if err != nil {
			closeAll(cancels)
			return nil, nil, fmt.Errorf("parking browser window: %w", err)
		}
	}
	return ctx, cancels, nil
}

func parkedWindowBounds() *cdpbrowser.Bounds {
	return &cdpbrowser.Bounds{
		Left:        -32000,
		Top:         -32000,
		Width:       1000,
		Height:      700,
		WindowState: cdpbrowser.WindowStateNormal,
	}
}

func minimizedWindowBounds() *cdpbrowser.Bounds {
	return &cdpbrowser.Bounds{WindowState: cdpbrowser.WindowStateMinimized}
}

// setWindowBounds is a var so window controller tests can watch what bounds a
// platform asks for without a real browser.
var setWindowBounds = func(ctx context.Context, b *cdpbrowser.Bounds) error {
	return chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		id, _, err := cdpbrowser.GetWindowForTarget().Do(ctx)
		if err != nil {
			return err
		}
		return cdpbrowser.SetWindowBounds(id, b).Do(ctx)
	}))
}

// parkOffscreen keeps the headed browser playable while moving almost all of
// its normal window outside the visible desktop.
func parkOffscreen(ctx context.Context) error {
	return setWindowBounds(ctx, parkedWindowBounds())
}

func minimizeWindow(ctx context.Context) error {
	return setWindowBounds(ctx, minimizedWindowBounds())
}

func playableWindowBounds(current *cdpbrowser.Bounds, park bool) *cdpbrowser.Bounds {
	if current == nil || current.WindowState != cdpbrowser.WindowStateMinimized {
		return nil
	}
	if park {
		return parkedWindowBounds()
	}
	return &cdpbrowser.Bounds{WindowState: cdpbrowser.WindowStateNormal}
}

// ensurePlayableWindow restores a minimized browser for initial playback or
// emergency recovery. Normal windows are left exactly where they are.
func ensurePlayableWindow(ctx context.Context, park bool) error {
	return chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		id, current, err := cdpbrowser.GetWindowForTarget().Do(ctx)
		if err != nil {
			return err
		}
		desired := playableWindowBounds(current, park)
		if desired == nil {
			return nil
		}
		return cdpbrowser.SetWindowBounds(id, desired).Do(ctx)
	}))
}

func (cdpWindowController) show(ctx context.Context) error {
	if err := ensurePlayableWindow(ctx, false); err != nil {
		return err
	}
	if err := setWindowBounds(ctx, &cdpbrowser.Bounds{
		Left: 80, Top: 80, Width: 1000, Height: 700, WindowState: cdpbrowser.WindowStateNormal,
	}); err != nil {
		return err
	}
	return chromedp.Run(ctx, page.BringToFront())
}

// ToggleBrowser exposes the same authenticated tab so the user can respond
// to Apple Music prompts. State polling must leave it alone until hidden.
func (e *Engine) ToggleBrowser() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	defer cancel()
	w := e.windowController()
	if e.park {
		if err := w.show(ctx); err != nil {
			return fmt.Errorf("show browser: %w", err)
		}
	} else if err := w.parkOffscreen(ctx); err != nil {
		return fmt.Errorf("hide browser: %w", err)
	}
	e.park, e.primed = !e.park, false
	return nil
}

func (cdpWindowController) parkOffscreen(ctx context.Context) error {
	return parkOffscreen(ctx)
}

func (cdpWindowController) ensurePlayable(ctx context.Context) error {
	return ensurePlayableWindow(ctx, true)
}

func (cdpWindowController) minimize(ctx context.Context) error {
	return minimizeWindow(ctx)
}

func (e *Engine) windowController() windowController {
	if e.windows != nil {
		return e.windows
	}
	return cdpWindowController{}
}

func (e *Engine) parkOffscreenLocked() error {
	tctx, cancel := context.WithTimeout(e.ctx, 750*time.Millisecond)
	defer cancel()
	return e.windowController().parkOffscreen(tctx)
}

func (e *Engine) ensurePlayableLocked() error {
	tctx, cancel := context.WithTimeout(e.ctx, 750*time.Millisecond)
	defer cancel()
	return e.windowController().ensurePlayable(tctx)
}

func (e *Engine) minimizeLocked() error {
	tctx, cancel := context.WithTimeout(e.ctx, 750*time.Millisecond)
	defer cancel()
	return e.windowController().minimize(tctx)
}

func (e *Engine) prepareReloadLocked() error {
	if !e.park {
		return nil
	}
	e.primed = false
	if err := e.parkOffscreenLocked(); err != nil {
		return fmt.Errorf("reload: restoring browser window offscreen: %w", err)
	}
	return nil
}

func (e *Engine) updateWindowLifecycleLocked(engineReady, hiddenStall bool) {
	if !e.park {
		return
	}
	if e.primed && hiddenStall {
		if e.ensurePlayableLocked() == nil {
			e.primed = false
		}
		return
	}
	if !e.primed && engineReady {
		if e.minimizeLocked() == nil {
			e.primed = true
		}
	}
}

func poll(ctx context.Context, expr string, timeout time.Duration, what string) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var ok bool
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := chromedp.Run(tctx, chromedp.Evaluate(expr, &ok))
		cancel()
		if err == nil && ok {
			return nil
		}
		time.Sleep(700 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s", what)
}

const mkReady = `typeof MusicKit !== 'undefined' && !!MusicKit.getInstance()`
const mkAuthorized = mkReady + ` && MusicKit.getInstance().isAuthorized === true`
const mkSignedOut = mkReady + ` && MusicKit.getInstance().isAuthorized !== true`

func useWebSettings() bool { return os.Getenv("AMTUI_WEB_SETTINGS") != "0" }

func configurePlayer(ctx context.Context) error {
	if useWebSettings() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.Evaluate(configurePlayerJS, nil)); err != nil {
		return fmt.Errorf("configuring MusicKit: %w", err)
	}
	return nil
}

// Connect launches the mostly-offscreen browser and, if the session is
// missing, walks the user through a visible login window. status receives
// progress messages.
func Connect(status func(string)) (*Engine, error) {
	return ConnectContext(context.Background(), status)
}

// ConnectContext ties both the initial browser and the interactive sign-in to parent.
func ConnectContext(parent context.Context, status func(string)) (*Engine, error) {
	dir, err := profileDir()
	if err != nil {
		return nil, err
	}
	status("launching browser…")
	// AMTUI_DEBUG=1 keeps the browser visible with DevTools for live poking
	visible := os.Getenv("AMTUI_DEBUG") != ""
	ctx, cancels, err := open(parent, dir, visible)
	if err != nil {
		return nil, err
	}
	status("loading music.apple.com…")
	if err := poll(ctx, mkReady, 90*time.Second, "music.apple.com"); err != nil {
		closeAll(cancels)
		return nil, err
	}
	var authed bool
	_ = chromedp.Run(ctx, chromedp.Evaluate(mkAuthorized, &authed))
	if !authed {
		closeAll(cancels)
		status("login required — sign in to Apple Music in the browser window")
		vctx, vcancels, err := open(parent, dir, true)
		if err != nil {
			return nil, err
		}
		if err := poll(vctx, mkAuthorized, 5*time.Minute, "login"); err != nil {
			closeAll(vcancels)
			return nil, err
		}
		// Keep the browser that just authenticated. Closing it and reopening
		// the profile can race Chromium's on-disk session flush, leaving
		// the fresh instance signed out.
		// Parking this window keeps the live session and lands in the same
		// hidden state.
		if !visible {
			status("login detected — parking browser…")
			pctx, pcancel := context.WithTimeout(vctx, 5*time.Second)
			err = newWindowController(browserPID(vctx)).parkOffscreen(pctx)
			pcancel()
			if err != nil {
				closeAll(vcancels)
				return nil, fmt.Errorf("parking browser window: %w", err)
			}
		}
		ctx, cancels = vctx, vcancels
	}
	if err := configurePlayer(ctx); err != nil {
		closeAll(cancels)
		return nil, err
	}
	status("connected")
	e := &Engine{
		ctx:     ctx,
		cancels: cancels,
		park:    !visible,
		windows: newWindowController(browserPID(ctx)),
	}
	e.watchRestrictions()
	return e, nil
}

func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.cancels) == 0 {
		return
	}
	// Give Chrome a chance to persist the web profile, including any choices
	// just made in the browser. The allocator cancels a hung process on timeout.
	if e.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
		_ = chromedp.Cancel(ctx)
		cancel()
	}
	closeAll(e.cancels)
	e.cancels = nil
}

func awaitPromise(p *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams {
	return p.WithAwaitPromise(true)
}

// do runs fire-and-forget JS; the snippet must end with `return true`.
func (e *Engine) do(js string, opts ...chromedp.EvaluateOption) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.park && !e.primed {
		_ = e.ensurePlayableLocked()
	}
	tctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	var ok bool
	return chromedp.Run(tctx, chromedp.Evaluate(js, &ok, append(opts, awaitPromise)...))
}

// evalJSON runs JS returning a JSON string and unmarshals it into out.
func (e *Engine) evalJSON(js string, out any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.evalJSONLocked(js, out)
}

func (e *Engine) evalJSONLocked(js string, out any) error {
	tctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	var raw string
	if err := chromedp.Run(tctx, chromedp.Evaluate(js, &raw, awaitPromise)); err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}

type jsTrack struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	Kind        string `json:"kind"`
	DurMs       int    `json:"durMs"`
	Art         string `json:"art"`
	CatalogID   string `json:"catalogID"`
	Library     bool   `json:"library"`
	Restricted  bool   `json:"restricted"`
	Explicit    bool   `json:"explicit"`
	Unavailable bool   `json:"unavailable"`
}

func (t jsTrack) track() Track {
	return Track{
		ID: t.ID, Title: t.Title, Artist: t.Artist, Album: t.Album, Kind: t.Kind,
		Duration:   time.Duration(t.DurMs) * time.Millisecond,
		Restricted: t.Restricted, Explicit: t.Explicit, Unavailable: t.Unavailable,
		Art: t.Art, CatalogID: t.CatalogID, Library: t.Library,
	}
}

func tracks(ts []jsTrack) []Track {
	out := make([]Track, len(ts))
	for i, t := range ts {
		out[i] = t.track()
	}
	return out
}

func (e *Engine) State() (State, error) {
	return e.readState(true)
}

// Snapshot lets a second observer inspect playback without consuming errors
// or manipulating the window owned by the main poller.
func (e *Engine) Snapshot() (State, error) {
	return e.readState(false)
}

func (e *Engine) readState(primary bool) (State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var raw struct {
		Err           string    `json:"err"`
		Authed        bool      `json:"authed"`
		Playing       bool      `json:"playing"`
		Initializing  bool      `json:"initializing"`
		DialogOpen    bool      `json:"dialogOpen"`
		ProfileFilter *bool     `json:"profileFilter"`
		QueueFilter   *bool     `json:"queueFilter"`
		EngineReady   bool      `json:"engineReady"`
		HiddenStall   bool      `json:"hiddenStall"`
		EQ            bool      `json:"eq"`
		Pos           float64   `json:"pos"`
		Dur           float64   `json:"dur"`
		Volume        int       `json:"volume"`
		Shuffle       bool      `json:"shuffle"`
		Repeat        int       `json:"repeat"`
		Now           *jsTrack  `json:"now"`
		QueuePos      int       `json:"queuePos"`
		Queue         []jsTrack `json:"queue"`
	}
	js := snapshotJS
	if primary {
		js = stateJS
	}
	if err := e.evalJSONLocked(js, &raw); err != nil {
		return State{}, err
	}
	var restricted bool
	if primary {
		restricted = e.restricted.Swap(false)
		e.updateWindowLifecycleLocked(raw.EngineReady, raw.HiddenStall)
	} else {
		restricted = e.restricted.Load()
	}
	if restricted || contentRestricted(raw.Err) {
		raw.Err = ContentRestricted
	}
	st := State{
		Authed:         raw.Authed,
		Playing:        raw.Playing,
		Initializing:   raw.Initializing,
		DialogOpen:     raw.DialogOpen,
		BrowserVisible: !e.park,
		WebSettings:    useWebSettings(),
		ProfileFilter:  raw.ProfileFilter,
		QueueFilter:    raw.QueueFilter,
		Pos:            time.Duration(raw.Pos * float64(time.Second)),
		Dur:            time.Duration(raw.Dur * float64(time.Second)),
		Volume:         raw.Volume, Shuffle: raw.Shuffle, Repeat: raw.Repeat,
		QueuePos: raw.QueuePos, Queue: tracks(raw.Queue), EQ: raw.EQ, Err: raw.Err,
	}
	if raw.Now != nil {
		st.Now = raw.Now.track()
	}
	return st, nil
}

// Only explicit transport actions carry transient user activation in Chrome.
// Polling and automatic page maintenance must never grant it.
func playbackGesture(p *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams {
	return p.WithUserGesture(true)
}

// PlayPause pauses via MusicKit's player (PlayActivity must see pause),
// then resumes through the ladder in playPauseJS.
func (e *Engine) PlayPause() error     { return e.do(playPauseJS, playbackGesture) }
func (e *Engine) Next() error          { return e.do(nextJS, playbackGesture) }
func (e *Engine) Prev() error          { return e.do(prevJS, playbackGesture) }
func (e *Engine) ToggleShuffle() error { return e.do(shuffleJS) }
func (e *Engine) CycleRepeat() error   { return e.do(repeatJS) }
func (e *Engine) JumpTo(i int) error   { return e.do(fmt.Sprintf(jumpJS, i), playbackGesture) }
func (e *Engine) SeekTo(d time.Duration) error {
	return e.do(fmt.Sprintf(seekJS, d.Seconds()))
}
func (e *Engine) SetVolume(v int) error {
	return e.do(fmt.Sprintf(volumeJS, float64(min(max(v, 0), 100))/100))
}

// eqPreampDB is the anti-clip preamp: pull everything down by the loudest
// boost so the chain's peak output never exceeds the unprocessed signal.
func eqPreampDB(gains [10]int) float64 {
	max := 0
	for _, g := range gains {
		if g > max {
			max = g
		}
	}
	return float64(-max)
}

// SetEQ attaches/updates the 10-band Web Audio EQ graph.
func (e *Engine) SetEQ(gains [10]int) error {
	b, err := json.Marshal(gains)
	if err != nil {
		return err
	}
	return e.do(fmt.Sprintf(eqJS, string(b), eqPreampDB(gains)))
}

var kinds = map[string]bool{"song": true, "album": true, "playlist": true}

func (e *Engine) Play(kind, id string) error {
	if !kinds[kind] {
		return fmt.Errorf("unknown kind %q", kind)
	}
	return e.do(fmt.Sprintf(playItemJS, kind, jsStr(id)), playbackGesture)
}

func (e *Engine) QueueNext(kind, id string) error {
	if !kinds[kind] {
		return fmt.Errorf("unknown kind %q", kind)
	}
	return e.do(fmt.Sprintf(queueNextJS, kind, jsStr(id)))
}

func (e *Engine) QueueLater(kind, id string) error {
	if !kinds[kind] {
		return fmt.Errorf("unknown kind %q", kind)
	}
	return e.do(fmt.Sprintf(queueLaterJS, kind, jsStr(id)))
}

func (e *Engine) results(js string) (SearchResults, error) {
	var raw struct {
		Songs     []jsTrack         `json:"songs"`
		Albums    []jsTrack         `json:"albums"`
		Playlists []jsTrack         `json:"playlists"`
		Artists   []jsTrack         `json:"artists"`
		Recent    []jsTrack         `json:"recent"`
		Next      map[string]string `json:"next"`
		Err       string            `json:"err"` // Apple refused the query and said why
	}
	if err := e.evalJSON(js, &raw); err != nil {
		return SearchResults{}, err
	}
	res := SearchResults{
		Songs: tracks(raw.Songs), Albums: tracks(raw.Albums),
		Playlists: tracks(raw.Playlists), Artists: tracks(raw.Artists), Recent: tracks(raw.Recent), Next: raw.Next,
	}
	if raw.Err != "" {
		// Whatever did come back is still worth showing alongside the reason.
		return res, errors.New(raw.Err)
	}
	return res, nil
}

// Search queries the full Apple Music catalog.
func (e *Engine) Search(term string) (SearchResults, error) {
	return e.results(fmt.Sprintf(searchJS, jsStr(term)))
}

// Library returns the user's own albums and playlists.
func (e *Engine) Library() (SearchResults, error) {
	return e.results(libraryJS)
}

// Account is who the browser profile is signed in as. Name and Handle are empty
// for a subscriber who never made an Apple Music profile.
type Account struct {
	Name       string `json:"name"`
	Handle     string `json:"handle"`
	Storefront string `json:"storefront"` // "United States"
	Country    string `json:"country"`    // "us"

	// Nil when Apple omitted the restrictions object or the lookup failed.
	ExplicitRestricted *bool `json:"explicitRestricted"`
}

func (e *Engine) Account() (Account, error) {
	var a Account
	err := e.evalJSON(accountJS, &a)
	return a, err
}

// SignOut drops the MusicKit user token, leaving the Apple ID cookies in the
// profile — signing back in does not ask for a password.
func (e *Engine) SignOut() error {
	// unauthorize() only clears MusicKit's own copy of the token. Best effort:
	// the cookies below are what actually carry the session across a restart.
	_ = e.do(signOutJS)
	e.mu.Lock()
	defer e.mu.Unlock()
	tctx, cancel := context.WithTimeout(e.ctx, 15*time.Second)
	defer cancel()
	// media-user-token is the session; mut-refresh mints a new one, so leaving
	// either behind means the next launch signs itself straight back in. Only
	// music.apple.com is touched — the Apple ID cookies on apple.com stay, so
	// signing back in does not ask for a password.
	if err := chromedp.Run(tctx, chromedp.ActionFunc(func(c context.Context) error {
		for _, name := range []string{"media-user-token", "mut-refresh"} {
			if err := cdpnetwork.DeleteCookies(name).WithDomain(".music.apple.com").Do(c); err != nil {
				return err
			}
		}
		return nil
	})); err != nil {
		return err
	}
	return poll(e.ctx, mkSignedOut, 10*time.Second, "sign-out")
}

// Reload reloads music.apple.com in place — the un-wedge lever when the web
// player's media pipeline gets stuck. The MusicKit queue does not survive.
func (e *Engine) Reload() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.prepareReloadLocked(); err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()
	if err := chromedp.Run(tctx, chromedp.Navigate("https://music.apple.com/")); err != nil {
		return err
	}
	if err := poll(e.ctx, mkReady, 60*time.Second, "reload"); err != nil {
		return err
	}
	return configurePlayer(e.ctx)
}

func jsStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
