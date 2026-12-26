package engine

import "fmt"

// SetPlaying uses the same cold-start handling as the keyboard toggle. Check
// the desired state and issue the toggle in a single browser evaluation.
func (e *Engine) SetPlaying(want bool) error {
	return e.do(fmt.Sprintf(`(() => {
 const mk = MusicKit.getInstance();
 const el = document.querySelector('audio');
 const playing = mk.playbackState === 2 && (!el || !el.paused);
 if (playing === %t) return true;
 return %s;
 })()`, want, playPauseJS), playbackGesture)
}
