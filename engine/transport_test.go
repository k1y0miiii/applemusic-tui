package engine

import "testing"

func TestRemoteObservationAndIdempotentControls(t *testing.T) {
	ctx := testPage(t)
	eval(t, ctx, `(()=>{
 const mk={playbackState:2,isAuthorized:true, pause(){this.calls++;this.playbackState=3}, calls:0}
 window.MusicKit={getInstance:()=>mk}
 window.__amtuiErr='pending playback error'
 })()`, nil)
	e := &Engine{ctx: ctx}
	s, err := e.Snapshot()
	if err != nil || !s.Playing {
		t.Fatalf("snapshot: %v, %v", s, err)
	}
	for _, playing := range []bool{true, false, false} {
		if err := e.SetPlaying(playing); err != nil {
			t.Fatal(err)
		}
	}
	var calls int
	eval(t, ctx, "MusicKit.getInstance().calls", &calls)
	if calls != 1 {
		t.Fatalf("pause called %d times", calls)
	}
	s, err = e.State()
	if err != nil || s.Err != "pending playback error" {
		t.Fatalf("observer consumed error: %v, %v", s, err)
	}
	s, err = e.State()
	if err != nil || s.Err != "" {
		t.Fatalf("error should be consumed once: %v, %v", s, err)
	}
}
