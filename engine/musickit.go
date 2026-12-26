package engine

// MusicKit JS snippets evaluated in the music.apple.com page context.
// Action snippets end with `return true` so Evaluate always has a value.

const stateJS = statePrefix + "window.__amtuiErr = '';" + autoplayJS + stateBody
const snapshotJS = statePrefix + stateBody
const statePrefix = `(async () => {
  const mk = MusicKit.getInstance();
  const err = window.__amtuiErr || '';
  `

// Only the primary poll can enable recommendations. A queue replacement
// may still be pending or fail, leaving MusicKit without a station seed.
// An unset flag means the user opted to keep the web player preferences.
const autoplayJS = `
  if (window.__amtuiAutoplayPending && !err && mk.playbackState === 2) {
    const queue = mk.queue, item = queue && queue.items && queue.items[queue.position];
    if (item && item.id && mk.nowPlayingItem && mk.nowPlayingItem.id &&
        !item.isRestricted && !item.isUnavailable) {
      window.__amtuiAutoplayPending = false;
      try {
        if (!mk.autoplayEnabled) mk.autoplayEnabled = true;
      } catch (e) {}
    }
  }
`

const dialogJS = `
  const dialogOpen = () => Array.from(document.querySelectorAll(
    'dialog[open], [role="alertdialog"], [aria-modal="true"]'
  )).some(el => el.getClientRects().length && el.getAttribute('aria-hidden') !== 'true' &&
    getComputedStyle(el).visibility === 'visible');
`

const stateBody = dialogJS + `
  const fmt = (x) => {
    const a = (x && x.attributes) || {};
    return {
      id: String((x && x.id) || (a.playParams && a.playParams.id) || ''),
      kind: (x && x.type || '').replace(/^library-/, '').replace(/s$/, '') || 'song',
      restricted: !!x && x.isRestricted === true,
      unavailable: !!x && x.isUnavailable === true,
      explicit: a.contentRating === 'explicit' || (!!x && x.isExplicitItem === true),
      catalogID: String((a.playParams && (a.playParams.catalogId || a.playParams.globalId)) || ''),
      title: a.name || '',
      artist: a.artistName || '',
      album: a.albumName || '',
      durMs: a.durationInMillis || 0,
      // Template URL with {w}/{h} placeholders; the Go side picks the size.
      art: (a.artwork && a.artwork.url) || '',
    };
  };
  const q = mk.queue;
  // Read back the live setting. Older MusicKit builds only expose it on
  // StoreKit, and isRestricted can still reflect an earlier sign-in.
  let filter;
  try { filter = mk.restrictedEnabled; } catch (e) {}
  if (typeof filter !== 'boolean') {
    const store = mk._playbackController && mk._playbackController.storekit;
    filter = store && typeof store.restrictedEnabled === 'boolean'
      ? store.restrictedEnabled : mk.isRestricted;
  }
  const mip = (mk.services && mk.services.mediaItemPlayback) || mk._mediaItemPlayback;
  const cp = mip && mip._currentPlayer;
  const audio = document.querySelector('audio');
  const buffer = cp && cp._buffer;
  const mediaSource = buffer && buffer.mediaSource;
  const hasSourceBuffer = !!(
    mediaSource &&
    mediaSource.sourceBuffers &&
    mediaSource.sourceBuffers.length > 0
  );
  const initializing = !!(
    (cp && cp._deferredPlay) ||
    (mk.nowPlayingItem && mk.playbackState === 1) ||
    (mk.nowPlayingItem && audio && !audio.paused && audio.readyState < 2)
  );
  const mseFullyUsable = !!(
    mediaSource &&
    hasSourceBuffer &&
    (mediaSource.readyState === 'ended' || buffer.isFullyBuffered === true)
  );
  // Raw/non-MSE assets have no MediaSource. playbackState plus HAVE_FUTURE_DATA
  // is the safe fallback; an MSE pipeline without attached data stays below it.
  const nonMSEReady = !mediaSource;
  const engineReady = !!(
    mk.playbackState === 2 &&
    audio &&
    audio.readyState >= 3 &&
    !(cp && cp._deferredPlay) &&
    (mseFullyUsable || nonMSEReady)
  );
  const hiddenStall = !!(
    document.visibilityState === 'hidden' &&
    initializing &&
    mk.playbackState !== 2 &&
    cp &&
    cp._deferredPlay &&
    mediaSource &&
    mediaSource.readyState === 'closed' &&
    !hasSourceBuffer &&
    audio &&
    audio.readyState === 0
  );
  return JSON.stringify({
    err,
    dialogOpen: dialogOpen(),
    profileFilter: typeof filter === 'boolean' ? filter : null,
    queueFilter: q && typeof q.isRestricted === 'boolean' ? q.isRestricted : null,
    // A session can die mid-run; the UI watches this to re-run the login flow.
    authed: mk.isAuthorized === true,
    playing: mk.playbackState === 2,
    initializing,
    engineReady,
    hiddenStall,
    eq: !!(window.__amtuiEQ && audio && window.__amtuiEQ.graphs.has(audio)),
    pos: mk.currentPlaybackTime || 0,
    dur: mk.currentPlaybackDuration || 0,
    volume: Math.round((mk.volume || 0) * 100),
    shuffle: (mk.shuffleMode || 0) === 1,
    repeat: mk.repeatMode || 0,
    now: mk.nowPlayingItem ? fmt(mk.nowPlayingItem) : null,
    queuePos: q ? q.position : -1,
    queue: q ? q.items.map(fmt) : [],
  });
})()`

