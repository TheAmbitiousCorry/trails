package mapwrite

import (
	"context"
	"errors"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// errNotFetched is a url that was not fetched before the lock was taken: what the change needs moved on since.
var errNotFetched = errors.New("not fetched before the change began")

type fetched struct {
	body []byte
	err  error
}

// prefetched answers url anchors from pages fetched before the checkout's lock was taken, so no change holds the lock while it waits on the network; a url it was not given is errNotFetched.
type prefetched map[string]fetched

func (p prefetched) GetBytes(_ context.Context, url string) ([]byte, error) {
	f, ok := p[url]
	if !ok {
		return nil, errNotFetched
	}
	return f.body, f.err
}

// prefetch fetches every url once, outside any lock, and returns env with a fetcher that answers only from those pages, even when there are none, so nothing fetches under the lock. Without a fetcher env is returned as it is.
func prefetch(ctx context.Context, env Env, urls []string) Env {
	if env.Fetcher == nil {
		return env
	}
	p := prefetched{}
	for _, u := range urls {
		if _, done := p[u]; !done {
			b, err := env.Fetcher.GetBytes(ctx, u)
			p[u] = fetched{b, err}
		}
	}
	env.Fetcher = p
	return env
}

func requestURLs(as []anchor.Anchor) []string {
	var out []string
	for _, a := range as {
		if a.Type == "url" {
			out = append(out, a.PathOrURL)
		}
	}
	return out
}

func docURLs(d *doc.Doc) []string {
	var out []string
	for _, a := range d.Anchors {
		if a.Type == "url" && !a.Unchecked {
			out = append(out, a.Value)
		}
	}
	return out
}

// confirmURLs are the url anchors of the unit ref names, read under the lock and returned with it released, so they can be fetched before the confirmation takes the lock again.
func confirmURLs(env Env, ref string) ([]string, error) {
	h, err := lock(env.Top)
	if err != nil {
		return nil, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return nil, err
	}
	d, sec, err := ix.Resolve(ref)
	if err != nil || d == nil || sec != nil || d.Dir != "entries" {
		return nil, nil // Confirm refuses these itself
	}
	return docURLs(d), nil
}

// writeURLs are the url anchors a write needs the pages of besides its own request's: those of the entry it updates and, for a retire, of the originals it would replace. They are read under the lock and returned with it released, so they can be fetched before the write takes the lock again; a refusal is left for the write itself.
func writeURLs(env Env, req WriteRequest) ([]string, error) {
	if req.EntryID == "" || req.Private {
		return nil, nil
	}
	h, err := lock(env.Top)
	if err != nil {
		return nil, nil
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return nil, nil
	}
	d, sec, err := ix.Resolve(req.EntryID)
	if err != nil || d == nil || sec != nil || d.Dir != "entries" {
		return nil, nil
	}
	out := docURLs(d)
	if req.Resolution == "replace" {
		for _, id := range d.Links["conflicts_with"] {
			if o, _, err := ix.Resolve(id); err == nil && o != nil && o.Dir == "entries" {
				out = append(out, docURLs(o)...)
			}
		}
	}
	return out, nil
}
