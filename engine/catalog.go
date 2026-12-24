package engine

import (
	"errors"
	"fmt"
)

// TrackPage is one Apple Music API page. Next is an opaque continuation URL.
type TrackPage struct {
	Items []Track
	Next  string
}

func (e *Engine) trackPage(js string) (TrackPage, error) {
	var raw struct {
		Items []jsTrack `json:"items"`
		Next  string    `json:"next"`
		Err   string    `json:"err"`
	}
	if err := e.evalJSON(js, &raw); err != nil {
		return TrackPage{}, err
	}
	if raw.Err != "" {
		return TrackPage{}, errors.New(raw.Err)
	}
	return TrackPage{Items: tracks(raw.Items), Next: raw.Next}, nil
}

func (e *Engine) More(kind, next string) (TrackPage, error) {
	if (!kinds[kind] && kind != "artist") || next == "" {
		return TrackPage{}, errors.New("no continuation for this category")
	}
	return e.trackPage(fmt.Sprintf(moreJS, jsStr(kind), jsStr(next)))
}

func (e *Engine) Details(item Track) (TrackPage, error) {
	switch item.Kind {
	case "album", "playlist", "artist":
		return e.trackPage(fmt.Sprintf(detailsJS, jsStr(item.Kind), jsStr(item.ID), item.Library))
	}
	return TrackPage{}, fmt.Errorf("%q has no detail view", item.Kind)
}

func (e *Engine) resourceAction(item Track, action string) error {
	if (!kinds[item.Kind] && item.Kind != "artist") || item.ID == "" {
		return errors.New("this selection has no Apple Music resource")
	}
	if action == "library" {
		if item.Library {
			return errors.New("already in your library")
		}
		if item.Kind == "artist" {
			return errors.New("use Favorite to follow an artist")
		}
	}
	var raw struct{ Err string }
	if err := e.evalJSON(fmt.Sprintf(resourceActionJS, jsStr(action), jsStr(item.Kind), jsStr(item.ID), jsStr(item.CatalogID), item.Library), &raw); err != nil {
		return err
	}
	if raw.Err != "" {
		return errors.New(raw.Err)
	}
	return nil
}

func (e *Engine) AddToLibrary(item Track) error { return e.resourceAction(item, "library") }
func (e *Engine) Favorite(item Track) error     { return e.resourceAction(item, "favorites") }
