package mapwrite

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
)

// stallFetcher serves a page, but each fetch waits until the test lets it go.
type stallFetcher struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newStall() *stallFetcher {
	return &stallFetcher{entered: make(chan struct{}, 8), release: make(chan struct{})}
}

func (f *stallFetcher) GetBytes(ctx context.Context, url string) ([]byte, error) {
	f.entered <- struct{}{}
	select {
	case <-f.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return []byte("the page\n"), nil
}

func (f *stallFetcher) letGo() { f.once.Do(func() { close(f.release) }) }

type pageFetcher struct{}

func (pageFetcher) GetBytes(context.Context, string) ([]byte, error) {
	return []byte("the page\n"), nil
}

func referenceEntry() WriteRequest {
	return WriteRequest{Actor: "s-author", Sign: "search", Kind: "reference", Title: "Ranking paper", ReadWhen: "you tune the ranking",
		Body: "The ranking follows the paper at the url.", Anchors: []anchor.Anchor{{Type: "url", PathOrURL: "https://example.invalid/ranking"}}}
}

// lockFreeWhile runs call, waits until its fetch has begun, and checks that the checkout's lock can be taken while the fetch waits.
func lockFreeWhile(t *testing.T, top string, f *stallFetcher, call func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case <-f.entered:
	case err := <-done:
		t.Fatalf("the call ended before it fetched: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the call never fetched")
	}
	got := make(chan error, 1)
	go func() {
		h, err := lock(top)
		if err == nil {
			h.release()
		}
		got <- err
	}()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		f.letGo()
		<-done
		t.Fatal("the checkout's lock was held while a url anchor was fetched")
	}
	f.letGo()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A write or a confirmation with a url anchor fetches the page before it takes the checkout's lock, so a slow page stalls no other writer.
func TestNoChangeHoldsTheLockWhileItFetches(t *testing.T) {
	top, env := newRepo(t)
	f := newStall()
	env.Fetcher = f
	var ref string
	lockFreeWhile(t, top, f, func() error {
		res, err := Write(ctx, env, referenceEntry())
		if err == nil && res.Refusal != nil {
			t.Errorf("write: %v", res.Refusal)
		}
		ref = res.EntryID
		return err
	})
	s := newSession("s-other")
	s.readAt(t, top, ref)
	f2 := newStall()
	env.Fetcher = f2
	lockFreeWhile(t, top, f2, func() error {
		_, err := Confirm(ctx, env, s, ref, false)
		return err
	})
}

// A url anchor the confirmation did not fetch before taking the lock (the entry gained it meanwhile) refuses with stale_edit rather than fetching under the lock or calling the anchor stale.
func TestAUrlNotFetchedBeforeTheLockIsRefused(t *testing.T) {
	top, env := newRepo(t)
	env.Fetcher = pageFetcher{}
	res := create(t, env, referenceEntry())
	s := newSession("s-other")
	s.readAt(t, top, res.EntryID)
	env.Fetcher = prefetched{}
	_, err := Confirm(ctx, env, s, res.EntryID, false)
	refusedWith(t, err, "stale_edit")
}
