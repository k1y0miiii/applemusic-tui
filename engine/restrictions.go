package engine

import (
	"fmt"
	"strings"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const ContentRestricted = "mk-007 CONTENT_RESTRICTED"

// MusicKit snapshots the profile restriction when building a queue, so the
// current queue may still be filtered after the user changes their settings.
func (s State) RestrictExplicit() bool {
	if s.ProfileFilter != nil {
		return *s.ProfileFilter
	}
	return s.QueueFilter != nil && *s.QueueFilter
}

func contentRestricted(message string) bool {
	return strings.Contains(message, "CONTENT_RESTRICTED") ||
		strings.Contains(message, "mk-007") ||
		strings.Contains(strings.ToLower(message), "content restricted")
}

// Apple Music can report a failed mediaPlaybackError subscriber only in
// Chrome's console, leaving setQueue pending. CDP listeners run synchronously
// during evaluations. Only signal the poller, never lock the engine or retain
// the console data (which may contain account information).
func (e *Engine) watchRestrictions() {
	chromedp.ListenTarget(e.ctx, func(event any) {
		ev, ok := event.(*runtime.EventConsoleAPICalled)
		if !ok || ev.Type != runtime.APITypeError {
			return
		}
		for _, arg := range ev.Args {
			if arg != nil && (contentRestricted(string(arg.Value)) || contentRestricted(arg.Description)) {
				e.restricted.Store(true)
				return
			}
		}
	})
}

// SkipRestricted applies only to the same stopped queue position observed by
// the poller. MusicKit may have advanced on its own before this command runs.
func (e *Engine) SkipRestricted(from int, blocked string, to int, next string) error {
	if from < 0 || to <= from || blocked == "" || next == "" {
		return nil
	}
	return e.do(fmt.Sprintf(`(() => {
	  `+trapJS+`
	  const mk = MusicKit.getInstance();
	  const q = mk.queue, from = %d, to = %d;
	  if (!q || q.position !== from || mk.playbackState === 2) return true;
	  const items = q.items;
	  if (!items[from] || !items[to] || String(items[from].id) !== %s || String(items[to].id) !== %s) return true;
	  window.__amtuiPlayGeneration = (window.__amtuiPlayGeneration | 0) + 1;
	  trap('skip restricted')(typeof mk.changeToMediaAtIndex === 'function'
	    ? mk.changeToMediaAtIndex(to) : mk.skipToNextItem());
	  return true;
	})()`, from, to, jsStr(blocked), jsStr(next)))
}
