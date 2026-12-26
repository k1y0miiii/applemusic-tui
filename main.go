package main

import (
	"context"
	"fmt"
	"image"
	"log"
	"os"
	"runtime"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/k1y0miiii/applemusic-tui/engine"
	"github.com/k1y0miiii/applemusic-tui/lastfm"
	"github.com/k1y0miiii/applemusic-tui/lyrics"
	"github.com/k1y0miiii/applemusic-tui/mpris"
	"github.com/k1y0miiii/applemusic-tui/visualizer"
)

const (
	audioInitializingText     = "initializing Apple Music audio…"
	audioInitializingWarning  = "Playback stalled · B browser · R reload"
	visualizerUnavailableNote = "visualizer unavailable · simulated"
	visualizerFrameFreshness  = 400 * time.Millisecond
)

// The live palette. Mutable because themes swap it at runtime; safe because
// Bubble Tea runs Update and View on one goroutine.
var (
	accent    lipgloss.Color
	accentHi  lipgloss.Color
	accentLo  lipgloss.Color
	fgBright  lipgloss.Color
	fgDim     lipgloss.Color
	fgFaint   lipgloss.Color
	borderDim lipgloss.Color
	selBg     lipgloss.Color
)

func init() { applyTheme(themes[0]) }

type phase int

const (
	phaseBoot phase = iota
	phaseReady
	phaseFail
)

type (
	tickMsg   time.Time
	pollMsg   struct{ eng *engine.Engine }
	statusMsg string
	noteMsg   string // failed playback action
	infoMsg   string // never changes transport state
	readyMsg  struct{ eng *engine.Engine }
	failMsg   struct{ err error }
	stateMsg  struct {
		eng *engine.Engine
		st  engine.State
		err error
	}
	searchMsg struct {
		eng       *engine.Engine
		seq       uint64
		pageKind  string
		detail    *engine.Track
		res       engine.SearchResults
		err       error
		keepInput bool // library load keeps the input focused
	}
	lyricsMsg struct {
		id string // track the lyrics belong to
		ly lyrics.Lyrics
	}
	artMsg struct {
		id  string // track the artwork belongs to
		img image.Image
	}
	tileArtMsg struct {
		eng *engine.Engine
		id  string // recently-played entry the cover belongs to
		img image.Image
	}
	accountMsg struct {
		eng  *engine.Engine
		acct engine.Account
		err  error
	}
	signedOutMsg struct {
		eng *engine.Engine
		err error
	}
	mprisQuitMsg        struct{}
	visualizerOpenedMsg struct {
		service *visualizer.Service
		err     error
		source  string
	}
)

func tick() tea.Cmd {
	return tea.Tick(time.Second/30, func(t time.Time) tea.Msg { return tickMsg(t) })
}

