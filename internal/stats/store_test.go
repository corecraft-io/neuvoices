package stats

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func TestPageViewsIncrementAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "neuvoices.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if n, err := store.PageViews(ctx); err != nil || n != 0 {
		t.Fatalf("initial page views=%d err=%v, want 0", n, err)
	}
	for want := int64(1); want <= 3; want++ {
		got, err := store.IncrementPageViews(ctx)
		if err != nil || got != want {
			t.Fatalf("increment got %d err=%v, want %d", got, err, want)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// 重新打开后计数仍在
	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if n, err := reopened.PageViews(ctx); err != nil || n != 3 {
		t.Fatalf("persisted page views=%d err=%v, want 3", n, err)
	}
}

func TestPageViewsConcurrentIncrement(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "neuvoices.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.IncrementPageViews(context.Background()); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent increment: %v", err)
	}
	if n, err := store.PageViews(context.Background()); err != nil || n != workers {
		t.Fatalf("page views=%d err=%v, want %d", n, err, workers)
	}
}
