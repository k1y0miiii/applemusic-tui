package engine

import (
	"encoding/base64"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
)

func TestMusicKitPreferencesOnStartupAndReload(t *testing.T) {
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
		if err != nil || st.ProfileFilter == nil || *st.ProfileFilter || st.QueueFilter == nil || !*st.QueueFilter {
			t.Fatalf("expected profile off and original queue on: %+v, %v", st, err)
		}
		var autoplay bool
		eval(t, ctx, "mk.autoplayEnabled", &autoplay)
		if !autoplay {
			t.Fatal("infinity autoplay was not enabled")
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
}

func TestMusicKitPreferencesAreIndependent(t *testing.T) {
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
			eval(t, ctx, "window.mk = {"+tc.properties+"}; window.MusicKit = {getInstance: () => mk}", nil)
			if err := configurePlayer(ctx); err != nil {
				t.Fatal(err)
			}
			var ok bool
			eval(t, ctx, tc.check, &ok)
			if st, err := e.State(); err != nil || !ok || st.ProfileFilter == nil || *st.ProfileFilter != tc.restricted {
				t.Fatalf("check=%t state=%+v err=%v", ok, st, err)
			}
		})
	}
}
