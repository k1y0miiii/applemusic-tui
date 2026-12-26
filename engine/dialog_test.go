package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/chromedp"
)

// Opening a native dialog emits DOM.topLayerElementsUpdated. Exercise the
// actual CDP path, including the browser logger used by the terminal app.
func TestBrowserDialogEvent(t *testing.T) {
	ctx, cancel := chromedp.NewContext(context.Background(), browserErrors(func(format string, args ...any) {
		if text := fmt.Sprintf(format, args...); strings.Contains(text, "EventTopLayerElementsUpdated") {
			t.Errorf("browser event leaked to stderr: %s", text)
		}
	}))
	defer cancel()
	event := make(chan struct{}, 1)
	chromedp.ListenTarget(ctx, func(ev any) {
		if _, ok := ev.(*dom.EventTopLayerElementsUpdated); ok {
			select {
			case event <- struct{}{}:
			default:
			}
		}
	})
	if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
		t.Fatal(err)
	}
	eval(t, ctx, `(()=>{
 window.MusicKit = {getInstance: () => ({})};
 const d=document.body.appendChild(document.createElement('dialog'));
 d.textContent="Confirm playback";
 d.showModal();
 })()`, nil)
	select {
	case <-event:
	case <-time.After(3 * time.Second):
		t.Fatal("missing top layer event")
	}
	e := &Engine{ctx: ctx, park: true}
	if st, err := e.State(); err != nil || !st.DialogOpen {
		t.Fatalf("modal missing: %+v %v", st, err)
	}
	eval(t, ctx, `document.querySelector("dialog").close()`, nil)
	if st, err := e.State(); err != nil || st.DialogOpen {
		t.Fatalf("closed dialog still reported: %+v %v", st, err)
	}
}

func TestEnterOnCurrentPausedTrackResumes(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	eval(t, ctx, `window.mk = {playbackState:3, queue:{items:[{}],position:0}, calls:0,
	  play(){this.calls++; this.playbackState=2;}};
	  window.MusicKit = {getInstance: () => mk};`, nil)
	for range 2 {
		if err := e.JumpTo(0); err != nil {
			t.Fatal(err)
		}
		waitForJS(t, ctx, `!window.__amtuiJumpRunning && mk.calls === 1`, time.Second)
	}
}

func TestRestrictedPlaybackReportedWhileQueuePromisePending(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	e.watchRestrictions()
	eval(t, ctx, `window.mk = {
	  isAuthorized:true,
	  setQueue(){
	    if(!navigator.userActivation.isActive) throw new Error("missing user gesture");
	    console.error("subscriber for mediaPlaybackError at 0 threw an error",
	      new Error("MKError: [mk-007] CONTENT_RESTRICTED; Content restricted"));
	    return new Promise(() => {});
	  }
	};
	window.MusicKit = {getInstance: () => mk};`, nil)
	if err := e.Play("song", "123"); err != nil {
		t.Fatal(err)
	}
	for _, read := range []func() (State, error){e.Snapshot, e.State} {
		st, err := read()
		if err != nil || st.Err != ContentRestricted {
			t.Fatalf("missing content restriction: %+v %v", st, err)
		}
	}
	eval(t, ctx, `console.error("unrelated error")`, nil)
	if st, err := e.State(); err != nil || st.Err != "" {
		t.Fatalf("stale restriction: %+v %v", st, err)
	}
	eval(t, ctx, `mk.setQueue = () => Promise.reject(new Error("Content restricted"))`, nil)
	if err := e.Play("song", "456"); err != nil {
		t.Fatal(err)
	}
	if st, err := e.State(); err != nil || st.Err != ContentRestricted {
		t.Fatalf("missing rejected queue: %+v %v", st, err)
	}
}

func TestRestrictedQueueAndCatalog(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	eval(t, ctx, `(()=>{
	  const items = [{id:"x", type:"songs", attributes:{contentRating:"explicit"}},
	                 {id:"y", type:"songs", isRestricted:true}, {id:"z",type:"songs"}];
	  const mk = window.mk = {
	    isAuthorized:true, playbackState:3, queue:{items,position:0,isRestricted:true}, calls:0,
	    api:{music: async () => ({data:{results:{songs:{data:items}}}})},
	    changeToMediaAtIndex(i){this.queue.position=i; this.calls++}
	  };
	  window.MusicKit = {getInstance: () => mk};
	})()`, nil)
	st, err := e.State()
	if err != nil || !st.RestrictExplicit() || len(st.Queue) != 3 || !st.Queue[0].Explicit || !st.Queue[1].Restricted {
		t.Fatalf("queue flags missing: %+v %v", st, err)
	}
	s, err := e.Search("test")
	if err != nil || len(s.Songs) != 3 || !s.Songs[0].Explicit || !s.Songs[1].Restricted {
		t.Fatalf("search flags missing: %+v %v", s, err)
	}
	for _, to := range []string{"stale", "z", "z"} {
		if err := e.SkipRestricted(0, "x", 2, to); err != nil {
			t.Fatal(err)
		}
	}
	waitForJS(t, ctx, `mk.queue.position === 2 && mk.calls === 1`, time.Second)
}