type model struct {
	lifetime    context.Context
	stopped     bool
	editing     bool
	sleepTimer  func(string) string
	sleepIndex  int
	display     displayMode
	lyOffset    time.Duration
	lyScroll    lyricsScroll
	sRequest    uint64
	sDetails    []searchDetailView
	sOffset     int
	remoteClose func()
	lastTick    time.Time
	history     *historyStore
	listen      listening
	statsOpen   bool
	statsText   string
	extraHelp   bool
	bindings    map[string]string
	resume      bool
	scrPos      time.Duration
	scrIndex    int

	w, h          int
	t             float64 // seconds since start, drives animation
	phase         phase
	status        string
	note          string
	noteAt        float64 // m.t when the note was set; expires after 6s
	eng           *engine.Engine
	st            engine.State
	focus         int // 0 queue, 1 recent, 2 player
	selIdx        int
	blockedIDs    map[string]bool
	requestedSong string
	lastSkip      string

	// recently played, shown as a cover grid under the queue
	recent    []engine.Track
	recentSel int
	tileArt   map[string]image.Image // cover per recent entry, nil once fetched and empty

	themeName string            // active theme, persisted across runs
	cfg       map[string]string // parsed config.toml, read once at startup

	statusCh chan string

	badPolls       int  // consecutive failed or signed-out state polls
	mprisListening bool // the quit listener is running; a reconnect must not add a second

	// queue-replacement in flight (slow setQueue on playlists/albums)
	loading         string  // title being loaded, "" = none
	loadSnap        string  // state snapshot at fire time; change = done
	loadStart       float64 // m.t at fire time, for the give-up timeout
	loadHideQueue   bool    // true when the queue itself is being replaced
	initStart       float64 // m.t when the DRM audio initialization began
	initFailed      bool    // a MusicKit error ends this initialization attempt
	initPending     bool    // a local play attempt awaits engine confirmation
	initSeen        bool    // a poll observed Initializing during the pending attempt
	initReadyPolls  int     // consecutive same-snapshot Playing polls while pending
	initTimerActive bool    // initStart is valid and the 30s warning timer is running

	// lyrics for the current track
	ly     lyrics.Lyrics
	lyFor  string // track ID the fetch was fired for
	lyBusy bool

	// album artwork for the current track
	art      image.Image
	artFor   string    // track ID the image belongs to
	artCache *artCache // decoded covers, shared across tracks

	// real spectrum; falls back to fake animation
	vizService  *visualizer.Service
	vizOpening  bool
	vizLive     bool
	vizSource   string
	vizTerminal bool
	vizBands    [32]float64 // smoothed, 0..1
	vizTargets  [32]float64
	vizPeaks    [32]float64 // peak-hold markers, decay slowly
	vizMode     int         // vizBars or vizOrb, persisted across runs
	orbSpin     float64     // torus rotation, accelerated by the beat
	orbWobble   float64     // torus tilt oscillation
	orbKick     float64     // 0..1 beat strength, spikes on a bass hit
	orbKickBase float64     // running average the kick is measured against
	wv          wave        // recorded loudness across the current track

	helpOpen bool // the ? overlay; any key dismisses it

	// EQ panel, swapped in for the visualizer by Q; gains persisted to disk
	eqOpen  bool
	eqGains [10]int
	eqSel   int

	// the a overlay: who is signed in, and the way back out
	acctOpen    bool
	acctLoading bool
	acctBusy    bool // a sign-out is in flight
	acct        engine.Account

	// desktop integration; nil off Linux or without a session bus
	mpris     *mpris.Server
	mprisQuit chan struct{}

	// Last.fm, nil unless configured and authorized
	scrobbler *lastfm.Client
	scrKey    string        // artist+title of the play being timed
	scrStart  time.Time     // wall clock when it started, for the timestamp
	scrPlayed time.Duration // time actually listened, so a seek cannot fake it
	scrDone   bool          // already scrobbled this play

	// search overlay
	searchOpen bool
	sInput     bool
	sQuery     string
	sTab, sSel int
	sBusy      bool
	sRes       engine.SearchResults
}

func (m model) visualizerTitle() string {
	if m.vizLive {
		return "VISUALIZER · LIVE · " + m.vizSource
	}
	if m.vizOpening {
		return "VISUALIZER · STARTING"
	}
	return "VISUALIZER · SIMULATED"
}

func (m *model) failVisualizer() {
	m.vizService = nil
	m.vizOpening = false
	m.vizLive = false
	m.vizSource = ""
	if !m.vizTerminal {
		m.vizTerminal = true
		m.note = visualizerUnavailableNote
		m.noteAt = m.t
	}
}

func (m *model) closeVisualizerAsync() {
	service := m.vizService
	m.vizService = nil
	m.vizOpening = false
	m.vizLive = false
	m.vizSource = ""
	closeServiceAsync(service)
}

func closeServiceAsync(service *visualizer.Service) {
	if service != nil {
		go func() {
			_ = service.Close()
		}()
	}
}

func (m model) audioInitializing() bool {
	return (m.st.Initializing || m.initPending) && !m.initFailed
}

func (m *model) beginAudioInitialization() {
	m.requestedSong = ""
	m.initPending = true
	m.initSeen = false
	m.initReadyPolls = 0
	m.initFailed = false
	m.initStart = m.t
	m.initTimerActive = true
}

func (m *model) resetAudioInitialization() {
	m.requestedSong = ""
	m.initPending = false
	m.initSeen = false
	m.initReadyPolls = 0
	m.initFailed = false
	m.initStart = 0
	m.initTimerActive = false
}

func (m *model) failAudioInitialization() {
	m.requestedSong = ""
	m.initPending = false
	m.initSeen = false
	m.initReadyPolls = 0
	m.initFailed = true
	m.initStart = 0
	m.initTimerActive = false
}

func (m model) startupWarning() string {
	if len(m.bindings) == 0 {
		return audioInitializingWarning
	}
	return "Playback stalled · " + m.shortcut("B") + " browser · " + m.shortcut("R") + " reload"
}