// Account details are loaded only when the panel opens. Read the web
// account restriction separately from MusicKit's local and queue flags.
const accountJS = `(async () => {
  const mk = MusicKit.getInstance();
  const first = async (path) => {
    try {
      const r = await mk.api.music(path);
      const d = r && r.data && r.data.data;
      return (d && d[0]) || null;
    } catch (e) {
      return null;
    }
  };
  const [profile, store, account] = await Promise.all([
    first('/v1/me/social-profile'),
    first('/v1/me/storefront'),
    Promise.race([first('/v1/me/account'), new Promise(resolve => setTimeout(resolve, 2000, null))]),
  ]);
  const restrictions = account?.attributes?.restrictions;
  // Apple reports {music:"explicit"} when explicit songs are blocked
  // and {} when no restriction is listed. Never infer access from an error.
  let explicitRestricted = null;
  if (restrictions && typeof restrictions === 'object' && !Array.isArray(restrictions)) {
    if (restrictions.music === 'explicit') explicitRestricted = true;
    else if (!('music' in restrictions)) explicitRestricted = false;
  }
  const pa = (profile && profile.attributes) || {};
  const sa = (store && store.attributes) || {};
  return JSON.stringify({
    explicitRestricted,
    name: pa.name || '',
    handle: pa.handle || '',
    storefront: sa.name || '',
    country: (store && store.id) || mk.storefrontId || '',
  });
})()`

// unauthorize() drops the MusicKit user token. It is fired rather than awaited
// for the same reason as every other action here; SignOut waits on isAuthorized.
const signOutJS = `(() => { MusicKit.getInstance().unauthorize(); return true; })()`

// Actions are fire-and-forget: MusicKit promises sometimes never resolve
// (awaiting them held the engine mutex until the 10s deadline), and the
// 500ms state poll picks up the real result anyway. Rejections are recorded
// in window.__amtuiErr and surfaced by the next state poll.

// trap(name) attaches a rejection recorder to a promise.
const trapJS = `const trap = (name) => (p) => { if (p && p.catch) p.catch((e) => { window.__amtuiErr = name + ': ' + ((e && e.message) || e); }); };`

// MusicKit action promises can remain pending after the action has succeeded.
// Wait for observable state instead: cold DRM setup to finish, audio to
// play/pause, or the queue position to move.
const playerWaitJS = `
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const mipOf = (mk) => (mk.services && mk.services.mediaItemPlayback) || mk._mediaItemPlayback;
  const cpOf = (mk) => {
    const mip = mipOf(mk);
    return mip && mip._currentPlayer;
  };
  const waitFor = async (condition, timeout, label) => {
    const deadline = Date.now() + timeout;
    while (!condition()) {
      if (Date.now() >= deadline) throw new Error('timeout waiting for ' + label);
      await sleep(25);
    }
  };
  const waitForColdStart = (mk) =>
    waitFor(() => {
      const cp = cpOf(mk);
      return !cp || !cp._deferredPlay;
    }, 30000, 'initial Apple Music playback');
`

