package engine

import (
	"strings"
	"testing"
	"time"
)

func TestCatalogAndLibraryContinuation(t *testing.T) {
	ctx := testPage(t)
	eval(t, ctx, `(() => {
	  const item = (type, id) => ({ type, id: String(id), attributes: { name: type + id } });
	  const mk = { storefrontId: 'ca', api: { async music(path, params, options) {
	    if (path === '/v1/catalog/ca/search') {
	      if (params.term !== 'daft & punk') throw new Error('term lost');
	      if (params.offset === '25') return { data: { results: { songs: { data: [item('songs', 26)] } } } };
	      if (!params.types.includes('artists')) throw new Error('artists omitted');
	      return { data: { results: {
	        songs: { data: [item('songs', 1)], next: '/v1/catalog/ca/search?term=daft%20%26%20punk&types=songs&offset=25' },
	        artists: { data: [item('artists', 2)] },
	      } } };
	    }
	    if (path === '/v1/me/library/albums' && params.offset === '100') {
	      return { data: { data: [item('library-albums', 'l.101')] } };
	    }
	    if (path === '/v1/me/library/albums') return { data: {
	      data: Array.from({ length: 100 }, (_, i) => item('library-albums', 'l.' + (i + 1))),
	      next: '/v1/me/library/albums?offset=100',
	    } };
	    if (path === '/v1/me/library/playlists' || path === '/v1/me/recent/played') return { data: { data: [] } };
	    if (path === '/v1/catalog/ca/artists/2/albums') return { data: { data: [item('albums', 3)] } };
	    if (path === '/v1/catalog/ca/albums/3/tracks') return { data: { data: [item('songs', 4)] } };
	    if (path === '/v1/me/library/albums/l.101/catalog') return { data: { data: [item('albums', 3)] } };
	    if (path === '/v1/me/favorites' || path === '/v1/me/library') {
	      if (params['ids[albums]'] !== '3' || options.fetchOptions.method !== 'POST') throw new Error('invalid mutation');
	      return { response: { status: 202 } };
	    }
	    throw new Error('unexpected path: ' + path);
	  } } };
	  window.MusicKit = { getInstance: () => mk };
	})()`, nil)
	e := &Engine{ctx: ctx}
	catalog, err := e.Search("daft & punk")
	if err != nil || len(catalog.Artists) != 1 || catalog.Artists[0].Kind != "artist" {
		t.Fatalf("catalog = %+v, %v", catalog, err)
	}
	songs, err := e.More("song", catalog.Next["song"])
	if err != nil || len(songs.Items) != 1 || songs.Items[0].ID != "26" || songs.Next != "" {
		t.Fatalf("search continuation = %+v, %v", songs, err)
	}
	library, err := e.Library()
	if err != nil || len(library.Albums) != 100 {
		t.Fatalf("library albums = %d, %v", len(library.Albums), err)
	}
	more, err := e.More("album", library.Next["album"])
	if err != nil || len(more.Items) != 1 || more.Items[0].ID != "l.101" || !more.Items[0].Library {
		t.Fatalf("library continuation = %+v, %v", more, err)
	}
	albums, err := e.Details(catalog.Artists[0])
	if err != nil || len(albums.Items) != 1 || albums.Items[0].Kind != "album" {
		t.Fatalf("artist details = %+v, %v", albums, err)
	}
	tracks, err := e.Details(albums.Items[0])
	if err != nil || len(tracks.Items) != 1 || tracks.Items[0].ID != "4" {
		t.Fatalf("album details = %+v, %v", tracks, err)
	}
	if err := e.AddToLibrary(albums.Items[0]); err != nil {
		t.Fatal(err)
	}
	if err := e.Favorite(more.Items[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.More("album", "https://example.com/v1/me/library"); err == nil {
		t.Fatal("foreign continuation URL was accepted")
	}
}

func TestLargeQueueEditingAndRestore(t *testing.T) {
	ctx := testPage(t)
	eval(t, ctx, `(() => {
	  const queue = items => ({
	    position: 4,
	    entries: items.map((item, index) => ({ item, isAutoplay: index > 200 })),
	    get items() { return this.entries.map(entry => entry.item); },
	    queueItem(i) { return this.entries[i]; },
	    spliceQueueItems(i, count, entries = []) { this.entries.splice(i, count, ...entries); },
	    splice(i, count, items) { this.spliceQueueItems(i, count, items.map(item => ({ item }))); },
	  });
	  const item = id => ({ id, attributes: { name: id } });
	  const mk = window.__mock = {
	    queue: queue(Array.from({ length: 250 }, (_, i) => item(String(i)))),
	    isAuthorized: true,
	    setQueue(options) {
	      this.queue = queue(options.songs.map(item));
	      this.queue.position = options.startWith;
	      return new Promise(() => {});
	    },
	    play() {
	      this.nowPlayingItem = this.queue.items[this.queue.position];
	      this.playbackState = 2;
	      return new Promise(() => {});
	    },
	    seekToTime(seconds) { this.currentPlaybackTime = seconds; },
	    changeToMediaAtIndex(index) { this.queue.position = index; },
	  };
	  window.MusicKit = { getInstance: () => mk };
	})()`, nil)
	e := &Engine{ctx: ctx}
	if state, err := e.State(); err != nil || len(state.Queue) != 250 {
		t.Fatalf("queue count = %d, %v", len(state.Queue), err)
	}
	if err := e.MoveQueue(220, 1); err != nil {
		t.Fatal(err)
	}
	waitForJS(t, ctx, `window.__mock.queue.items[1].id === '220' && window.__mock.queue.entries[1].isAutoplay && window.__mock.queue.position === 5`, time.Second)
	if err := e.RemoveQueue(1); err != nil {
		t.Fatal(err)
	}
	if err := e.RemoveQueue(4); err == nil || !strings.Contains(err.Error(), "currently playing") {
		t.Fatalf("remove current returned %v", err)
	}
	if err := e.JumpTo(230); err != nil {
		t.Fatal(err)
	}
	waitForJS(t, ctx, `window.__mock.queue.position === 230`, time.Second)
	if err := e.RestoreQueue([]string{"4", "i.3", "4"}, 2, 42*time.Second); err != nil {
		t.Fatal(err)
	}
	waitForJS(t, ctx, `window.__mock.currentPlaybackTime === 42`, time.Second)
	state, err := e.State()
	if err != nil || state.QueuePos != 2 || len(state.Queue) != 3 || state.Queue[1].ID != "i.3" || state.Now.ID != "4" {
		t.Fatalf("restored queue = %+v, %v", state, err)
	}
}