func (m model) dialogHint() string {
	if m.st.BrowserVisible {
		return "Check Apple Music · " + m.shortcut("B") + " hide browser"
	}
	return m.shortcut("B") + " show Apple Music dialog"
}

func (m model) audioInitializingLine() string {
	if m.st.DialogOpen {
		return m.dialogHint()
	}
	sp := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	return lipgloss.NewStyle().Foreground(accentHi).Render(" "+string(sp[int(m.t*12)%len(sp)])+" ") +
		lipgloss.NewStyle().Foreground(fgDim).Render(audioInitializingText)
}

// badPollsToReconnect is 5 polls ≈ 2.5s — long enough that a busy browser or a
// single 10s eval timeout never costs the user a browser restart.
const badPollsToReconnect = 5

// reconnect drops the dead browser and re-runs startup's Connect, which opens a
// visible login window on its own when the session is really gone.
func (m model) reconnect(status string) (tea.Model, tea.Cmd) {
	eng := m.eng
	m.endSession(false)
	m.mpris.Close()
	m.mpris, m.eng = nil, nil
	m.badPolls = 0
	m.st = engine.State{}
	m.clearRestrictions()
	m.phase, m.status = phaseBoot, status
	return m, reconnectCmd(m.lifetime, eng, m.statusCh)
}

// The old browser must be gone before the new one starts: both use the same
// profile directory, and Chrome holds a lock on it.
func reconnectCmd(ctx context.Context, eng *engine.Engine, ch chan string) tea.Cmd {
	return func() tea.Msg {
		if eng != nil {
			eng.Close()
		}
		return connectCmd(ctx, ch)()
	}
}

func connectCmd(ctx context.Context, ch chan string) tea.Cmd {
	return func() tea.Msg {
		if ctx == nil {
			ctx = context.Background()
		}
		eng, err := engine.ConnectContext(ctx, func(s string) {
			select {
			case ch <- s:
			case <-ctx.Done():
			}
		})
		if err != nil {
			return failMsg{err}
		}
		return readyMsg{eng}
	}
}

func listenStatus(ch chan string) tea.Cmd {
	return func() tea.Msg { return statusMsg(<-ch) }
}

func (m model) fetchState() tea.Cmd {
	eng := m.eng
	return func() tea.Msg {
		st, err := eng.State()
		return stateMsg{eng: eng, st: st, err: err}
	}
}

func openVisualizerCmd(openSource func() (visualizer.Source, error)) tea.Cmd {
	return func() tea.Msg {
		source, err := openSource()
		if err != nil {
			return visualizerOpenedMsg{err: err}
		}
		sourceName := ""
		if source != nil {
			sourceName = source.Name()
		}
		service, err := visualizer.NewService(source)
		if err != nil {
			if source != nil {
				_ = source.Close()
			}
			return visualizerOpenedMsg{err: err}
		}
		return visualizerOpenedMsg{service: service, source: sourceName}
	}
}

func closeVisualizerCmd(service *visualizer.Service) tea.Cmd {
	return func() tea.Msg {
		_ = service.Close()
		return nil
	}
}

func visualizerFrameStale(now, frameAt time.Time) bool {
	return !now.IsZero() && !frameAt.IsZero() &&
		now.Sub(frameAt) > visualizerFrameFreshness
}

func snap(st engine.State) string {
	return fmt.Sprintf("%s|%d|%d", st.Now.ID, len(st.Queue), st.QueuePos)
}

func doCmd(f func() error) tea.Cmd {
	return func() tea.Msg {
		if err := f(); err != nil {
			return noteMsg(err.Error())
		}
		return nil
	}
}

func fetchLyricsCmd(id, artist, title string, dur time.Duration) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ly, err := lyrics.Fetch(ctx, artist, title, dur)
		if err != nil {
			ly = lyrics.Lyrics{} // network miss = just "no lyrics", not an error banner
		}
		return lyricsMsg{id: id, ly: ly}
	}
}

func fetchArtworkCmd(id, template string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), artworkTimeout)
		defer cancel()
		img, err := fetchArtwork(ctx, artworkURL(template, artworkPx))
		if err != nil {
			return artMsg{id: id} // nil image: the panel just shows lyrics only
		}
		return artMsg{id: id, img: img}
	}
}

// tileArtPx is smaller than the lyrics cover: grid tiles are a dozen cells wide,
// and ten of them download at once.
const tileArtPx = 128