// Pause and resume only through MusicKit so its PlayActivity state stays in
// sync. During the first DRM load, wait for _deferredPlay instead of starting
// overlapping operations. Never await play/pause promises themselves.
const playPauseJS = `(() => {
  ` + trapJS + playerWaitJS + `
  const mk = MusicKit.getInstance();
  const el = document.querySelector('audio');
  const playing = mk.playbackState === 2 && (!el || !el.paused);
  if (window.__amtuiTransportRunning) return true;
  window.__amtuiTransportRunning = true;
  const toggle = async () => {
    try {
      await waitForColdStart(mk);
      const mip = mipOf(mk);
      const cp = cpOf(mk);
      if (playing) {
        if (cp && cp.pause) trap('pause')(cp.pause());
        else if (mip && mip.pause) trap('pause')(mip.pause());
        else if (mk.pause) trap('pause')(mk.pause());
        else if (el) el.pause();
        await waitFor(() => {
          const audio = document.querySelector('audio');
          return !audio || audio.paused || mk.playbackState !== 2;
        }, 3000, 'pause');
        return;
      }

      const started = () => {
        const audio = document.querySelector('audio');
        return !!audio && !audio.paused && audio.readyState >= 2;
      };
      // startPlaying may already be completing the cold start.
      if (started()) return;
      if (cp && cp.play) trap('resume')(cp.play(true));
      else if (mip && mip.play) trap('resume')(mip.play());
      else trap('resume')(mk.play());
      await waitFor(started, 3000, 'resume');
    } finally {
      window.__amtuiTransportRunning = false;
    }
  };
  trap(playing ? 'pause' : 'resume')(toggle());
  return true;
})()`

// Apply the web player's preferences once per startup or reload. Guard
// against creating a shadow property on SDKs without restrictedEnabled.
// Wait for playback before enabling recommendations.
const configurePlayerJS = `(() => {
  const mk = MusicKit.getInstance();
  try {
    if ('restrictedEnabled' in mk) mk.restrictedEnabled = false;
  } catch (e) {}
  window.__amtuiAutoplayPending = true;
  return true;
})()`

const nextJS = `(() => {
  ` + trapJS + `
  trap('next')(MusicKit.getInstance().skipToNextItem());
  return true;
})()`
const prevJS = `(() => {
  ` + trapJS + `
  trap('prev')(MusicKit.getInstance().skipToPreviousItem());
  return true;
})()`

const seekJS = `(() => {
  ` + trapJS + `
  trap('seek')(MusicKit.getInstance().seekToTime(%f));
  return true;
})()`

const volumeJS = `(() => { MusicKit.getInstance().volume = %f; return true; })()`

// eqJS builds/updates a Web Audio graph on the current <audio> element: a
// preamp GainNode (anti-clip headroom) feeding 10 BiquadFilterNodes (low/high
// shelf on the ends, peaking in between) into the destination. The
// AudioContext is shared (window.__amtuiEQ) but the graph is per-element,
// since createMediaElementSource can only be called once per element; a
// WeakMap keys the graph by element so a track change or reload reuses it
// instead of throwing. An element that failed once (already wired by someone
// else, Context creation blocked, …) is remembered and never retried.
const eqJS = `(() => {
  try {
    const gains = %s;
    const preampDb = %f;
    const freqs = [32, 64, 125, 250, 500, 1000, 2000, 4000, 8000, 16000];
    const state = window.__amtuiEQ || (window.__amtuiEQ = {
      ctx: null, graphs: new WeakMap(), failed: new WeakSet(),
    });
    const audio = document.querySelector('audio');
    if (!audio) return true; // nothing to attach to yet — next poll retries
    if (state.failed.has(audio)) return true;
    if (!state.ctx) {
      state.ctx = new (window.AudioContext || window.webkitAudioContext)();
    }
    const ctx = state.ctx;
    if (ctx.state === 'suspended') ctx.resume().catch(() => {});
    let g = state.graphs.get(audio);
    if (!g) {
      const source = ctx.createMediaElementSource(audio);
      const preamp = ctx.createGain();
      const filters = freqs.map((f, i) => {
        const filt = ctx.createBiquadFilter();
        filt.frequency.value = f;
        filt.Q.value = 1.41;
        filt.type = i === 0 ? 'lowshelf' : i === freqs.length - 1 ? 'highshelf' : 'peaking';
        return filt;
      });
      source.connect(preamp);
      let node = preamp;
      for (const filt of filters) {
        node.connect(filt);
        node = filt;
      }
      node.connect(ctx.destination);
      g = { preamp, filters };
      state.graphs.set(audio, g);
    }
    g.preamp.gain.value = Math.pow(10, preampDb / 20);
    gains.forEach((db, i) => { g.filters[i].gain.value = db; });
    return true;
  } catch (e) {
    const audio = document.querySelector('audio');
    if (audio && window.__amtuiEQ) window.__amtuiEQ.failed.add(audio);
    window.__amtuiErr = 'eq: ' + ((e && e.message) || e);
    return true;
  }
})()`

