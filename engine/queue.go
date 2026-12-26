package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

func (e *Engine) editQueue(label string, js string) error {
	var result struct{ Err string }
	if err := e.evalJSON(js, &result); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if result.Err != "" {
		return fmt.Errorf("%s: %s", label, result.Err)
	}
	return nil
}

// MoveQueue moves a queue entry to its final index and preserves the active track.
func (e *Engine) MoveQueue(from, to int) error {
	return e.editQueue("move queue item", fmt.Sprintf(moveQueueJS, from, to))
}

func (e *Engine) RemoveQueue(i int) error {
	return e.editQueue("remove queue item", fmt.Sprintf(removeQueueJS, i))
}

// RestoreQueue replaces the queue with the saved song IDs and resumes at its saved position.
func (e *Engine) RestoreQueue(ids []string, index int, pos time.Duration) error {
	if index < 0 || index >= len(ids) {
		return errors.New("saved queue has no track at that index")
	}
	for _, id := range ids {
		if id == "" {
			return errors.New("saved queue contains an empty track ID")
		}
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return e.do(fmt.Sprintf(restoreQueueJS, encoded, index, max(0, pos.Seconds())), playbackGesture)
}

const queueEditJS = `
  const mk = MusicKit.getInstance();
  const q = mk.queue;
  const failure = (err) => JSON.stringify({ err });
  if (!q || !q.items || typeof q.spliceQueueItems !== 'function') {
    return failure('Apple Music queue editing is unavailable');
  }
  const position = q.position;
  const length = q.items.length;
`

const moveQueueJS = `(() => {` + queueEditJS + `
  const from = %d, to = %d;
  if (from < 0 || from >= length || to < 0 || to >= length) return failure('queue index is out of range');
  if (from === to) return JSON.stringify({});
  if (typeof q.queueItem !== 'function') return failure('Apple Music queue reordering is unavailable');
  const start = Math.min(from, to);
  const size = Math.abs(to - from) + 1;
  // Keep the original QueueItems, including the SDK's autoplay flags.
  const entries = Array.from({ length: size }, (_, i) => q.queueItem(start + i));
  if (entries.some(x => !x)) return failure('Apple Music queue changed before the move');
  const playable = q.playableItems;
  if (playable && entries.some(x => !playable.includes(x.item))) {
    return failure('Apple Music cannot reorder this range of unavailable tracks');
  }
  entries.splice(to - start, 0, entries.splice(from - start, 1)[0]);
  q.spliceQueueItems(start, size, entries);
  if (position === from) q.position = to;
  else if (position >= start && position < start + size) q.position = position + (from < to ? -1 : 1);
  return JSON.stringify({});
})()`

const removeQueueJS = `(() => {` + queueEditJS + `
  const index = %d;
  if (index < 0 || index >= length) return failure('queue index is out of range');
  if (index === position) return failure('select a track other than the one currently playing');
  q.spliceQueueItems(index, 1);
  if (index < position) q.position = position - 1;
  return JSON.stringify({});
})()`

const restoreQueueJS = `(() => {
  ` + playerWaitJS + playbackWatchdogJS + `
  const mk = MusicKit.getInstance();
  const ids = %s;
  const index = %d;
  const seconds = %f;
  if (typeof mk.setQueue !== 'function' || typeof mk.play !== 'function' ||
      (seconds > 0 && typeof mk.seekToTime !== 'function')) {
    throw new Error('Apple Music queue restore is unavailable');
  }
  const generation = window.__amtuiPlayGeneration = (window.__amtuiPlayGeneration | 0) + 1;
  const superseded = () => window.__amtuiPlayGeneration !== generation;
  const report = (e) => {
    if (!superseded()) window.__amtuiErr = 'restore queue: ' + ((e && e.message) || e);
  };
  const restore = async () => {
    // MusicKit's resource loader indexes requests by ID, so resolve each unique
    // song once and reinsert repeat entries after loading.
    const songs = [...new Set(ids)];
    const prior = mk.queue;
    let settled = false;
    let rejection;
    const loading = mk.setQueue({ songs, startWith: songs.indexOf(ids[index]), startPlaying: false, shuffleMode: 0 });
    Promise.resolve(loading).then(() => { settled = true; }, (e) => {
      rejection = e || new Error('Apple Music rejected the saved queue');
      settled = true;
    });
    await waitFor(() => {
      const q = mk.queue;
      return superseded() || settled || (q && q !== prior && q.items && q.items.length === songs.length);
    }, 30000, 'saved songs');
    if (superseded()) return;
    if (rejection) throw rejection;
    const queue = mk.queue;
    const items = queue && queue.items;
    if (!items || queue === prior || items.length !== songs.length) {
      throw new Error('Apple Music could not resolve the saved queue');
    }
    if (ids.length !== songs.length) {
      if (typeof queue.splice !== 'function') throw new Error('Apple Music cannot restore duplicate queue entries');
      const byID = new Map(items.map(item => [String(item.id), item]));
      const expanded = ids.map(id => byID.get(id));
      if (expanded.some(item => !item)) throw new Error('Apple Music could not match the saved tracks');
      queue.splice(0, items.length, expanded);
    }
    queue.position = index;
    const selected = queue.items[index];
    if (!selected || String(selected.id) !== ids[index] || queue.position !== index) {
      throw new Error('Apple Music could not select the saved track');
    }
    const pending = mk.play();
    watchPlayback(mk, generation);
    if (pending && pending.catch) pending.catch(report);
    if (seconds <= 0) return;
    const changed = () => superseded() || mk.queue !== queue || queue.position !== index;
    await waitFor(() => changed() || (mk.playbackState === 2 && mk.nowPlayingItem &&
      String(mk.nowPlayingItem.id) === ids[index]), 30000, 'restored track to start');
    if (!changed()) {
      const seek = mk.seekToTime(seconds);
      if (seek && seek.catch) seek.catch(report);
    }
  };
  restore().catch(report);
  return true;
})()`