func fetchTileArtCmd(eng *engine.Engine, id, template string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), artworkTimeout)
		defer cancel()
		img, err := fetchArtwork(ctx, artworkURL(template, tileArtPx))
		if err != nil {
			return tileArtMsg{eng: eng, id: id} // nil image: the tile falls back to a placeholder
		}
		return tileArtMsg{eng: eng, id: id, img: img}
	}
}

// fetchTileArtCmds fires one fetch per entry that has an artwork template and no
// cover yet. Bubble Tea runs the batch concurrently.
func (m model) fetchTileArtCmds() []tea.Cmd {
	var cmds []tea.Cmd
	for _, tr := range m.recent {
		if tr.Art == "" {
			continue
		}
		if _, done := m.tileArt[tr.ID]; done {
			continue
		}
		cmds = append(cmds, fetchTileArtCmd(m.eng, tr.ID, tr.Art))
	}
	return cmds
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tick(), connectCmd(m.lifetime, m.statusCh), listenStatus(m.statusCh))
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		if m.activeDisplay() != displayStandard {
			m.focus = focusPlayer
			m.eqOpen = false
		}
		if m.w < 70 || m.h < 22 {
			m.helpOpen, m.searchOpen, m.acctOpen, m.statsOpen = false, false, false, false
		}
		if m.focus == focusRecent && !m.recentVisible() {
			m.focus = focusPlayer // the grid just shrank out of the layout
		}
	case tickMsg:
		var visualizerClose tea.Cmd
		now := time.Time(msg)
		elapsed := time.Second / 30
		if !m.lastTick.IsZero() && now.After(m.lastTick) {
			elapsed = min(now.Sub(m.lastTick), time.Second)
		}
		m.lastTick = now
		m.t += elapsed.Seconds()
		if m.phase == phaseReady && m.st.Playing && m.st.Pos < m.st.Dur {
			m.st.Pos = min(m.st.Pos+elapsed, m.st.Dur) // optimistic between polls
		}
		m.advanceLyricsScroll()
		if m.loading != "" && m.t-m.loadStart > 12 && !m.audioInitializing() {
			m.loading = "" // give up quietly
		}
		if m.audioInitializing() && m.initTimerActive &&
			m.t-m.initStart > 30 {
			// A resolved queue can stay paused indefinitely. Release the local
			// lock once the SDK is idle, preserving the cold-start guard.
			if !m.st.Initializing {
				m.resetAudioInitialization()
				m.loading = ""
			}
			if warning := m.startupWarning(); m.note != warning {
				m.note, m.noteAt = warning, m.t
			}
		}
		if m.note != "" && m.t-m.noteAt > 6 &&
			!(m.audioInitializing() && m.note == m.startupWarning()) {
			m.note = ""
		}
		if m.vizService != nil {
			service := m.vizService
			if service.Err() != nil {
				m.failVisualizer()
				visualizerClose = closeVisualizerCmd(service)
			} else if frame, ok := service.Latest(); ok {
				if visualizerFrameStale(now, frame.At) {
					m.vizTargets = [32]float64{}
				} else {
					m.vizTargets = frame.Bands
					m.vizLive = frame.Live
					m.vizSource = frame.Source
					m.vizOpening = false
				}
			}
		}
		if m.vizLive {
			for i := range m.vizBands {
				m.vizBands[i] += (m.vizTargets[i] - m.vizBands[i]) * 0.45
			}
		} else if !m.vizOpening {
			m.vizBands = simulatedBands(m.t, m.st.Playing)
		} else {
			m.vizBands = [32]float64{}
		}
		decayPeaks(&m.vizPeaks, m.vizBands)
		m.orbKickBase, m.orbKick = bassKick(m.orbKickBase, m.orbKick, bassLevel(m.vizBands))
		m.orbSpin, m.orbWobble = orbAdvance(m.orbSpin, m.orbWobble, m.orbKick)
		if m.st.Dur > 0 && m.st.Playing {
			m.wv.record(float64(m.st.Pos)/float64(m.st.Dur), bandsLevel(m.vizBands))
		}
		m.recordListening(elapsed)
		scrobble := m.advanceScrobble(elapsed)
		cmds := []tea.Cmd{tick()}
		if visualizerClose != nil {
			cmds = append(cmds, visualizerClose)
		}
		if scrobble != nil {
			cmds = append(cmds, scrobble)
		}
		return m, tea.Batch(cmds...)
	case statusMsg:
		m.status = string(msg)
		return m, listenStatus(m.statusCh)
	case readyMsg:
		m.phase, m.eng = phaseReady, msg.eng
		m.sRequest++
		if m.mprisQuit != nil && m.eng != nil {
			m.remoteClose, m.sleepTimer = startRemote(m.eng, m.mprisQuit)
		}
		cmds := []tea.Cmd{
			m.fetchState(),
			m.libraryCmd(), // fills the recently-played grid
		}
		// System audio capture outlives the browser, so a reconnect keeps the
		// visualizer it already has instead of opening a second source.
		if m.vizService == nil {
			m.vizOpening = true
			cmds = append(cmds, openVisualizerCmd(visualizer.OpenSystemSource))
		}
		// A machine with no session bus — a TTY, a container, macOS — simply
		// has no MPRIS, which is not an error worth showing. MPRIS is re-published
		// after a reconnect because its controls hold the old engine.
		if m.mprisQuit != nil {
			if srv, err := mpris.Publish(mprisControls{eng: m.eng, quit: m.mprisQuit}); err == nil {
				m.mpris = srv
			}
		}
		if m.mprisQuit != nil && !m.mprisListening {
			m.mprisListening = true
			cmds = append(cmds, listenMPRISQuit(m.mprisQuit))
		}
		return m, tea.Batch(cmds...)
	case mprisQuitMsg:
		m.shutdown()
		return m, tea.Quit
	case visualizerOpenedMsg:
		if m.phase != phaseReady || !m.vizOpening {
			if msg.service != nil {
				return m, closeVisualizerCmd(msg.service)
			}
			return m, nil
		}
		if msg.err != nil || msg.service == nil {
			m.failVisualizer()
			return m, nil
		}
		m.vizService = msg.service
		m.vizOpening = false
		m.vizLive = true
		m.vizSource = msg.source
	case failMsg:
		m.phase, m.status = phaseFail, msg.err.Error()
	case pollMsg:
		if msg.eng != nil && msg.eng != m.eng {
			return m, nil
		}
		if m.eng == nil {
			return m, nil // a reconnect is in flight; readyMsg restarts the loop
		}
		return m, m.fetchState()
	case stateMsg:
		if msg.eng != nil && msg.eng != m.eng {
			return m, nil
		}
		// A dead session shows up two ways: isAuthorized flips false, or — once
		// the page has navigated away from MusicKit — the poll fails outright.
		// Either way it must persist, so a single hiccup cannot restart us.
		if msg.err != nil || !msg.st.Authed {
			m.badPolls++
			if m.badPolls >= badPollsToReconnect {
				return m.reconnect("session lost — signing in to Apple Music again…")
			}
		} else {
			m.badPolls = 0
		}
		var cmd tea.Cmd
		if msg.err == nil {
			wasInitializing := m.st.Initializing
			dialogClosed := m.st.DialogOpen && !msg.st.DialogOpen
			newSt := msg.st
			// keep the optimistic clock for small drift: the polled position
			// lags by up to the poll interval and would flick lyrics back
			if newSt.Now.ID == m.st.Now.ID {
				if d := newSt.Pos - m.st.Pos; d > -1500*time.Millisecond && d < 1500*time.Millisecond {
					newSt.Pos = m.st.Pos
				}
			}
			wasPlaying := m.st.Playing
			if (m.st.RestrictExplicit() && !newSt.RestrictExplicit()) ||
				(m.st.BrowserVisible && !newSt.BrowserVisible && (newSt.WebSettings || !newSt.RestrictExplicit())) {
				m.blockedIDs = nil
			}
			m.st = newSt
			skip := m.handleRestrictions(wasPlaying)
			m.mpris.Update(mprisState(m.st))
			nowInitializing := m.st.Initializing
			if m.initPending && nowInitializing {
				m.initSeen = true
				m.initReadyPolls = 0
			}
			if nowInitializing && !m.initTimerActive {
				m.initStart = m.t
				m.initTimerActive = true
			}
			if m.initPending && !nowInitializing {
				complete := dialogClosed
				if m.st.Playing {
					complete = m.initSeen || snap(m.st) != m.loadSnap
					if !complete {
						m.initReadyPolls++
						complete = m.initReadyPolls >= 2
					}
				} else {
					m.initReadyPolls = 0
				}
				if complete {
					m.resetAudioInitialization()
					m.loading = ""
				}
			}
			m.selIdx = min(m.selIdx, max(0, len(m.st.Queue)-1))
			if m.st.Err != "" || skip != nil {
				m.note, m.noteAt = m.st.Err, m.t
				switch {
				case skip != nil && m.st.Queue[m.st.QueuePos].Unavailable:
					m.note = "⚠ Skipping unavailable track"
				case skip != nil:
					m.note = "🚫 Skipping restricted track"
				case unavailableError(m.st.Err):
					m.note = "mk-160 · Cannot load audio · " + m.shortcut("a") + " check account"
					if !m.st.BrowserVisible {
						m.note += " · " + m.shortcut("B") + " browser"
					}
				case m.st.Err == engine.ContentRestricted:
					if m.st.BrowserVisible {
						m.note += " · check Parental Controls"
					} else {
						m.note += " · " + m.shortcut("B") + " show browser · " + m.shortcut("a") + " filter"
					}
				}
				m.failAudioInitialization()
				m.loading = ""
			} else if wasInitializing && !nowInitializing {
				m.initFailed = false
				if !m.initPending {
					m.initStart = 0
					m.initTimerActive = false
				}
			}
			if m.loading != "" && snap(m.st) != m.loadSnap && !m.audioInitializing() {
				m.loading = "" // queue switched — loading done
			}
			if id := m.st.Now.ID; id != "" && id != m.lyFor {
				m.lyScroll = lyricsScroll{}
				m.lyFor, m.lyBusy, m.ly = id, true, lyrics.Lyrics{}
				cmd = fetchLyricsCmd(id, m.st.Now.Artist, m.st.Now.Title, m.st.Now.Duration)
			}
			cmd = tea.Batch(cmd, skip)
			if id := m.st.Now.ID; id != "" && id != m.artFor {
				m.wv.reset()
				m.artFor, m.art = id, nil
				if cached, ok := m.artCache.get(id); ok {
					m.art = cached
					m.applyAutoTheme()
				} else if tmpl := m.st.Now.Art; tmpl != "" {
					cmd = tea.Batch(cmd, fetchArtworkCmd(id, tmpl))
				}
			}
			// A non-flat EQ that is not yet attached to the current <audio>
			// element covers first playback, element swaps and page
			// reloads/reconnects with one mechanism: just keep re-asking.
			if m.st.Now.ID != "" && !m.st.EQ && !eqIsFlat(m.eqGains) {
				eng, gains := m.eng, m.eqGains
				cmd = tea.Batch(cmd, doCmd(func() error { return eng.SetEQ(gains) }))
			}
		}
		eng := m.eng
		poll := tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return pollMsg{eng: eng} })
		return m, tea.Batch(poll, cmd)
	case lyricsMsg:
		if msg.id == m.lyFor {
			m.ly, m.lyBusy = msg.ly, false
		}
	case artMsg:
		if msg.id == m.artFor && msg.img != nil {
			m.art = msg.img
			m.artCache.put(msg.id, msg.img)
			m.applyAutoTheme()
		}
	case infoMsg:
		m.note, m.noteAt = string(msg), m.t
	case queueEdited:
		if msg.eng == m.eng {
			m.editing = false
			if msg.err != nil {
				m.note, m.noteAt = msg.err.Error(), m.t
			} else {
				m.selIdx = min(msg.index, max(0, len(m.st.Queue)-1))
			}
		}
	case statsMsg:
		if m.statsOpen {
			m.statsText = string(msg)
		}
	case noteMsg:
		m.note, m.noteAt = string(msg), m.t
		m.loading = "" // action failed — stop the spinner
		if m.st.Initializing || m.initPending {
			m.failAudioInitialization()
		}
	case searchActionMsg:
		if msg.eng == m.eng {
			m.note, m.noteAt = msg.text, m.t
		}
	case searchMsg:
		if msg.eng != nil && msg.eng != m.eng || msg.seq != 0 && msg.seq != m.sRequest {
			return m, nil
		}
		if msg.pageKind != "" || msg.detail != nil {
			return m.applySearchPage(msg), nil
		}
		m.sDetails, m.sOffset = nil, 0
		m.sBusy = false
		if msg.err != nil {
			m.note, m.noteAt = msg.err.Error(), m.t
		}
		// Apple grants the library and the listening history as separate
		// privileges, so one can be refused while the other answers — whatever
		// did arrive is shown alongside the reason rather than dropped with it.
		m.sRes, m.sSel, m.sInput = msg.res, 0, msg.keepInput
		if !msg.keepInput && m.sTab == 0 {
			m.sTab = 1 // catalog search has no RECENT — land on SONGS
		}
		// Only a library load carries recently played; a catalog search must
		// not wipe the grid.
		if len(msg.res.Recent) > 0 || (msg.keepInput && msg.err == nil) {
			m.recent = msg.res.Recent
			m.recentSel = min(m.recentSel, max(0, len(m.recent)-1))
			return m, tea.Batch(m.fetchTileArtCmds()...)
		}
	case tileArtMsg:
		if msg.eng != nil && msg.eng != m.eng {
			return m, nil
		}
		if m.tileArt == nil {
			m.tileArt = map[string]image.Image{}
		}
		m.tileArt[msg.id] = msg.img // nil is a valid "tried and failed" marker
	case accountMsg:
		if msg.eng != nil && msg.eng != m.eng {
			return m, nil
		}
		m.acctLoading = false
		if msg.err == nil {
			m.acct = msg.acct
		} else {
			m.acct.ExplicitRestricted = nil
		}
		// A failed lookup is not worth a banner: the overlay still shows
		// "signed in" and the one thing it is there for still works.
	case signedOutMsg:
		if msg.eng != nil && msg.eng != m.eng {
			return m, nil
		}
		m.acctOpen, m.acctBusy, m.acct = false, false, engine.Account{}
		if msg.err != nil {
			m.note, m.noteAt = "sign out failed: "+msg.err.Error(), m.t
			return m, nil
		}
		if err := clearSavedQueue(); err != nil {
			m.resume = false
			return m.reconnect("could not clear queue · " + err.Error())
		}
		return m.reconnect("signed out — sign in to Apple Music")
	case tea.MouseMsg:
		return m.updateMouse(msg)
	case tea.KeyMsg:
		// Overlay keys never leak through to transport controls.
		if m.statsOpen {
			m.statsOpen = false
			return m, nil
		}
		if m.helpOpen {
			if msg.String() == "tab" {
				m.extraHelp = !m.extraHelp
				return m, nil
			}
			m.helpOpen, m.extraHelp = false, false
			return m, nil
		}
		if m.acctOpen {
			return m.updateAccount(msg)
		}
		if m.searchOpen {
			return m.updateSearch(msg)
		}
		return m.updateKeys(msg)
	}
	return m, nil
}