const shuffleJS = `(() => {
  const mk = MusicKit.getInstance();
  mk.shuffleMode = mk.shuffleMode === 1 ? 0 : 1;
  return true;
})()`

const repeatJS = `(() => {
  const mk = MusicKit.getInstance();
  mk.repeatMode = ((mk.repeatMode || 0) + 1) % 3;
  return true;
})()`

// Jump by index when supported, or walk the resolved queue using skip.
// Observe queue.position because transport promises can stay pending.
// Repeated Enter updates the target of an in-progress jump.
const jumpJS = `(() => {
  ` + trapJS + playerWaitJS + `
  const mk = MusicKit.getInstance();
  const q = mk.queue;
  if (!q || !q.items || !q.items.length) return true;
  const i = %d;
  if (i < 0 || i >= q.items.length) return true;
  window.__amtuiJumpTarget = i;
  if (window.__amtuiJumpRunning) return true;
  window.__amtuiJumpRunning = true;
  const jump = async () => {
    try {
      await waitForColdStart(mk);
      if (mk.queue !== q) return;
      const initialTarget = window.__amtuiJumpTarget;
      if (initialTarget === q.position) {
        if ([0, 3, 4].includes(mk.playbackState) && typeof mk.play === 'function') {
          const item = q.items[initialTarget], generation = window.__amtuiPlayGeneration;
          const reportPlayError = (e) => {
            if (mk.queue !== q || q.position !== initialTarget || q.items[initialTarget] !== item ||
                generation !== window.__amtuiPlayGeneration || mk.playbackState === 2) return;
            window.__amtuiErr = 'play: ' + ((e && e.message) || e);
            if (e && (e.code === 'mk-160' || e.reason === 'CONTENT_UNAVAILABLE')) {
              window.__amtuiErr = 'play: mk-160 CONTENT_UNAVAILABLE';
            }
          };
          try {
            const pending = mk.play();
            if (pending && pending.catch) pending.catch(reportPlayError);
          } catch (e) {
            reportPlayError(e);
          }
        }
        return;
      }
      if (typeof mk.changeToMediaAtIndex === 'function') {
        let target = initialTarget;
        while (target !== mk.queue.position) {
          trap('jump')(mk.changeToMediaAtIndex(target));
          await waitFor(() => mk.queue !== q || mk.queue.position === target, 3000, 'queue position');
          if (mk.queue !== q) return;
          target = window.__amtuiJumpTarget;
        }
        return;
      }
      let guard = 0;
      while (guard++ < q.items.length * 2) {
        const target = window.__amtuiJumpTarget | 0;
        const queue = mk.queue;
        if (queue !== q) return;
        if (target < 0 || target >= queue.items.length) {
          throw new Error('jump target left the queue');
        }
        const before = queue.position | 0;
        if (before === target) return;
        const pending = before < target
          ? mk.skipToNextItem()
          : mk.skipToPreviousItem();
        trap('jump step')(pending);
        await waitFor(
          () => !!mk.queue && (mk.queue.position | 0) !== before,
          3000,
          'queue position'
        );
      }
      throw new Error('jump exceeded queue length');
    } finally {
      window.__amtuiJumpRunning = false;
    }
  };
  trap('jump')(jump());
  return true;
})()`