func TestToggleBrowserPreservesTab(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx, park: true}
	eval(t, ctx, `window.MusicKit = {getInstance: () => ({isAuthorized:true})}`, nil)
	for _, visible := range []bool{true, false} {
		if err := e.ToggleBrowser(); err != nil {
			t.Fatal(err)
		}
		if st, err := e.State(); err != nil || st.BrowserVisible != visible || !st.Authed {
			t.Fatalf("tab state after toggle: %+v %v", st, err)
		}
	}
}

func TestBrowserProfilePersistsAfterQuit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><body>test</body></html>"))
	}))
	defer server.Close()
	dir := t.TempDir()
	openProfile := func() *Engine {
		alloc, stop := chromedp.NewExecAllocator(context.Background(),
			append(chromedp.DefaultExecAllocatorOptions[:], chromedp.UserDataDir(dir))...)
		ctx, cancel := chromedp.NewContext(alloc)
		e := &Engine{ctx: ctx, cancels: []context.CancelFunc{cancel, stop}}
		t.Cleanup(e.Close)
		if err := chromedp.Run(ctx, chromedp.Navigate(server.URL)); err != nil {
			t.Fatal(err)
		}
		return e
	}
	first := openProfile()
	eval(t, first.ctx, `localStorage.setItem("test-choice","off")`, nil)
	first.Close()
	second := openProfile()
	var got string
	eval(t, second.ctx, `localStorage.getItem("test-choice")`, &got)
	if got != "off" {
		t.Fatalf("profile setting after restart = %q", got)
	}
}

func TestUnavailablePlaybackAndLateRejection(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	eval(t, ctx, `
	  const item = {id:"x",attributes:{contentRating:"explicit"}};
	  const mk = {isAuthorized:true, playbackState:3, queue:{items:[item,{id:"y"}],position:0},
	    play(){return new Promise((_,reject)=>window.failPlay=reject)}
	  };
	  window.MusicKit = {getInstance:()=>mk};
	`, nil)
	play := func() {
		t.Helper()
		eval(t, ctx, "window.failPlay=null", nil)
		if err := e.JumpTo(0); err != nil {
			t.Fatal(err)
		}
		waitForJS(t, ctx, "!!window.failPlay", time.Second)
	}
	play()
	eval(t, ctx, `item.isUnavailable=true; failPlay({reason:"CONTENT_UNAVAILABLE"})`, nil)
	st, err := e.State()
	if err != nil || st.Err != "play: mk-160 CONTENT_UNAVAILABLE" || len(st.Queue) != 2 || !st.Queue[0].Unavailable || st.Queue[0].Restricted || st.Queue[1].Unavailable {
		t.Fatalf("unexpected asset failure: %+v %v", st, err)
	}
	play()
	eval(t, ctx, `mk.queue.position=1; failPlay(Error("[mk-160] CONTENT_UNAVAILABLE"))`, nil)
	if st, err := e.State(); err != nil || st.Err != "" || st.QueuePos != 1 {
		t.Fatalf("stale playback error affected new song: %+v %v", st, err)
	}
}

func TestWebAccountRestrictionIsIndependentOfPlayer(t *testing.T) {
	ctx := testPage(t)
	e := &Engine{ctx: ctx}
	eval(t, ctx, `
	  const mk = {isAuthorized:true, restrictedEnabled:false, queue:{items:[],isRestricted:false},
	    api:{music: async path => {
	      if (path === '/v1/me/social-profile') throw Error('no profile');
	      if (path === '/v1/me/storefront') return {data:{data:[{id:'us'}]}};
	      if (path !== '/v1/me/account') throw Error('unexpected path');
	      window.accountLookups++;
	      return {data:{data:[{attributes:await window.readAccount()}]}};
	    }}
	  };
	  window.accountLookups=0;
	  window.MusicKit={getInstance:()=>mk};
	`, nil)
	if _, err := e.State(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Snapshot(); err != nil {
		t.Fatal(err)
	}
	var lookups int
	eval(t, ctx, "window.accountLookups", &lookups)
	if lookups != 0 {
		t.Fatal("polling fetched the account")
	}
	for _, tc := range []struct {
		name, body string
		want       *bool
	}{
		{"blocked despite profile off", `({restrictions:{music:"explicit"}})`, new(true)},
		{"no restriction listed", `({restrictions:{}})`, new(false)},
		{"missing", `({})`, nil},
		{"different schema", `({restrictions:{music:"unknown"}})`, nil},
		{"malformed", `({restrictions:[]})`, nil},
		{"request rejected", `Promise.reject(Error("denied"))`, nil},
		{"no response", `new Promise(()=>{})`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eval(t, ctx, "window.readAccount=()=>"+tc.body+";void 0", nil)
			a, err := e.Account()
			if err != nil || a.Country != "us" || a.Name != "" {
				t.Fatalf("profile fallback: %+v %v", a, err)
			}
			got := a.ExplicitRestricted
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("restriction = %v, want %v", got, tc.want)
			}
			if st, err := e.State(); err != nil || st.RestrictExplicit() {
				t.Fatalf("unexpected filter change: %+v %v", st, err)
			}
		})
	}
}
