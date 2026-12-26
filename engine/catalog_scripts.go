package engine

const catalogHelpersJS = `
  const mk = MusicKit.getInstance();
  const storefront = encodeURIComponent(mk.storefrontId || 'us');
  const catalog = '/v1/catalog/' + storefront;
  const request = async (path, params, options) => {
    if (!mk.api || typeof mk.api.music !== 'function') {
      throw new Error('Apple Music API is unavailable');
    }
    const r = await mk.api.music(path, params, options);
    const body = (r && r.data) || {};
    const bad = (body.errors || (r && r.errors) || [])[0];
    if (bad) throw new Error(bad.detail || bad.messageForDisplay || bad.title || 'Apple Music request failed');
    if (r && r.response && r.response.status >= 400) {
      throw new Error('Apple Music request failed (HTTP ' + r.response.status + ')');
    }
    return body;
  };
  const item = (kind, x) => {
    const a = x.attributes || {};
    const play = a.playParams || {};
    return {
      id: String(x.id), kind,
      restricted: x.isRestricted === true,
      explicit: a.contentRating === 'explicit',
      title: a.name || '', artist: a.artistName || a.curatorName || '',
      album: a.albumName || '', durMs: a.durationInMillis || 0,
      art: (a.artwork && a.artwork.url) || '',
      library: (x.type || '').startsWith('library-'),
      catalogID: String(play.catalogId || play.globalId || ''),
    };
  };
  const page = (kind, result, previous) => ({
    items: ((result && result.data) || [])
      .filter(x => x && x.id && (!x.type || x.type === kind + 's' || x.type === 'library-' + kind + 's'))
      .map(x => item(kind, x)),
    next: (result && result.next && result.next !== previous) ? result.next : '',
  });
  const message = (e) => (e && e.message) || String(e);
`

const libraryJS = `(async () => {` + catalogHelpersJS + `
  // The library and listening history have independent user privileges.
  const problems = [];
  const get = async (path, limit) => {
    try { return await request(path, { limit }); }
    catch (e) { problems.push(message(e)); return {}; }
  };
  const [albumResult, playlistResult, recent] = await Promise.all([
    get('/v1/me/library/albums', 100),
    get('/v1/me/library/playlists', 100),
    get('/v1/me/recent/played', 10),
  ]);
  const albums = page('album', albumResult);
  const playlists = page('playlist', playlistResult);
  const rec = (recent.data || []).map(x => {
    const type = (x.type || '').replace(/^library-/, '');
    return ['albums', 'playlists', 'songs'].includes(type) ? item(type.slice(0, -1), x) : null;
  }).filter(Boolean);
  return JSON.stringify({
    recent: rec, albums: albums.items, playlists: playlists.items,
    next: { album: albums.next, playlist: playlists.next }, err: problems[0] || '',
  });
})()`

const searchJS = `(async () => {` + catalogHelpersJS + `
  try {
    const types = 'songs,albums,playlists,artists';
    const body = await request(catalog + '/search', { term: %s, types, limit: 25 });
    const results = body.results || {};
    const response = { next: {} };
    for (const type of types.split(',')) {
      const kind = type.slice(0, -1);
      const result = page(kind, results[type]);
      response[type] = result.items;
      response.next[kind] = result.next;
    }
    return JSON.stringify(response);
  } catch (e) { return JSON.stringify({ err: message(e) }); }
})()`

const moreJS = `(async () => {` + catalogHelpersJS + `
  const kind = %s;
  const next = %s;
  try {
    const url = new URL(next, 'https://api.music.apple.com');
    if (url.origin !== 'https://api.music.apple.com' || !url.pathname.startsWith('/v1/')) {
      throw new Error('Invalid Apple Music continuation');
    }
    const body = await request(url.pathname, Object.fromEntries(url.searchParams));
    return JSON.stringify(page(kind, body.results ? body.results[kind + 's'] : body, next));
  } catch (e) { return JSON.stringify({ err: message(e) }); }
})()`

const detailsJS = `(async () => {` + catalogHelpersJS + `
  const kind = %s;
  const id = encodeURIComponent(%s);
  const base = %t ? '/v1/me/library' : catalog;
  const child = kind === 'artist' ? 'album' : 'song';
  const relation = child === 'album' ? 'albums' : 'tracks';
  try {
    const body = await request(base + '/' + kind + 's/' + id + '/' + relation);
    return JSON.stringify(page(child, body));
  } catch (e) { return JSON.stringify({ err: message(e) }); }
})()`

const resourceActionJS = `(async () => {` + catalogHelpersJS + `
  const action = %s;
  const type = %s + 's';
  const resourceID = %s;
  let id = %s;
  const library = %t;
  try {
    if (library && !id) {
      const body = await request('/v1/me/library/' + type + '/' + encodeURIComponent(resourceID) + '/catalog');
      id = body.data && body.data[0] && body.data[0].id;
    } else if (!library) {
      id = resourceID;
    }
    if (!id) throw new Error('This item has no Apple Music catalog entry');
    await request('/v1/me/' + action, { ['ids[' + type + ']']: id }, { fetchOptions: { method: 'POST' } });
    return JSON.stringify({});
  } catch (e) { return JSON.stringify({ err: message(e) }); }
})()`