const playbackWatchdogJS = `
  const watchPlayback = (mk, generation) => setTimeout(async () => {
    const superseded = () => window.__amtuiPlayGeneration !== generation;
    const reportRecoveryError = (e) => {
      if (!superseded()) {
        window.__amtuiErr = 'recovery: ' + ((e && e.message) || e);
      }
    };
    const trapRecovery = (pending) => {
      if (pending && pending.catch) pending.catch(reportRecoveryError);
    };
    let ownsRecovery = false;
    try {
      const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
      const healthy = () => {
        const audio = document.querySelector('audio');
        return mk.playbackState === 2 || !!(audio && audio.readyState >= 2);
      };
      const configuredDelay = window.__amtuiWatchdogDelay;
      const delay = Number.isFinite(configuredDelay)
        ? Math.max(0, configuredDelay)
        : 4000;
      const watchdogDeadline = Date.now() + delay;
      while (Date.now() < watchdogDeadline) {
        if (superseded() || healthy()) return;
        await sleep(Math.min(50, watchdogDeadline - Date.now()));
      }
      if (superseded() || healthy()) return;

      const mip = (mk.services && mk.services.mediaItemPlayback) || mk._mediaItemPlayback;
      const cp = mip && mip._currentPlayer;
      const audio = document.querySelector('audio');
      const mediaSource = cp && cp._buffer && cp._buffer.mediaSource;
      const hasSourceBuffer = !!(
        mediaSource &&
        mediaSource.sourceBuffers &&
        mediaSource.sourceBuffers.length > 0
      );
      const stalled = !!(
        mk.playbackState !== 2 &&
        cp &&
        cp._deferredPlay &&
        mediaSource &&
        mediaSource.readyState === 'closed' &&
        !hasSourceBuffer &&
        audio &&
        audio.readyState === 0
      );
      if (
        !stalled ||
        window.__amtuiRecovering ||
        window.__amtuiRecoveredGeneration === generation
      ) return;
      window.__amtuiRecovering = true;
      window.__amtuiRecoveredGeneration = generation;
      ownsRecovery = true;

      cp.finishPlaybackSequence();

      const cleanupDeadline = Date.now() + 1500;
      const waitForCleanup = async () => {
        while (Date.now() < cleanupDeadline) {
          const buffer = cp._buffer;
          if (!buffer || !buffer.mediaSource || buffer.mediaSource.readyState !== 'closed') return;
          await sleep(Math.min(25, cleanupDeadline - Date.now()));
        }
      };
      const stopped = Promise.resolve(cp.stopMediaAndCleanup());
      await Promise.race([stopped, waitForCleanup()]);
      if (superseded()) return;

      const controller = mk._playbackController;
      trapRecovery(controller._changeToMediaAtIndex(
        mk.queue.position | 0,
        { userInitiated: true }
      ));
    } catch (e) {
      reportRecoveryError(e);
    } finally {
      if (ownsRecovery) window.__amtuiRecovering = false;
    }
  }, 0);
`

const playItemJS = `(() => {` + playbackWatchdogJS + `
  const mk = MusicKit.getInstance();
  const generation = window.__amtuiPlayGeneration =
    (window.__amtuiPlayGeneration | 0) + 1;
  const reportSetQueueError = (e) => {
    if (window.__amtuiPlayGeneration === generation) {
      window.__amtuiErr = 'setQueue: ' + ((e && e.message) || e);
      if (e && (e.code === 'mk-007' || e.reason === 'CONTENT_RESTRICTED')) window.__amtuiErr = 'mk-007 CONTENT_RESTRICTED';
    }
  };
  try {
    const setQueuePending = mk.setQueue({ %s: %s, startPlaying: true });
    if (setQueuePending && setQueuePending.catch) {
      setQueuePending.catch(reportSetQueueError);
    }
  } catch (e) {
    reportSetQueueError(e);
  }
  watchPlayback(mk, generation);
  return true;
})()`

const queueNextJS = `(() => {
  ` + trapJS + `
  trap('playNext')(MusicKit.getInstance().playNext({ %s: %s }));
  return true;
})()`
const queueLaterJS = `(() => {
  ` + trapJS + `
  trap('playLater')(MusicKit.getInstance().playLater({ %s: %s }));
  return true;
})()`
