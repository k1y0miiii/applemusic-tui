package engine

import (
	"encoding/base64"
	"os"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
)

func TestMusicKitPreferencesOnStartupAndReload(t *testing.T) {
	t.Setenv("AMTUI_WEB_SETTINGS", "0")
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	const player = `
	  const mk = {
	    isAuthorized: true, isRestricted: true, autoplayEnabled: false,
	    restrictedEnabled: true, queue: {items: [], isRestricted: true}
	  };
	  window.MusicKit = {getInstance: () => mk};
	`
	check := func() {
		t.Helper()
		st, err := e.State()
		if err != nil || st.WebSettings || st.ProfileFilter == nil || *st.ProfileFilter || st.QueueFilter == nil || !*st.QueueFilter {
			t.Fatalf("expected profile off and original queue on: %+v, %v", st, err)
		}
		var autoplay bool
		eval(t, ctx, "mk.autoplayEnabled", &autoplay)
		if autoplay {
			t.Fatal("enabled recommendations on an empty queue")
		}
		eval(t, ctx, `mk.nowPlayingItem = {id: "x"}; mk.queue.items = [mk.nowPlayingItem];
		  mk.queue.position = 0; mk.playbackState = 2`, nil)
		if _, err := e.Snapshot(); err != nil {
			t.Fatal(err)
		}
		eval(t, ctx, "mk.autoplayEnabled", &autoplay)
		if autoplay {
			t.Fatal("snapshot changed preferences")
		}
		if _, err := e.State(); err != nil {
			t.Fatal(err)
		}
		eval(t, ctx, "mk.autoplayEnabled", &autoplay)
		if !autoplay {
			t.Fatal("recommendations missing after successful playback")
		}
	}
	eval(t, ctx, player, nil)
	if err := configurePlayer(ctx); err != nil {
		t.Fatal(err)
	}
	check()

	// Polling must not continually overwrite a preference changed in Chrome.
	eval(t, ctx, "mk.restrictedEnabled = true", nil)
	if st, err := e.State(); err != nil || !st.RestrictExplicit() {
		t.Fatalf("preference changed during polling: %+v, %v", st, err)
	}

	// Run the actual R navigation with a fresh, initially restricted instance.
	// Serve the page entirely inside Chromium without contacting Apple.
	body := base64.StdEncoding.EncodeToString([]byte(`<link rel="icon" href="data:,"><script>` + player + `</script>`))
	chromedp.ListenTarget(ctx, func(event any) {
		if req, ok := event.(*fetch.EventRequestPaused); ok {
			go func() {
				reply := fetch.FulfillRequest(req.RequestID, 200).
					WithResponseHeaders([]*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/html"}}).
					WithBody(body)
				if err := chromedp.Run(ctx, reply); err != nil && ctx.Err() == nil {
					t.Errorf("serving test page: %v", err)
				}
			}()
		}
	})
	if err := chromedp.Run(ctx, fetch.Enable()); err != nil {
		t.Fatal(err)
	}
	if err := e.Reload(); err != nil {
		t.Fatal(err)
	}
	check()

	// t.Setenv above restores the original environment when the test ends.
	if err := os.Unsetenv("AMTUI_WEB_SETTINGS"); err != nil {
		t.Fatal(err)
	}
	if err := e.Reload(); err != nil {
		t.Fatal(err)
	}
	eval(t, ctx, `mk.setQueue = () => {
	  mk.nowPlayingItem = {id:"x"}; mk.queue.items = [mk.nowPlayingItem];
	  mk.queue.position = 0; mk.playbackState = 2;
	}`, nil)
	if err := e.Play("song", "x"); err != nil {
		t.Fatal(err)
	}
	if st, err := e.State(); err != nil || !st.WebSettings || !st.RestrictExplicit() || !st.Playing {
		t.Fatalf("web settings mode after reload: %+v %v", st, err)
	}
	var enabled bool
	eval(t, ctx, "mk.autoplayEnabled", &enabled)
	if enabled {
		t.Fatal("web settings mode changed autoplay")
	}
}

func TestDefaultStartupKeepsWebPreferences(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	eval(t, ctx, `
	  const item = {id:"x"}, mk = {
	    isAuthorized:true, playbackState:2, nowPlayingItem:item, queue:{items:[item],position:0},
	    restrictedEnabled:true, autoplayEnabled:false
	  };
	  window.MusicKit = {getInstance:()=>mk};
	`, nil)
	for _, value := range []string{"unset", "", "1"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("AMTUI_WEB_SETTINGS", value)
			if value == "unset" {
				if err := os.Unsetenv("AMTUI_WEB_SETTINGS"); err != nil {
					t.Fatal(err)
				}
			}
			if err := configurePlayer(ctx); err != nil {
				t.Fatal(err)
			}
			st, err := e.State()
			if err != nil || !st.WebSettings || !st.RestrictExplicit() {
				t.Fatalf("expected web filter to remain on: %+v %v", st, err)
			}
			var enabled bool
			eval(t, ctx, "mk.autoplayEnabled", &enabled)
			if enabled {
				t.Fatal("startup changed autoplay")
			}
		})
	}
}

func TestMusicKitPreferencesAreIndependent(t *testing.T) {
	t.Setenv("AMTUI_WEB_SETTINGS", "0")
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	for _, tc := range []struct {
		name, properties, check string
		restricted              bool
	}{
		{"missing setting", "isRestricted:true", "mk.autoplayEnabled && !('restrictedEnabled' in mk)", true},
		{"setter rejected", "get restrictedEnabled(){return true}, set restrictedEnabled(v){throw Error('denied')}", "mk.autoplayEnabled", true},
		{"autoplay rejected", "restrictedEnabled:true, set autoplayEnabled(v){throw Error('denied')}", "mk.restrictedEnabled === false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eval(t, ctx, "window.mk = {playbackState:2, nowPlayingItem:{id:'x'}, queue:{items:[{id:'x'}],position:0},"+tc.properties+"}; window.MusicKit = {getInstance: () => mk}", nil)
			if err := configurePlayer(ctx); err != nil {
				t.Fatal(err)
			}
			st, err := e.State()
			var ok bool
			eval(t, ctx, tc.check, &ok)
			if err != nil || !ok || st.ProfileFilter == nil || *st.ProfileFilter != tc.restricted {
				t.Fatalf("check=%t state=%+v err=%v", ok, st, err)
			}
		})
	}
}

func TestRecommendationsWaitForPlaybackAndRespectManualToggle(t *testing.T) {
	t.Setenv("AMTUI_WEB_SETTINGS", "0")
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	eval(t, ctx, `
	  const item = {id:"x"}, mk = {
	    nowPlayingItem:item, queue:{items:[item],position:0},
	    playbackState:3, autoplayEnabled:false,
	    setQueue(){return new Promise(()=>{})}
	  };
	  window.MusicKit = {getInstance:()=>mk};
	`, nil)
	if err := configurePlayer(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.Play("song", "x"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		js   string
		want bool
	}{
		{"mk.playbackState=3", false},
		{"mk.playbackState=2; item.isUnavailable=true", false},
		{"item.isUnavailable=false", true},
		{"mk.autoplayEnabled=false", false},
	} {
		eval(t, ctx, tc.js, nil)
		if _, err := e.State(); err != nil {
			t.Fatal(err)
		}
		var got bool
		eval(t, ctx, "mk.autoplayEnabled", &got)
		if got != tc.want {
			t.Fatalf("after %s autoplay = %v", tc.js, got)
		}
	}
}