// version is stamped at build time with -ldflags "-X main.version=...".
// Release builds carry the tag; a plain `go build` stays "dev".
var version = "dev"

func main() {
	if code, handled := runRemote(os.Args[1:]); handled {
		os.Exit(code)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-v", "version":
			fmt.Printf("amtui %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
			return
		case "lastfm-auth":
			os.Exit(runLastfmAuth())
		default:
			fmt.Fprintln(os.Stderr, "unknown command. See amtui --help")
			os.Exit(2)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := model{
		lifetime:  ctx,
		statusCh:  make(chan string, 8),
		status:    "starting…",
		mprisQuit: make(chan struct{}, 1),
	}
	m.cfg = loadConfig()
	m.resume = configBool(m.cfg, "playback.save_queue", false)
	m.bindings = keyBindings(m.cfg)
	if configBool(m.cfg, "history.enabled", false) {
		h, err := openHistory(configDir())
		if err != nil {
			m.note = "history: " + err.Error()
		} else {
			m.history = h
			defer h.Close()
		}
	}
	m.vizMode = loadVizMode()
	m.eqGains = loadEQGains()
	m.scrobbler = newScrobbler(m.cfg)
	m.artCache = newArtCache(8)
	t := themeFromConfig(m.cfg, loadThemeName())
	m.themeName = t.name
	applyTheme(t)
	// Cell motion rather than all motion: the app only reacts to clicks and the
	// wheel, and all-motion floods the loop with a message per pointer move.
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	last, err := p.Run()
	if current, ok := last.(model); ok {
		current.shutdown()
	}
	cancel()
	if err != nil {
		if runtime.GOOS == "windows" {
			log.Fatalf("%v (amtui needs a Windows console — run it in Windows Terminal or PowerShell; from Git Bash/mintty: winpty amtui)", err)
		}
		log.Fatal(err)
	}
}
